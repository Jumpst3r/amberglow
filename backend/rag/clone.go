package rag

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	pb "github.com/qdrant/go-client/qdrant"
)

// cloneUpsertBatch bounds one upsert's size: every point carries three
// thousand floats per dense vector, so a long paper in one request would be
// tens of megabytes.
const cloneUpsertBatch = 64

// ChunkOwner is what a copied paper's chunks say about where they now live.
type ChunkOwner struct {
	DocID          string
	UserID         string
	UserName       string
	CollectionID   string
	CollectionPath string
}

// CloneDocChunks copies every indexed chunk of one document under a new
// document id and owner, vectors included: the copy is searchable the moment
// its row exists, with no parse and no embedding call. It returns how many
// chunks it wrote. On error, whatever was written is removed again.
func CloneDocChunks(ctx context.Context, srcDocID string, to ChunkOwner) (int, error) {
	if client == nil {
		return 0, fmt.Errorf("clone chunks: qdrant not configured")
	}
	page := uint32(cloneUpsertBatch)
	var offset *pb.PointId
	written := 0
	fail := func(err error) (int, error) {
		if written > 0 {
			_ = DeleteByDocID(to.DocID)
		}
		return 0, err
	}
	for {
		points, next, err := client.ScrollAndOffset(ctx, &pb.ScrollPoints{
			CollectionName: collectionName,
			Filter:         &pb.Filter{Must: []*pb.Condition{pb.NewMatch("doc_id", srcDocID)}, MustNot: notTrashed},
			Limit:          &page,
			Offset:         offset,
			WithPayload:    pb.NewWithPayload(true),
			WithVectors:    pb.NewWithVectors(true),
		})
		if err != nil {
			return fail(fmt.Errorf("clone chunks: scroll %s: %w", srcDocID, err))
		}
		out := make([]*pb.PointStruct, 0, len(points))
		for _, p := range points {
			np, err := clonePoint(p, to)
			if err != nil {
				return fail(err)
			}
			out = append(out, np)
		}
		if len(out) > 0 {
			if _, err := client.Upsert(ctx, &pb.UpsertPoints{CollectionName: collectionName, Points: out, Wait: pb.PtrOf(true)}); err != nil {
				return fail(fmt.Errorf("clone chunks: upsert: %w", err))
			}
			written += len(out)
		}
		if next == nil || len(points) == 0 {
			break
		}
		offset = next
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
	}
	if written == 0 {
		return 0, fmt.Errorf("clone chunks: %s has no indexed chunks", srcDocID)
	}
	return written, nil
}

// clonePoint rebuilds one stored point as a new point owned by the copy.
func clonePoint(p *pb.RetrievedPoint, to ChunkOwner) (*pb.PointStruct, error) {
	vectors := map[string]*pb.Vector{}
	for name, v := range p.GetVectors().GetVectors().GetVectors() {
		if sp := v.GetSparse(); sp != nil {
			vectors[name] = pb.NewVectorSparse(sp.GetIndices(), sp.GetValues())
			continue
		}
		if d := v.GetDense(); d != nil && len(d.GetData()) > 0 {
			vectors[name] = pb.NewVectorDense(d.GetData())
			continue
		}
		data := v.GetData() //nolint:staticcheck // older servers fill only data
		if len(data) == 0 {
			continue
		}
		if idx := v.GetIndices(); idx != nil { //nolint:staticcheck // older servers' sparse form
			vectors[name] = pb.NewVectorSparse(idx.GetData(), data)
		} else {
			vectors[name] = pb.NewVectorDense(data)
		}
	}
	if vectors[vecText] == nil {
		return nil, fmt.Errorf("clone chunks: point %s has no text vector", pointKey(p.GetId()))
	}

	payload := make(map[string]*pb.Value, len(p.GetPayload()))
	for k, v := range p.GetPayload() {
		payload[k] = v
	}
	delete(payload, "deleted")
	payload["doc_id"] = pb.NewValueString(to.DocID)
	payload["user_id"] = pb.NewValueString(to.UserID)
	payload["user_name"] = pb.NewValueString(to.UserName)
	payload["collection"] = pb.NewValueString(to.CollectionPath)
	payload["collection_id"] = pb.NewValueString(to.CollectionID)
	if to.CollectionID != "" {
		payload["collection_ids"] = pb.NewValueFromList(pb.NewValueString(to.CollectionID))
	} else {
		payload["collection_ids"] = pb.NewValueFromList()
	}
	return &pb.PointStruct{
		Id:      pb.NewIDUUID(uuid.New().String()),
		Vectors: pb.NewVectorsMap(vectors),
		Payload: payload,
	}, nil
}
