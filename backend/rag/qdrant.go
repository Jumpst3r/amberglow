package rag

import (
	"context"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"os"
	"sort"
	"strconv"
	"strings"

	pb "github.com/qdrant/go-client/qdrant"
)

// rrfK is the standard RRF rank-smoothing constant.
const rrfK = 60

// perSignalCandidates is the target candidate-window width queried per named
// vector inside SearchChunks. With multiple query variants and RRF fusion this
// gives the fusion stage enough overlap to recover good chunks even when
// they only rank highly on one signal. Item 5 of rag-improvements-todo.md.
const perSignalCandidates = 150

// Per-signal weights for hybrid RRF fusion. Item 6 of rag-improvements-todo.md.
// Dense and sparse over chunk text dominate; heading-only signals serve as a
// soft tiebreaker.
const (
	weightTextDense     = 0.40
	weightTextSparse    = 0.40
	weightHeadingDense  = 0.10
	weightHeadingSparse = 0.10
)

// pointKey returns a stable string identifier for a PointId, used as map keys.
func pointKey(id *pb.PointId) string {
	if id == nil {
		return ""
	}
	if uuid := id.GetUuid(); uuid != "" {
		return uuid
	}
	return strconv.FormatUint(id.GetNum(), 10)
}

var (
	client         *pb.Client
	collectionName string
)

// vectorSize is the embedding model's vector length (EMBEDDING_DIMENSIONS),
// which a collection is created with and cannot change afterwards.
func vectorSize() uint64 {
	if cfg, err := aiprovider.Load(); err == nil && cfg != nil && cfg.EmbeddingDimensions > 0 {
		return uint64(cfg.EmbeddingDimensions)
	}
	return 3072
}

// Named vector keys used in the collection.
const (
	vecText          = "text"
	vecHeading       = "heading"
	vecTextSparse    = "text-sparse"
	vecHeadingSparse = "heading-sparse"
)

func Init() {
	initEmbeddingClient()
	InitDblpIndex()

	host := os.Getenv("QDRANT_HOST")
	if host == "" {
		host = "localhost"
	}

	port := 6334
	if p := os.Getenv("QDRANT_PORT"); p != "" {
		if v, err := strconv.Atoi(p); err == nil {
			port = v
		}
	}

	collectionName = os.Getenv("QDRANT_COLLECTION")
	if collectionName == "" {
		collectionName = "pdf_chunks"
	}

	apiKey := os.Getenv("QDRANT_API_KEY")

	var err error
	client, err = pb.NewClient(&pb.Config{
		Host:   host,
		Port:   port,
		APIKey: apiKey,
	})
	if err != nil {
		logging.Errorf("failed to connect to Qdrant: %v", err)
		return
	}
	logging.Infof("Connected to Qdrant at %s:%d (collection: %s)", host, port, collectionName)
}

// EnsureCollection creates the collection if it doesn't exist.
func EnsureCollection() error {
	if client == nil {
		return nil
	}
	ctx := context.Background()

	exists, err := client.CollectionExists(ctx, collectionName)
	if err != nil {
		return err
	}
	if exists {
		return EnsurePayloadIndexes(ctx)
	}

	return createCollection(ctx)
}

// payloadIndexes are the payload fields retrieval filters on. Every search is
// filtered on user_id and deleted, and scoped searches on the collection and
// document fields. Without an index Qdrant checks each filter point by point,
// and its HNSW graph has no filter-aware links, so filtered searches over a
// growing multi-user corpus get slower and less accurate. user_id is the
// tenant: is_tenant lets Qdrant lay each user's points out together.
var payloadIndexes = []struct {
	field  string
	tenant bool
}{
	{"user_id", true},
	{"deleted", false},
	{"doc_id", false},
	{"collection_id", false},
	{"collection_ids", false},
	{"collection", false},
}

