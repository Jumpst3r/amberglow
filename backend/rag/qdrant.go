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
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/qdrant/go-client/qdrant"
)

// rrfK is the standard RRF rank-smoothing constant.
const rrfK = 60

// perSignalCandidates is the candidate window queried per named vector in
// SearchChunks: wide enough that fusion recovers chunks that rank highly on
// only one signal.
const perSignalCandidates = 150

// Per-signal weights for hybrid RRF fusion. Dense and sparse over chunk text
// dominate; heading-only signals serve as a soft tiebreaker.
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
	// collectionReady is set once EnsureCollection has seen the collection
	// exist or created it, so UpsertChunks only checks until then.
	collectionReady atomic.Bool
)

// configuredVectorSize is EMBEDDING_DIMENSIONS (or the deployment's
// configured size), 0 when the size is to be detected.
func configuredVectorSize() int {
	if cfg, err := aiprovider.Load(); err == nil && cfg != nil && cfg.EmbeddingDimensions > 0 {
		return cfg.EmbeddingDimensions
	}
	return 0
}

// resolveVectorSize decides the vector size of the collection. A collection
// that exists keeps its size (it cannot change), and mismatch says so when it
// differs from a configured size. A new one is created with the configured
// size, or, with none configured, the length of a vector the embedding model
// returns (probe).
func resolveVectorSize(configured, existing int, probe func() (int, error)) (size int, mismatch string, err error) {
	if existing > 0 {
		if configured > 0 && configured != existing {
			mismatch = fmt.Sprintf("EMBEDDING_DIMENSIONS is %d but the Qdrant collection %q holds %d-dimensional vectors: "+
				"uploads will fail if the embedding model returns %d. Set EMBEDDING_DIMENSIONS=%d (or leave it unset to use the collection's size), "+
				"or, to change embedding model, re-index the library (Admin > Maintenance > Re-embed all).",
				configured, collectionName, existing, configured, existing)
		}
		return existing, mismatch, nil
	}
	if configured > 0 {
		return configured, "", nil
	}
	n, err := probe()
	if err != nil {
		return 0, "", fmt.Errorf("EMBEDDING_DIMENSIONS is not set and the embedding model could not be asked for its vector size: %w", err)
	}
	return n, "", nil
}

// probeVectorSize asks the embedding model for one vector, within a minute.
func probeVectorSize() (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return ProbeEmbeddingSize(ctx)
}

// CollectionVectorSize returns the dense vector size of the collection, and
// whether it exists.
func CollectionVectorSize(ctx context.Context) (size int, exists bool, err error) {
	if client == nil {
		return 0, false, fmt.Errorf("qdrant client not initialised")
	}
	exists, err = client.CollectionExists(ctx, collectionName)
	if err != nil || !exists {
		return 0, exists, err
	}
	info, err := client.GetCollectionInfo(ctx, collectionName)
	if err != nil {
		return 0, true, fmt.Errorf("collection info: %w", err)
	}
	return denseVectorSize(info.GetConfig().GetParams().GetVectorsConfig()), true, nil
}

