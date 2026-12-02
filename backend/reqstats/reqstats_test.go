package reqstats

import (
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestPercentileReadsBucketEdges(t *testing.T) {
	hist := make([]int64, len(LatencyEdgesMs)+1)
	hist[0] = 90 // <= 25ms
	hist[5] = 9  // <= 1000ms
	hist[len(hist)-1] = 1
	if got := percentile(hist, 0.5); got != 25 {
		t.Errorf("p50 = %d, want 25", got)
	}
	if got := percentile(hist, 0.95); got != 1000 {
		t.Errorf("p95 = %d, want 1000", got)
	}
	if got := percentile(hist, 1); got != LatencyEdgesMs[len(LatencyEdgesMs)-1]*2 {
		t.Errorf("p100 = %d, want overflow", got)
	}
}

func TestRecordAndSummarize(t *testing.T) {
	drain()
	at := time.Date(2026, 11, 7, 10, 15, 0, 0, time.UTC)
	Record("/api/x", "GET", 200, 20*time.Millisecond, at)
	Record("/api/x", "GET", 500, 400*time.Millisecond, at)
	Record("/api/x", "GET", 429, 5*time.Millisecond, at)
	rows := drain()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	s := summarizeRows(append(rows, db.RouteMetricsRow{Bucket: at.Truncate(time.Hour), Route: "/api/x", Method: "GET",
		Requests: 1, TotalMs: 10, LatencyHist: make([]int64, len(LatencyEdgesMs)+1)}))
	r := s.Routes[0]
	if r.Requests != 4 || r.Errors5xx != 1 || r.RateLimited != 1 || r.Errors4xx != 1 {
		t.Fatalf("summary = %+v", r)
	}
	if r.ErrorRate != 0.25 {
		t.Errorf("error rate = %v, want 0.25", r.ErrorRate)
	}
	if len(s.Hourly) != 1 || s.Hourly[0].Requests != 4 {
		t.Errorf("hourly = %+v", s.Hourly)
	}
}