// EnsurePayloadIndexes creates any missing keyword index in payloadIndexes.
// Existing indexes are left alone, so it is cheap to call on every start.
// It does not wait for an index over existing points to finish building:
// Qdrant builds it in the background and serves searches meanwhile.
func EnsurePayloadIndexes(ctx context.Context) error {
	if client == nil {
		return nil
	}
	// A fresh deployment has no collection until the worker first starts;
	// createCollection indexes it then.
	if exists, err := client.CollectionExists(ctx, collectionName); err != nil || !exists {
		return err
	}
	info, err := client.GetCollectionInfo(ctx, collectionName)
	if err != nil {
		return fmt.Errorf("collection info: %w", err)
	}
	have := info.GetPayloadSchema()
	for _, idx := range payloadIndexes {
		if _, ok := have[idx.field]; ok {
			continue
		}
		_, err := client.CreateFieldIndex(ctx, &pb.CreateFieldIndexCollection{
			CollectionName: collectionName,
			FieldName:      idx.field,
			FieldType:      pb.FieldType_FieldTypeKeyword.Enum(),
			FieldIndexParams: pb.NewPayloadIndexParamsKeyword(&pb.KeywordIndexParams{
				IsTenant: pb.PtrOf(idx.tenant),
			}),
			Wait: pb.PtrOf(false),
		})
		if err != nil {
			return fmt.Errorf("index %s: %w", idx.field, err)
		}
		logging.Ctx(ctx).Infof("Created Qdrant payload index %q on %q (tenant %t)", idx.field, collectionName, idx.tenant)
	}
	return nil
}

// RecreateCollection drops the collection if it exists and creates a fresh
// empty one with the same schema. Used by the admin re-embed flow when the
// underlying Qdrant volume has been wiped or needs a clean rebuild.
func RecreateCollection() error {
	if client == nil {
		return fmt.Errorf("qdrant client not initialised")
	}
	ctx := context.Background()

	exists, err := client.CollectionExists(ctx, collectionName)
	if err != nil {
		return fmt.Errorf("check collection: %w", err)
	}
	if exists {
		if err := client.DeleteCollection(ctx, collectionName); err != nil {
			return fmt.Errorf("delete collection: %w", err)
		}
		logging.Ctx(ctx).Infof("Deleted existing Qdrant collection %q", collectionName)
	}
	return createCollection(ctx)
}

func createCollection(ctx context.Context) error {
	m := pb.Modifier_Idf
	err := client.CreateCollection(ctx, &pb.CreateCollection{
		CollectionName: collectionName,
		VectorsConfig: pb.NewVectorsConfigMap(map[string]*pb.VectorParams{
			vecText:    {Size: vectorSize(), Distance: pb.Distance_Cosine},
			vecHeading: {Size: vectorSize(), Distance: pb.Distance_Cosine},
		}),
		SparseVectorsConfig: pb.NewSparseVectorsConfig(map[string]*pb.SparseVectorParams{
			vecTextSparse:    {Modifier: &m},
			vecHeadingSparse: {Modifier: &m},
		}),
	})
	if err != nil {
		return err
	}
	logging.Ctx(ctx).Infof("Created Qdrant collection %q with named vectors %q, %q (%d-dim cosine) and sparse vectors %q, %q", collectionName, vecText, vecHeading, vectorSize(), vecTextSparse, vecHeadingSparse)
	return EnsurePayloadIndexes(ctx)
}

// UpsertChunks upserts a batch of points into the collection.
func UpsertChunks(points []*pb.PointStruct) error {
	if client == nil || len(points) == 0 {
		return nil
	}
	ctx := context.Background()
	_, err := client.Upsert(ctx, &pb.UpsertPoints{
		CollectionName: collectionName,
		Points:         points,
	})
	return err
}

// UpdatePayloadByFileName updates a payload field for all chunks matching file_name.
func UpdatePayloadByFileName(fileName, field, value string) error {
	if client == nil {
		return nil
	}
	ctx := context.Background()
	_, err := client.SetPayload(ctx, &pb.SetPayloadPoints{
		CollectionName: collectionName,
		PointsSelector: pb.NewPointsSelectorFilter(&pb.Filter{
			Must: []*pb.Condition{pb.NewMatch("file_name", fileName)},
		}),
		Payload: map[string]*pb.Value{field: payloadValue(field, value)},
	})
	return err
}

// UpdatePayloadByDocID updates a payload field for all chunks matching doc_id.
func UpdatePayloadByDocID(docID, field, value string) error {
	if client == nil {
		return nil
	}
	ctx := context.Background()
	_, err := client.SetPayload(ctx, &pb.SetPayloadPoints{
		CollectionName: collectionName,
		PointsSelector: pb.NewPointsSelectorFilter(&pb.Filter{
			Must: []*pb.Condition{pb.NewMatch("doc_id", docID)},
		}),
		Payload: map[string]*pb.Value{field: payloadValue(field, value)},
	})
	return err
}

func payloadValue(field, value string) *pb.Value {
	if field != "collection_ids" {
		return pb.NewValueString(value)
	}
	parts := strings.Split(value, ",")
	values := make([]*pb.Value, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			values = append(values, pb.NewValueString(strings.TrimSpace(part)))
		}
	}
	return pb.NewValueFromList(values...)
}

