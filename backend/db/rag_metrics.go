package db

import (
	"database/sql"

	"github.com/lib/pq"
)

// RAGQueryMetric is a single per-pipeline-run telemetry row.
type RAGQueryMetric struct {
	UserID                     string
	ConversationID             string
	QueryType                  string
	Pipeline                   string
	NumCandidates              int
	RerankInputCount           int
	RerankOutputCount          int
	RerankTop1EqRRFTop1        sql.NullBool
	DroppedBelowThresholdCount int
	TextDenseScores            []float64
	HeadingDenseScores         []float64
	TextSparseScores           []float64
	HeadingSparseScores        []float64
	CrossQueryRRFScores        []float64
	RerankScores               []float64
}

// InsertRAGQueryMetric persists one pipeline run's score profile.
func InsertRAGQueryMetric(m RAGQueryMetric) error {
	_, err := DB.Exec(`
		INSERT INTO rag_query_metrics (
			user_id, conversation_id, query_type, pipeline,
			num_candidates, rerank_input_count, rerank_output_count,
			rerank_top1_eq_rrf_top1, dropped_below_threshold_count,
			text_dense_scores, heading_dense_scores,
			text_sparse_scores, heading_sparse_scores,
			cross_query_rrf_scores, rerank_scores
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
	`,
		nullableString(m.UserID),
		nullableString(m.ConversationID),
		nullableString(m.QueryType),
		m.Pipeline,
		m.NumCandidates,
		m.RerankInputCount,
		m.RerankOutputCount,
		m.RerankTop1EqRRFTop1,
		m.DroppedBelowThresholdCount,
		scoreArray(m.TextDenseScores),
		scoreArray(m.HeadingDenseScores),
		scoreArray(m.TextSparseScores),
		scoreArray(m.HeadingSparseScores),
		scoreArray(m.CrossQueryRRFScores),
		scoreArray(m.RerankScores),
	)
	return err
}

// scoreArray binds a score profile for the NOT NULL array columns. A run that
// retrieved nothing has nil slices, which pq would send as NULL and the
// insert would be rejected, losing exactly the empty-result runs that most
// need counting.
func scoreArray(v []float64) pq.Float64Array {
	if v == nil {
		return pq.Float64Array{}
	}
	return pq.Float64Array(v)
}

func nullableString(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}
