package rag

import (
	"context"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"math"

	pb "github.com/qdrant/go-client/qdrant"
)

// EmbeddingModel names the deployment EmbedTextsCtx uses. Vectors from two
// deployments are not comparable, so callers that store vectors record it.
func EmbeddingModel() string {
	if cfg, err := aiprovider.Load(); err == nil && cfg != nil {
		return cfg.EmbeddingModel
	}
	return "text-embedding-3-large"
}

// maxDocVectorChunks bounds the chunks one document vector is averaged over.
// A paper's opening sections say what it is about; a few hundred chunks in, a
// long appendix adds weight and no meaning.
const maxDocVectorChunks = 400

// DocChunkMeanVector returns the length-weighted mean of one document's chunk
// text vectors, normalised, and how many chunks it averaged. nil, 0 when the
// document has no chunks in the index. It reads stored vectors only: no
// embedding call.
func DocChunkMeanVector(ctx context.Context, docID string) ([]float32, int, error) {
	if client == nil {
		return nil, 0, fmt.Errorf("doc vector: qdrant not configured")
	}
	page := uint32(128)
	var offset *pb.PointId
	var acc []float64
	var total float64
	n := 0
	for {
		points, next, err := client.ScrollAndOffset(ctx, &pb.ScrollPoints{
			CollectionName: collectionName,
			Filter:         &pb.Filter{Must: []*pb.Condition{pb.NewMatch("doc_id", docID)}, MustNot: notTrashed},
			Limit:          &page,
			Offset:         offset,
			WithPayload:    pb.NewWithPayloadInclude("text"),
			WithVectors:    pb.NewWithVectorsInclude(vecText),
		})
		if err != nil {
			return nil, 0, fmt.Errorf("doc vector: %w", err)
		}
		for _, p := range points {
			out := p.GetVectors().GetVectors().GetVectors()[vecText]
			if out == nil {
				continue
			}
			v := out.GetDense().GetData()
			if len(v) == 0 {
				v = out.GetData() //nolint:staticcheck // older servers fill only data
			}
			if len(v) == 0 {
				continue
			}
			if acc == nil {
				acc = make([]float64, len(v))
			}
			if len(v) != len(acc) {
				continue
			}
			// Weight by text length (in a sublinear way), so a heading-only
			// chunk counts for less than a full paragraph.
			w := 1.0
			if t, ok := p.Payload["text"]; ok {
				w = math.Sqrt(float64(len(t.GetStringValue())) + 1)
			}
			total += w
			for i, x := range v {
				acc[i] += w * float64(x)
			}
			n++
		}
		if next == nil || len(points) == 0 || n >= maxDocVectorChunks {
			break
		}
		offset = next
	}
	if n == 0 || total == 0 {
		return nil, 0, nil
	}
	var norm float64
	out := make([]float32, len(acc))
	for i := range acc {
		out[i] = float32(acc[i] / total)
		norm += float64(out[i]) * float64(out[i])
	}
	if norm > 0 {
		inv := 1 / math.Sqrt(norm)
		for i := range out {
			out[i] = float32(float64(out[i]) * inv)
		}
	}
	return out, n, nil
}