// notTrashed excludes the chunks of a document that has been moved to the
// trash.
//
// A trashed paper keeps its chunks — that is what makes a restore give the
// paper back rather than an empty shell — so retrieval has to skip them, or a
// paper the user deleted goes on being quoted as a source in generated answers.
//
// It is a MustNot on the flag being "true", not a Must on it being "false",
// because every point written before this existed carries no `deleted` key at
// all, and a positive match would exclude the entire pre-existing corpus.
var notTrashed = []*pb.Condition{pb.NewMatch("deleted", "true")}

// DeleteByDocID removes all chunks for a given doc_id.
func DeleteByDocID(docID string) error {
	if client == nil {
		return nil
	}
	ctx := context.Background()
	_, err := client.Delete(ctx, &pb.DeletePoints{
		CollectionName: collectionName,
		Points: pb.NewPointsSelectorFilter(&pb.Filter{
			Must: []*pb.Condition{pb.NewMatch("doc_id", docID)},
		}),
	})
	return err
}

// DeleteChunksByJob removes exactly the points one ingest job wrote for a
// document, leaving any other chunks of that document in place. It is for
// undoing a job whose result is not going to be kept.
func DeleteChunksByJob(docID string, points []*pb.PointStruct) error {
	if client == nil || len(points) == 0 {
		return nil
	}
	ids := make([]*pb.PointId, 0, len(points))
	for _, p := range points {
		ids = append(ids, p.GetId())
	}
	_, err := client.Delete(context.Background(), &pb.DeletePoints{
		CollectionName: collectionName,
		Points:         pb.NewPointsSelector(ids...),
	})
	if err != nil {
		return fmt.Errorf("delete %d points of %s: %w", len(ids), docID, err)
	}
	return nil
}

// SearchResult holds a single search result from Qdrant.
type SearchResult struct {
	Score              float32 // RRF-fused score
	TextScore          float32 // cosine similarity from the text vector
	HeadingScore       float32 // cosine similarity from the heading vector
	SparseScore        float32 // BM25 sparse score (text)
	HeadingSparseScore float32 // BM25 sparse score (heading)
	Text               string
	DocID              string
	FileName           string
	Description        string
	Authors            string
	Version            string
	ChunkIndex         int
	Page               int
	SectionHeading     string
	// PointID identifies the Qdrant point. Set by SearchChunks, whose results
	// carry only doc_id and chunk_index until HydrateSearchResults fills in
	// the rest of the payload.
	PointID *pb.PointId
}

// SearchChunks performs hybrid search by querying the text, heading, text-sparse,
// and heading-sparse vectors separately, then fusing the results with Reciprocal
// Rank Fusion (RRF).
// All per-signal scores are populated on each returned result so callers can
// observe per-signal relevance.
// CollectionFilter narrows retrieval to a set of collections.
//
// It carries both halves of how a chunk says which collection it is in,
// because the two are not interchangeable:
//
//   - IDs is the authoritative one, and the reason the filter moved off names
//     at all: collections nest, a name is only unique among its siblings, and a
//     chat scoped to a parent has to reach its descendants. Callers pass the
//     whole subtree (db.CollectionSubtreeIDs), so the expansion happens once,
//     where the tree is known.
//   - Paths is the fallback, matched against the older `collection` payload
//     key. It covers two real cases: chunks written before collection_id
//     existed, until the backfill queue drains them, and a collection that
//     only ever existed as text on documents and so has no id to match.
//
// A chunk matching either is in scope. They cannot disagree about which papers
// they select — a collection's path is unique per owner, and user_id is a
// separate condition — so the union is the set the reader asked for rather
// than a wider one.
//
// DocIDs adds individual papers to the scope — a chat over "this collection
// plus those two papers" — and is unioned the same way: a chunk of one of
// those documents is in scope whichever collection it is filed in.
type CollectionFilter struct {
	IDs    []string
	Paths  []string
	DocIDs []string
}

// Empty reports whether the filter selects everything.
func (f CollectionFilter) Empty() bool {
	return len(f.IDs) == 0 && len(f.Paths) == 0 && len(f.DocIDs) == 0
}