// denseVectorSize reads the size of the "text" named vector (or of the single
// unnamed vector of an older collection).
func denseVectorSize(vc *pb.VectorsConfig) int {
	if p := vc.GetParamsMap().GetMap()[vecText]; p != nil {
		return int(p.GetSize())
	}
	return int(vc.GetParams().GetSize())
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

// EnsureCollection creates the collection if it doesn't exist, sized as
// resolveVectorSize says. An existing collection whose size differs from
// EMBEDDING_DIMENSIONS is logged as an error: every upload would fail.
func EnsureCollection() error {
	if client == nil {
		return nil
	}
	ctx := context.Background()

	existing, exists, err := CollectionVectorSize(ctx)
	if err != nil {
		return err
	}
	if exists {
		if _, mismatch, _ := resolveVectorSize(configuredVectorSize(), existing, nil); mismatch != "" {
			logging.Errorf("%s", mismatch)
		}
		if err := EnsurePayloadIndexes(ctx); err != nil {
			return err
		}
		collectionReady.Store(true)
		return nil
	}

	size, _, err := resolveVectorSize(configuredVectorSize(), 0, probeVectorSize)
	if err != nil {
		return err
	}
	if err := createCollection(ctx, size); err != nil {
		return err
	}
	collectionReady.Store(true)
	return nil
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

	// The new collection is sized for the model configured now, which is how
	// a library moves to another embedding model. Decided before the old one
	// is dropped, so a model that does not answer leaves the index alone.
	size, _, err := resolveVectorSize(configuredVectorSize(), 0, probeVectorSize)
	if err != nil {
		return err
	}
	exists, err := client.CollectionExists(ctx, collectionName)
	if err != nil {
		return fmt.Errorf("check collection: %w", err)
	}
	if exists {
		collectionReady.Store(false)
		if err := client.DeleteCollection(ctx, collectionName); err != nil {
			return fmt.Errorf("delete collection: %w", err)
		}
		logging.Ctx(ctx).Infof("Deleted existing Qdrant collection %q", collectionName)
	}
	if err := createCollection(ctx, size); err != nil {
		return err
	}
	collectionReady.Store(true)
	return nil
}

func createCollection(ctx context.Context, size int) error {
	m := pb.Modifier_Idf
	err := client.CreateCollection(ctx, &pb.CreateCollection{
		CollectionName: collectionName,
		VectorsConfig: pb.NewVectorsConfigMap(map[string]*pb.VectorParams{
			vecText:    {Size: uint64(size), Distance: pb.Distance_Cosine},
			vecHeading: {Size: uint64(size), Distance: pb.Distance_Cosine},
		}),
		SparseVectorsConfig: pb.NewSparseVectorsConfig(map[string]*pb.SparseVectorParams{
			vecTextSparse:    {Modifier: &m},
			vecHeadingSparse: {Modifier: &m},
		}),
	})
	if err != nil {
		return err
	}
	logging.Ctx(ctx).Infof("Created Qdrant collection %q with named vectors %q, %q (%d-dim cosine) and sparse vectors %q, %q", collectionName, vecText, vecHeading, size, vecTextSparse, vecHeadingSparse)
	return EnsurePayloadIndexes(ctx)
}

// ensureCollectionMu keeps concurrent pipelines from creating the collection
// twice (the second create would fail).
var ensureCollectionMu sync.Mutex

func ensureCollectionOnce() error {
	ensureCollectionMu.Lock()
	defer ensureCollectionMu.Unlock()
	if collectionReady.Load() {
		return nil
	}
	return EnsureCollection()
}

// UpsertChunks upserts a batch of points into the collection.
func UpsertChunks(points []*pb.PointStruct) error {
	if client == nil || len(points) == 0 {
		return nil
	}
	// A worker that could not create the collection at startup (the
	// embedding model was not answering yet, so its size was unknown) creates
	// it here, now that the model has embedded these points.
	if !collectionReady.Load() {
		if err := ensureCollectionOnce(); err != nil {
			return fmt.Errorf("ensure collection: %w", err)
		}
	}
	ctx := context.Background()
	_, err := client.Upsert(ctx, &pb.UpsertPoints{
		CollectionName: collectionName,
		Points:         points,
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
// A trashed paper keeps its chunks so a restore gives it back whole, so
// retrieval has to skip them.
//
// It is a MustNot on "true" rather than a Must on "false" because points
// written by older versions carry no `deleted` key at all.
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

// CollectionFilter narrows retrieval to a set of collections, matching both
// ways a chunk records its collection:
//
//   - IDs is authoritative: collections nest and a name is unique only among
//     its siblings. Callers pass the whole subtree (db.CollectionSubtreeIDs)
//     so a chat scoped to a parent reaches its descendants.
//   - Paths is matched against the `collection` payload key, for chunks
//     written before collection_id existed (until the backfill queue drains
//     them) and for a collection that exists only as text on documents.
//
// A chunk matching either is in scope; since a path is unique per owner the
// union selects no more than was asked for. DocIDs adds individual papers to
// the scope, whichever collection they are filed in.
//
// Within narrows instead of widening: when set, only chunks of those papers
// are searched, and only as far as the union above also allows. The
// conversation pipeline uses it to keep a follow-up on the papers the
// previous answer cited, or to apply an author or year filter the question
// named.
type CollectionFilter struct {
	IDs    []string
	Paths  []string
	DocIDs []string
	Within []string
}

// Empty reports whether the filter selects everything.
func (f CollectionFilter) Empty() bool {
	return len(f.IDs) == 0 && len(f.Paths) == 0 && len(f.DocIDs) == 0 && len(f.Within) == 0
}

// scoped reports whether the union part of the filter (IDs, Paths, DocIDs)
// narrows the search.
func (f CollectionFilter) scoped() bool {
	return len(f.IDs) > 0 || len(f.Paths) > 0 || len(f.DocIDs) > 0
}

// queryHybridBatch runs the independent dense and sparse searches in one
// Qdrant RPC and returns the four result lists in signal order. The sparse
// lists are nil when the query has no sparse terms.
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

// SearchChunks performs hybrid search over the text, heading, text-sparse and
// heading-sparse vectors and fuses the rankings with weighted Reciprocal Rank
// Fusion (RRF). Every per-signal score is set on each result. Results are
// scoped to userID's chunks and, when the filter is non-empty, to the
// collections it selects. Only doc_id and chunk_index are loaded; see
// HydrateSearchResults.
// scopeConditions are the conditions that keep a search to userID's chunks
// inside collections (see CollectionFilter).
func scopeConditions(userID string, collections CollectionFilter) []*pb.Condition {
	mustConditions := []*pb.Condition{pb.NewMatch("user_id", userID)}
	if len(collections.Within) > 0 {
		mustConditions = append(mustConditions, pb.NewMatchKeywords("doc_id", collections.Within...))
	}
	if collections.scoped() {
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
	return mustConditions
}

// FetchLeadChunks returns the first n prose chunks of each of docIDs, with
// their full payload, as far as collections allows: a paper outside the
// search scope yields nothing. Trashed papers are excluded. The opening
// chunks of a paper are usually its abstract and introduction, which state
// what the paper does. The synthetic front-matter chunk most papers open with
// (MetaHeading) says nothing of the kind and is skipped, so one more index
// is read to make up for it.
func FetchLeadChunks(ctx context.Context, userID string, collections CollectionFilter, docIDs []string, n int) ([]*SearchResult, error) {
	if client == nil || len(docIDs) == 0 || n <= 0 {
		return nil, nil
	}
	indices := make([]int64, n+1)
	for i := range indices {
		indices[i] = int64(i)
	}
	must := append(scopeConditions(userID, collections),
		pb.NewMatchKeywords("doc_id", docIDs...),
		pb.NewMatchInts("chunk_index", indices...),
	)
	limit := uint32(len(docIDs) * (n + 1))
	points, _, err := client.ScrollAndOffset(ctx, &pb.ScrollPoints{
		CollectionName: collectionName,
		Filter:         &pb.Filter{Must: must, MustNot: notTrashed},
		Limit:          &limit,
		WithPayload:    pb.NewWithPayload(true),
	})
	if err != nil {
		return nil, fmt.Errorf("fetch lead chunks: %w", err)
	}
	out := make([]*SearchResult, 0, len(points))
	for _, p := range points {
		pl := p.Payload
		r := &SearchResult{PointID: p.Id}
		if v, ok := pl["doc_id"]; ok {
			r.DocID = v.GetStringValue()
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
	return leadChunks(out, n), nil
}

// leadChunks keeps each paper's first n chunks by chunk index, leaving out
// the front-matter chunk (MetaHeading). Papers keep their order of first
// appearance.
func leadChunks(results []*SearchResult, n int) []*SearchResult {
	byDoc := make(map[string][]*SearchResult)
	var order []string
	for _, r := range results {
		if strings.TrimSpace(r.SectionHeading) == MetaHeading {
			continue
		}
		if _, seen := byDoc[r.DocID]; !seen {
			order = append(order, r.DocID)
		}
		byDoc[r.DocID] = append(byDoc[r.DocID], r)
	}
	out := make([]*SearchResult, 0, len(results))
	for _, doc := range order {
		chunks := byDoc[doc]
		sort.SliceStable(chunks, func(i, j int) bool { return chunks[i].ChunkIndex < chunks[j].ChunkIndex })
		if len(chunks) > n {
			chunks = chunks[:n]
		}
		out = append(out, chunks...)
	}
	return out
}

func SearchChunks(ctx context.Context, embedding []float32, queryText string, limit int, userID string, collections CollectionFilter) ([]*SearchResult, error) {
	if client == nil {
		return nil, nil
	}

	candidateLimit := pb.PtrOf(uint64(perSignalCandidates))

	userFilter := &pb.Filter{
		Must:    scopeConditions(userID, collections),
		MustNot: notTrashed,
	}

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
	// appears in that signal's ranked list; a missing signal contributes zero
	// rather than a synthetic rank.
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

	// One document holds few chunks, so 4x the requested limit per signal
	// gives fusion enough headroom.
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
// want (doc_id -> chunk indices), keyed by doc_id and then chunk_index, scoped
// to userID when it is non-empty and excluding trashed documents. Missing
// indices are absent from the result.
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
