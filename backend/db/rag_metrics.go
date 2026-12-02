package db

import (
	"database/sql"
	"encoding/json"
	"sort"
	"time"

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
// insert would be rejected — losing exactly the rows (empty results) the
// dashboard most needs to count.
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

// RAGMetricsHistogram describes a histogram for the dashboard.
type RAGMetricsHistogram struct {
	BucketEdges []float64 `json:"bucket_edges"`
	Counts      []int     `json:"counts"`
}

func Median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	mid := len(s) / 2
	if len(s)%2 == 0 {
		return (s[mid-1] + s[mid]) / 2
	}
	return s[mid]
}

func Linspace(start, stop float64, n int) []float64 {
	if n < 2 {
		return []float64{start, stop}
	}
	out := make([]float64, n)
	step := (stop - start) / float64(n-1)
	for i := range out {
		out[i] = start + step*float64(i)
	}
	return out
}

func AutoEdges(xs []float64, n int) []float64 {
	if len(xs) == 0 {
		return Linspace(0, 1, n+1)
	}
	min, max := xs[0], xs[0]
	for _, x := range xs {
		if x < min {
			min = x
		}
		if x > max {
			max = x
		}
	}
	if max-min < 1e-6 {
		max = min + 1
	}
	return Linspace(min, max, n+1)
}

// Histogram bins values into the supplied edges (left-closed, last bucket right-closed).
func Histogram(xs []float64, edges []float64) RAGMetricsHistogram {
	h := RAGMetricsHistogram{BucketEdges: edges, Counts: make([]int, len(edges)-1)}
	for _, x := range xs {
		idx := sort.SearchFloat64s(edges, x) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(h.Counts) {
			idx = len(h.Counts) - 1
		}
		h.Counts[idx]++
	}
	return h
}

// RollupRAGMetricsDaily recomputes daily aggregates for the given trailing window.
// Idempotent: replaces any existing row for each affected day.
func RollupRAGMetricsDaily(trailingDays int) error {
	if trailingDays <= 0 {
		trailingDays = 7
	}
	since := time.Now().Add(-time.Duration(trailingDays) * 24 * time.Hour)

	rows, err := DB.Query(`
		SELECT
			created_at::date AS day,
			rerank_scores, cross_query_rrf_scores,
			text_dense_scores, heading_dense_scores,
			text_sparse_scores, heading_sparse_scores,
			rerank_input_count, rerank_output_count,
			dropped_below_threshold_count
		FROM rag_query_metrics
		WHERE created_at >= $1
	`, since)
	if err != nil {
		return err
	}
	defer rows.Close()

	type acc struct {
		rerank, cross       []float64
		td, hd, ts, hs      []float64
		top1                []float64
		inputSum, outputSum int
		dropSum, count      int
	}
	buckets := map[string]*acc{}
	for rows.Next() {
		var day time.Time
		var rr, cq, td, hd, ts, hs pq.Float64Array
		var inC, outC, drop int
		if err := rows.Scan(&day, &rr, &cq, &td, &hd, &ts, &hs, &inC, &outC, &drop); err != nil {
			return err
		}
		key := day.Format("2006-01-02")
		b, ok := buckets[key]
		if !ok {
			b = &acc{}
			buckets[key] = b
		}
		b.rerank = append(b.rerank, rr...)
		b.cross = append(b.cross, cq...)
		b.td = append(b.td, td...)
		b.hd = append(b.hd, hd...)
		b.ts = append(b.ts, ts...)
		b.hs = append(b.hs, hs...)
		if len(rr) > 0 {
			b.top1 = append(b.top1, rr[0])
		}
		b.inputSum += inC
		b.outputSum += outC
		if drop > 0 {
			b.dropSum++
		}
		b.count++
	}

	for day, b := range buckets {
		mt := Median(b.top1)
		var avgIn, avgOut, dropFrac float64
		if b.count > 0 {
			avgIn = float64(b.inputSum) / float64(b.count)
			avgOut = float64(b.outputSum) / float64(b.count)
			dropFrac = float64(b.dropSum) / float64(b.count)
		}

		rerankHist, _ := json.Marshal(Histogram(b.rerank, Linspace(0, 1, 21)))
		crossHist, _ := json.Marshal(Histogram(b.cross, AutoEdges(b.cross, 20)))
		tdHist, _ := json.Marshal(Histogram(b.td, Linspace(0, 1, 21)))
		hdHist, _ := json.Marshal(Histogram(b.hd, Linspace(0, 1, 21)))
		tsHist, _ := json.Marshal(Histogram(b.ts, AutoEdges(b.ts, 20)))
		hsHist, _ := json.Marshal(Histogram(b.hs, AutoEdges(b.hs, 20)))

		if _, err := DB.Exec(`
			INSERT INTO rag_query_metrics_daily (
				day, query_count, median_rerank_top1,
				avg_rerank_input, avg_rerank_output, threshold_drop_fraction,
				rerank_score_hist, cross_query_rrf_hist,
				text_dense_hist, heading_dense_hist,
				text_sparse_hist, heading_sparse_hist, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12, now())
			ON CONFLICT (day) DO UPDATE SET
				query_count = EXCLUDED.query_count,
				median_rerank_top1 = EXCLUDED.median_rerank_top1,
				avg_rerank_input = EXCLUDED.avg_rerank_input,
				avg_rerank_output = EXCLUDED.avg_rerank_output,
				threshold_drop_fraction = EXCLUDED.threshold_drop_fraction,
				rerank_score_hist = EXCLUDED.rerank_score_hist,
				cross_query_rrf_hist = EXCLUDED.cross_query_rrf_hist,
				text_dense_hist = EXCLUDED.text_dense_hist,
				heading_dense_hist = EXCLUDED.heading_dense_hist,
				text_sparse_hist = EXCLUDED.text_sparse_hist,
				heading_sparse_hist = EXCLUDED.heading_sparse_hist,
				updated_at = now()
		`, day, b.count, mt, avgIn, avgOut, dropFrac,
			rerankHist, crossHist, tdHist, hdHist, tsHist, hsHist); err != nil {
			return err
		}
	}
	return nil
}