// queryHybridBatch executes the independent dense and sparse searches in one
// Qdrant RPC and returns them in the stable signal order expected by the RRF
// callers. It deliberately keeps each QueryPoints request equivalent to the
// previous standalone calls: only transport batching changes.
func queryHybridBatch(ctx context.Context, embedding []float32, sparseIndices []uint32, sparseValues []float32, limit *uint64, filter *pb.Filter, payload *pb.WithPayloadSelector) (text, heading, sparse, headingSparse []*pb.ScoredPoint, err error) {
	queries := []*pb.QueryPoints{
		{
			CollectionName: collectionName,
			Query:          pb.NewQuery(embedding...),
			Using:          pb.PtrOf(vecText),
			Limit:          limit,
			WithPayload:    payload,
			Filter:         filter,
		},
		{
			CollectionName: collectionName,
			Query:          pb.NewQuery(embedding...),
			Using:          pb.PtrOf(vecHeading),
			Limit:          limit,
			WithPayload:    payload,
			Filter:         filter,
		},
	}
	if len(sparseIndices) > 0 {
		queries = append(queries,
			&pb.QueryPoints{
				CollectionName: collectionName,
				Query:          pb.NewQuerySparse(sparseIndices, sparseValues),
				Using:          pb.PtrOf(vecTextSparse),
				Limit:          limit,
				WithPayload:    payload,
				Filter:         filter,
			},
			&pb.QueryPoints{
				CollectionName: collectionName,
				Query:          pb.NewQuerySparse(sparseIndices, sparseValues),
				Using:          pb.PtrOf(vecHeadingSparse),
				Limit:          limit,
				WithPayload:    payload,
				Filter:         filter,
			},
		)
	}

	results, err := client.QueryBatch(ctx, &pb.QueryBatchPoints{
		CollectionName: collectionName,
		QueryPoints:    queries,
	})
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("hybrid query batch: %w", err)
	}
	if len(results) != len(queries) {
		return nil, nil, nil, nil, fmt.Errorf("hybrid query batch returned %d result sets, want %d", len(results), len(queries))
	}

	text = results[0].GetResult()
	heading = results[1].GetResult()
	if len(queries) == 4 {
		sparse = results[2].GetResult()
		headingSparse = results[3].GetResult()
	}
	return text, heading, sparse, headingSparse, nil
}

// Results are scoped to chunks whose user_id payload field matches userID, and
// — when the collection filter is non-empty — to chunks filed in one of those
// collections.
func SearchChunks(ctx context.Context, embedding []float32, queryText string, limit int, userID string, collections CollectionFilter) ([]*SearchResult, error) {
	if client == nil {
		return nil, nil
	}

	candidateLimit := pb.PtrOf(uint64(perSignalCandidates))

	mustConditions := []*pb.Condition{pb.NewMatch("user_id", userID)}
	if !collections.Empty() {
		var should []*pb.Condition
		if len(collections.IDs) > 0 {
			should = append(should, pb.NewMatchKeywords("collection_id", collections.IDs...))
			should = append(should, pb.NewMatchKeywords("collection_ids", collections.IDs...))
		}
		if len(collections.Paths) > 0 {
			should = append(should, pb.NewMatchKeywords("collection", collections.Paths...))
		}
		if len(collections.DocIDs) > 0 {
			should = append(should, pb.NewMatchKeywords("doc_id", collections.DocIDs...))
		}
		mustConditions = append(mustConditions, pb.NewFilterAsCondition(&pb.Filter{Should: should}))
	}
	userFilter := &pb.Filter{
		Must:    mustConditions,
		MustNot: notTrashed,
	}

	// Query all named vectors in one Qdrant batch. The individual query bodies
	// are unchanged; batching removes three client/server round trips while
	// preserving the four independent result lists used by weighted RRF.
	sparseIndices, sparseValues := TextToSparseVector(queryText)
	// Only the fusion key comes back with each candidate: up to four signals
	// × perSignalCandidates points per query variant would otherwise ship every
	// chunk's full text, of which the caller keeps a few dozen. The survivors
	// are hydrated with HydrateSearchResults.
	textPoints, headingPoints, sparsePoints, headingSparsePoints, err := queryHybridBatch(ctx, embedding, sparseIndices, sparseValues, candidateLimit, userFilter, pb.NewWithPayloadInclude("doc_id", "chunk_index"))
	if err != nil {
		return nil, err
	}

	// Build per-signal lookup maps: pointKey → {score, 1-based rank}.
	type entry struct {
		score float32
		rank  int
	}
	textMap := make(map[string]entry, len(textPoints))
	for i, p := range textPoints {
		textMap[pointKey(p.Id)] = entry{score: p.Score, rank: i + 1}
	}
	headingMap := make(map[string]entry, len(headingPoints))
	for i, p := range headingPoints {
		headingMap[pointKey(p.Id)] = entry{score: p.Score, rank: i + 1}
	}
	sparseMap := make(map[string]entry, len(sparsePoints))
	for i, p := range sparsePoints {
		sparseMap[pointKey(p.Id)] = entry{score: p.Score, rank: i + 1}
	}
	headingSparseMap := make(map[string]entry, len(headingSparsePoints))
	for i, p := range headingSparsePoints {
		headingSparseMap[pointKey(p.Id)] = entry{score: p.Score, rank: i + 1}
	}

	// Collect all unique candidate points; payload comes from first list that has them.
	seen := make(map[string]bool)
	var candidates []*pb.ScoredPoint
	for _, list := range [][]*pb.ScoredPoint{textPoints, headingPoints, sparsePoints, headingSparsePoints} {
		for _, p := range list {
			k := pointKey(p.Id)
			if !seen[k] {
				seen[k] = true
				candidates = append(candidates, p)
			}
		}
	}

	// Weighted RRF: a signal contributes weight/(k+rank) only when the chunk
	// appears in that signal's ranked list. Chunks missing from a signal
	// contribute zero rather than being penalised with a synthetic rank
	// (item 5 of rag-improvements-todo.md).
	type candidate struct {
		point              *pb.ScoredPoint
		textScore          float32
		headingScore       float32
		sparseScore        float32
		headingSparseScore float32
		rrfScore           float32
	}
	scored := make([]candidate, 0, len(candidates))
	for _, p := range candidates {
		k := pointKey(p.Id)
		te := textMap[k]
		he := headingMap[k]
		sp := sparseMap[k]
		hs := headingSparseMap[k]
		var rrf float64
		if te.rank > 0 {
			rrf += weightTextDense / float64(rrfK+te.rank)
		}
		if he.rank > 0 {
			rrf += weightHeadingDense / float64(rrfK+he.rank)
		}
		if sp.rank > 0 {
			rrf += weightTextSparse / float64(rrfK+sp.rank)
		}
		if hs.rank > 0 {
			rrf += weightHeadingSparse / float64(rrfK+hs.rank)
		}
		scored = append(scored, candidate{
			point:              p,
			textScore:          te.score,
			headingScore:       he.score,
			sparseScore:        sp.score,
			headingSparseScore: hs.score,
			rrfScore:           float32(rrf),
		})
	}

	// Sort by RRF score descending and trim to the requested limit.
	sort.Slice(scored, func(i, j int) bool {
		return scored[i].rrfScore > scored[j].rrfScore
	})
	if len(scored) > limit {
		scored = scored[:limit]
	}

	results := make([]*SearchResult, 0, len(scored))
	for _, c := range scored {
		r := &SearchResult{
			Score:              c.rrfScore,
			TextScore:          c.textScore,
			HeadingScore:       c.headingScore,
			SparseScore:        c.sparseScore,
			HeadingSparseScore: c.headingSparseScore,
		}
		r.PointID = c.point.Id
		pl := c.point.Payload
		if v, ok := pl["text"]; ok {
			r.Text = v.GetStringValue()
		}
		if v, ok := pl["doc_id"]; ok {
			r.DocID = v.GetStringValue()
		}
		if v, ok := pl["file_name"]; ok {
			r.FileName = v.GetStringValue()
		}
		if v, ok := pl["description"]; ok {
			r.Description = v.GetStringValue()
		}
		if v, ok := pl["authors"]; ok {
			r.Authors = v.GetStringValue()
		}
		if v, ok := pl["version"]; ok {
			r.Version = v.GetStringValue()
		}
		if v, ok := pl["chunk_index"]; ok {
			r.ChunkIndex = int(v.GetIntegerValue())
		}
		if v, ok := pl["page"]; ok {
			r.Page = int(v.GetIntegerValue())
		}
		if v, ok := pl["section_heading"]; ok {
			r.SectionHeading = v.GetStringValue()
		}
		results = append(results, r)
	}
	return results, nil
}

// SearchChunksByDocID performs a 4-vector hybrid search (text-dense,
// heading-dense, text-sparse, heading-sparse) scoped to a single document, then
// fuses the per-signal rankings with weighted RRF (same weights as SearchChunks).
// Item 4 of rag-improvements-todo.md.
// When userID is non-empty, results are additionally scoped to that user.
func SearchChunksByDocID(ctx context.Context, embedding []float32, queryText, docID, userID string, limit int) ([]*SearchResult, error) {
	if client == nil {
		return nil, nil
	}

	conditions := []*pb.Condition{pb.NewMatch("doc_id", docID)}
	if userID != "" {
		conditions = append(conditions, pb.NewMatch("user_id", userID))
	}
	docFilter := &pb.Filter{
		Must:    conditions,
		MustNot: notTrashed,
	}

	// A single document holds far fewer chunks than the global corpus, so the
	// per-signal candidate window does not need to be as wide as in SearchChunks.
	// 4× the requested post-fusion limit gives the RRF stage enough headroom.
	candidateLimit := pb.PtrOf(uint64(limit * 4))

	sparseIndices, sparseValues := TextToSparseVector(queryText)
	textPoints, headingPoints, sparsePoints, headingSparsePoints, err := queryHybridBatch(ctx, embedding, sparseIndices, sparseValues, candidateLimit, docFilter, pb.NewWithPayload(true))
	if err != nil {
		return nil, err
	}

	type entry struct {
		score float32
		rank  int
	}
	textMap := make(map[string]entry, len(textPoints))
	for i, p := range textPoints {
		textMap[pointKey(p.Id)] = entry{score: p.Score, rank: i + 1}
	}
	headingMap := make(map[string]entry, len(headingPoints))
	for i, p := range headingPoints {
		headingMap[pointKey(p.Id)] = entry{score: p.Score, rank: i + 1}
	}
	sparseMap := make(map[string]entry, len(sparsePoints))
	for i, p := range sparsePoints {
		sparseMap[pointKey(p.Id)] = entry{score: p.Score, rank: i + 1}
	}
	headingSparseMap := make(map[string]entry, len(headingSparsePoints))
	for i, p := range headingSparsePoints {
		headingSparseMap[pointKey(p.Id)] = entry{score: p.Score, rank: i + 1}
	}

	seen := make(map[string]bool)
	var candidates []*pb.ScoredPoint
	for _, list := range [][]*pb.ScoredPoint{textPoints, headingPoints, sparsePoints, headingSparsePoints} {
		for _, p := range list {
			k := pointKey(p.Id)
			if !seen[k] {
				seen[k] = true
				candidates = append(candidates, p)
			}
		}
	}

	type candidate struct {
		point              *pb.ScoredPoint
		textScore          float32
		headingScore       float32
		sparseScore        float32
		headingSparseScore float32
		rrfScore           float32
	}
	scored := make([]candidate, 0, len(candidates))
	for _, p := range candidates {
		k := pointKey(p.Id)
		te := textMap[k]
		he := headingMap[k]
		sp := sparseMap[k]
		hs := headingSparseMap[k]
		var rrf float64
		if te.rank > 0 {
			rrf += weightTextDense / float64(rrfK+te.rank)
		}
		if he.rank > 0 {
			rrf += weightHeadingDense / float64(rrfK+he.rank)
		}
		if sp.rank > 0 {
			rrf += weightTextSparse / float64(rrfK+sp.rank)
		}
		if hs.rank > 0 {
			rrf += weightHeadingSparse / float64(rrfK+hs.rank)
		}
		scored = append(scored, candidate{
			point:              p,
			textScore:          te.score,
			headingScore:       he.score,
			sparseScore:        sp.score,
			headingSparseScore: hs.score,
			rrfScore:           float32(rrf),
		})
	}

	sort.Slice(scored, func(i, j int) bool { return scored[i].rrfScore > scored[j].rrfScore })
	if len(scored) > limit {
		scored = scored[:limit]
	}

	results := make([]*SearchResult, 0, len(scored))
	for _, c := range scored {
		r := &SearchResult{
			Score:              c.rrfScore,
			TextScore:          c.textScore,
			HeadingScore:       c.headingScore,
			SparseScore:        c.sparseScore,
			HeadingSparseScore: c.headingSparseScore,
		}
		pl := c.point.Payload
		if v, ok := pl["text"]; ok {
			r.Text = v.GetStringValue()
		}
		if v, ok := pl["doc_id"]; ok {
			r.DocID = v.GetStringValue()
		}
		if v, ok := pl["file_name"]; ok {
			r.FileName = v.GetStringValue()
		}
		if v, ok := pl["description"]; ok {
			r.Description = v.GetStringValue()
		}
		if v, ok := pl["authors"]; ok {
			r.Authors = v.GetStringValue()
		}
		if v, ok := pl["version"]; ok {
			r.Version = v.GetStringValue()
		}
		if v, ok := pl["chunk_index"]; ok {
			r.ChunkIndex = int(v.GetIntegerValue())
		}
		if v, ok := pl["page"]; ok {
			r.Page = int(v.GetIntegerValue())
		}
		if v, ok := pl["section_heading"]; ok {
			r.SectionHeading = v.GetStringValue()
		}
		results = append(results, r)
	}
	return results, nil
}

// NeighborChunk is a slim view of a chunk fetched by (doc_id, chunk_index),
// used to expand the LLM context around the primary reranked sources.
type NeighborChunk struct {
	DocID          string
	ChunkIndex     int
	Page           int
	SectionHeading string
	Text           string
}

// FetchChunksByIndices returns chunks for a given document whose chunk_index is
// one of the provided values. The user_id filter ensures access scoping.
// Returns a map keyed by chunk_index for easy lookup. Missing indices are
// simply absent from the map.
func FetchChunksByIndices(ctx context.Context, userID, docID string, indices []int) (map[int]*NeighborChunk, error) {
	if client == nil || len(indices) == 0 {
		return nil, nil
	}
	intVals := make([]int64, 0, len(indices))
	for _, i := range indices {
		if i < 0 {
			continue
		}
		intVals = append(intVals, int64(i))
	}
	if len(intVals) == 0 {
		return nil, nil
	}

	must := []*pb.Condition{
		pb.NewMatch("doc_id", docID),
		pb.NewMatchInts("chunk_index", intVals...),
	}
	if userID != "" {
		must = append(must, pb.NewMatch("user_id", userID))
	}

	limit := uint32(len(intVals))
	points, _, err := client.ScrollAndOffset(ctx, &pb.ScrollPoints{
		CollectionName: collectionName,
		Filter:         &pb.Filter{Must: must, MustNot: notTrashed},
		Limit:          &limit,
		WithPayload:    pb.NewWithPayload(true),
	})
	if err != nil {
		return nil, fmt.Errorf("fetch chunks by indices: %w", err)
	}

	out := make(map[int]*NeighborChunk, len(points))
	for _, p := range points {
		nc := &NeighborChunk{DocID: docID}
		if v, ok := p.Payload["text"]; ok {
			nc.Text = v.GetStringValue()
		}
		if v, ok := p.Payload["chunk_index"]; ok {
			nc.ChunkIndex = int(v.GetIntegerValue())
		}
		if v, ok := p.Payload["page"]; ok {
			nc.Page = int(v.GetIntegerValue())
		}
		if v, ok := p.Payload["section_heading"]; ok {
			nc.SectionHeading = v.GetStringValue()
		}
		out[nc.ChunkIndex] = nc
	}
	return out, nil
}

// HydrateSearchResults loads the full payload (text and bibliographic
// fields) of results returned by SearchChunks, in one request. Results whose
// point no longer exists are dropped; the order of the rest is kept.
func HydrateSearchResults(ctx context.Context, results []*SearchResult) ([]*SearchResult, error) {
	if client == nil || len(results) == 0 {
		return results, nil
	}
	ids := make([]*pb.PointId, 0, len(results))
	for _, r := range results {
		if r.PointID != nil {
			ids = append(ids, r.PointID)
		}
	}
	points, err := client.Get(ctx, &pb.GetPoints{
		CollectionName: collectionName,
		Ids:            ids,
		WithPayload:    pb.NewWithPayload(true),
	})
	if err != nil {
		return nil, fmt.Errorf("hydrate search results: %w", err)
	}
	byID := make(map[string]map[string]*pb.Value, len(points))
	for _, p := range points {
		byID[pointKey(p.Id)] = p.Payload
	}
	out := results[:0]
	for _, r := range results {
		pl, ok := byID[pointKey(r.PointID)]
		if !ok {
			continue
		}
		if v, ok := pl["text"]; ok {
			r.Text = v.GetStringValue()
		}
		if v, ok := pl["file_name"]; ok {
			r.FileName = v.GetStringValue()
		}
		if v, ok := pl["description"]; ok {
			r.Description = v.GetStringValue()
		}
		if v, ok := pl["authors"]; ok {
			r.Authors = v.GetStringValue()
		}
		if v, ok := pl["version"]; ok {
			r.Version = v.GetStringValue()
		}
		if v, ok := pl["page"]; ok {
			r.Page = int(v.GetIntegerValue())
		}
		if v, ok := pl["section_heading"]; ok {
			r.SectionHeading = v.GetStringValue()
		}
		out = append(out, r)
	}
	return out, nil
}

// FetchNeighborChunks returns, in one Qdrant request, the chunks named by
// want (doc_id -> chunk indices), keyed by doc_id and then chunk_index. It
// replaces one FetchChunksByIndices call per document: the filter is an OR of
// (doc_id AND chunk_index in set) per document, under the same user and trash
// scoping.
func FetchNeighborChunks(ctx context.Context, userID string, want map[string][]int) (map[string]map[int]*NeighborChunk, error) {
	if client == nil || len(want) == 0 {
		return nil, nil
	}
	var should []*pb.Condition
	total := 0
	for docID, indices := range want {
		vals := make([]int64, 0, len(indices))
		for _, i := range indices {
			if i >= 0 {
				vals = append(vals, int64(i))
			}
		}
		if len(vals) == 0 {
			continue
		}
		total += len(vals)
		should = append(should, pb.NewFilterAsCondition(&pb.Filter{Must: []*pb.Condition{
			pb.NewMatch("doc_id", docID),
			pb.NewMatchInts("chunk_index", vals...),
		}}))
	}
	if len(should) == 0 {
		return nil, nil
	}
	filter := &pb.Filter{Should: should, MustNot: notTrashed}
	if userID != "" {
		filter.Must = []*pb.Condition{pb.NewMatch("user_id", userID)}
	}

	limit := uint32(total)
	points, _, err := client.ScrollAndOffset(ctx, &pb.ScrollPoints{
		CollectionName: collectionName,
		Filter:         filter,
		Limit:          &limit,
		WithPayload:    pb.NewWithPayloadInclude("doc_id", "text", "chunk_index", "page", "section_heading"),
	})
	if err != nil {
		return nil, fmt.Errorf("fetch neighbor chunks: %w", err)
	}

	out := make(map[string]map[int]*NeighborChunk, len(want))
	for _, p := range points {
		nc := &NeighborChunk{}
		if v, ok := p.Payload["doc_id"]; ok {
			nc.DocID = v.GetStringValue()
		}
		if v, ok := p.Payload["text"]; ok {
			nc.Text = v.GetStringValue()
		}
		if v, ok := p.Payload["chunk_index"]; ok {
			nc.ChunkIndex = int(v.GetIntegerValue())
		}
		if v, ok := p.Payload["page"]; ok {
			nc.Page = int(v.GetIntegerValue())
		}
		if v, ok := p.Payload["section_heading"]; ok {
			nc.SectionHeading = v.GetStringValue()
		}
		if out[nc.DocID] == nil {
			out[nc.DocID] = make(map[int]*NeighborChunk)
		}
		out[nc.DocID][nc.ChunkIndex] = nc
	}
	return out, nil
}

// maxDocChunksScroll bounds FetchDocChunks. A paper short enough to be read
// whole holds a few hundred chunks at most; the cap only stops a runaway scroll.
const maxDocChunksScroll = 2000

// FetchDocChunks returns every chunk of one document in reading order
// (ascending chunk_index), for answering from a paper's full text rather than
// from retrieved passages. The user_id filter scopes access the same way
// search does.
func FetchDocChunks(ctx context.Context, userID, docID string) ([]*SearchResult, error) {
	if client == nil {
		return nil, fmt.Errorf("fetch doc chunks: qdrant not configured")
	}
	must := []*pb.Condition{pb.NewMatch("doc_id", docID)}
	if userID != "" {
		must = append(must, pb.NewMatch("user_id", userID))
	}
	page := uint32(256)
	var offset *pb.PointId
	var out []*SearchResult
	for {
		points, next, err := client.ScrollAndOffset(ctx, &pb.ScrollPoints{
			CollectionName: collectionName,
			Filter:         &pb.Filter{Must: must, MustNot: notTrashed},
			Limit:          &page,
			Offset:         offset,
			WithPayload:    pb.NewWithPayload(true),
		})
		if err != nil {
			return nil, fmt.Errorf("fetch doc chunks: %w", err)
		}
		for _, p := range points {
			r := &SearchResult{DocID: docID}
			pl := p.Payload
			if v, ok := pl["text"]; ok {
				r.Text = v.GetStringValue()
			}
			if v, ok := pl["file_name"]; ok {
				r.FileName = v.GetStringValue()
			}
			if v, ok := pl["description"]; ok {
				r.Description = v.GetStringValue()
			}
			if v, ok := pl["authors"]; ok {
				r.Authors = v.GetStringValue()
			}
			if v, ok := pl["version"]; ok {
				r.Version = v.GetStringValue()
			}
			if v, ok := pl["chunk_index"]; ok {
				r.ChunkIndex = int(v.GetIntegerValue())
			}
			if v, ok := pl["page"]; ok {
				r.Page = int(v.GetIntegerValue())
			}
			if v, ok := pl["section_heading"]; ok {
				r.SectionHeading = v.GetStringValue()
			}
			out = append(out, r)
		}
		if next == nil || len(points) == 0 || len(out) >= maxDocChunksScroll {
			break
		}
		offset = next
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ChunkIndex < out[j].ChunkIndex })
	return out, nil
}
