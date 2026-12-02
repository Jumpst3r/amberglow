// Package reqstats tallies this API's own requests per route — count, 4xx,
// 5xx, 429s and a latency histogram — so the admin console can show error
// rates and percentiles per endpoint.
//
// Tallies live in memory and are flushed every few minutes as one row per
// (hour, route, method) per replica; readers sum the rows. Nothing touches
// the database on the request path, and a failed flush loses one interval of
// counts rather than slowing traffic.
package reqstats

import (
	"github.com/Jumpst3r/amberglow/backend/ext"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// LatencyEdgesMs are the upper bounds of the histogram buckets; one more
// bucket counts everything slower than the last edge.
var LatencyEdgesMs = []int64{25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000}

type key struct {
	bucket time.Time
	route  string
	method string
}

type tally struct {
	requests, e4, e5, limited int
	totalMs                   int64
	hist                      []int64
}

var (
	mu      sync.Mutex
	tallies = map[key]*tally{}
)

func bucketIndex(ms int64) int {
	for i, edge := range LatencyEdgesMs {
		if ms <= edge {
			return i
		}
	}
	return len(LatencyEdgesMs)
}

// Record adds one finished request. Exposed for tests; Middleware calls it.
func Record(route, method string, status int, d time.Duration, at time.Time) {
	ms := d.Milliseconds()
	k := key{bucket: at.UTC().Truncate(time.Hour), route: route, method: method}
	mu.Lock()
	t := tallies[k]
	if t == nil {
		t = &tally{hist: make([]int64, len(LatencyEdgesMs)+1)}
		tallies[k] = t
	}
	t.requests++
	t.totalMs += ms
	t.hist[bucketIndex(ms)]++
	switch {
	case status == http.StatusTooManyRequests:
		t.limited++
		t.e4++
	case status >= 500:
		t.e5++
	case status >= 400:
		t.e4++
	}
	mu.Unlock()
}

// Middleware records every request that matched a route. Unmatched paths
// (404 probes) are skipped so scanners cannot fill the table with junk keys.
// Long-lived streams are still recorded, at their full duration.
func Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		route := c.FullPath()
		// Unmatched, or nothing reads the tallies (ext.RecordAnalytics).
		if route == "" || !ext.RecordAnalytics {
			return
		}
		Record(route, c.Request.Method, c.Writer.Status(), time.Since(start), start)
	}
}

func drain() []db.RouteMetricsRow {
	mu.Lock()
	old := tallies
	tallies = map[key]*tally{}
	mu.Unlock()
	rows := make([]db.RouteMetricsRow, 0, len(old))
	for k, t := range old {
		rows = append(rows, db.RouteMetricsRow{
			Bucket: k.bucket, Route: k.route, Method: k.method,
			Requests: t.requests, Errors4xx: t.e4, Errors5xx: t.e5, RateLimited: t.limited,
			TotalMs: t.totalMs, LatencyHist: t.hist,
		})
	}
	return rows
}

// FlushInterval is how often tallies are written.
const FlushInterval = 5 * time.Minute

// Retention is how long rows are kept.
const Retention = 30 * 24 * time.Hour

// Start runs the flusher until stop is closed, flushing once more on the way
// out.
func Start(stop <-chan struct{}) {
	logging.GoForever("reqstats.Start", func() {
		ticker := time.NewTicker(FlushInterval)
		defer ticker.Stop()
		flushes := 0
		for {
			select {
			case <-ticker.C:
			case <-stop:
				flush()
				return
			}
			flush()
			if flushes++; flushes%12 == 0 {
				if err := db.PruneRouteMetrics(Retention); err != nil {
					logging.Errorf("reqstats prune: %v", err)
				}
			}
		}
	})
}

func flush() {
	if err := db.InsertRouteMetrics(drain()); err != nil {
		logging.Errorf("reqstats flush: %v", err)
	}
}

// RouteSummary is one route's figures over a window.
type RouteSummary struct {
	Route       string  `json:"route"`
	Method      string  `json:"method"`
	Requests    int     `json:"requests"`
	Errors4xx   int     `json:"errors_4xx"`
	Errors5xx   int     `json:"errors_5xx"`
	RateLimited int     `json:"rate_limited"`
	ErrorRate   float64 `json:"error_rate"`
	AvgMs       float64 `json:"avg_ms"`
	P50Ms       int64   `json:"p50_ms"`
	P95Ms       int64   `json:"p95_ms"`
	P99Ms       int64   `json:"p99_ms"`
}

// HourPoint is the whole API's traffic in one hour.
type HourPoint struct {
	Bucket    time.Time `json:"bucket"`
	Requests  int       `json:"requests"`
	Errors5xx int       `json:"errors_5xx"`
	P95Ms     int64     `json:"p95_ms"`
}

// Summary is the per-route table and hourly series for the console.
type Summary struct {
	Routes []RouteSummary `json:"routes"`
	Hourly []HourPoint    `json:"hourly"`
	Edges  []int64        `json:"latency_edges_ms"`
}

// percentile reads the qth quantile from a histogram as the upper edge of the
// bucket it falls in (the overflow bucket reports twice the last edge).
func percentile(hist []int64, q float64) int64 {
	var total int64
	for _, n := range hist {
		total += n
	}
	if total == 0 {
		return 0
	}
	target := int64(float64(total)*q + 0.5)
	if target < 1 {
		target = 1
	}
	var seen int64
	for i, n := range hist {
		seen += n
		if seen >= target {
			if i < len(LatencyEdgesMs) {
				return LatencyEdgesMs[i]
			}
			return LatencyEdgesMs[len(LatencyEdgesMs)-1] * 2
		}
	}
	return LatencyEdgesMs[len(LatencyEdgesMs)-1] * 2
}

func addHist(dst, src []int64) []int64 {
	if dst == nil {
		dst = make([]int64, len(LatencyEdgesMs)+1)
	}
	for i := 0; i < len(dst) && i < len(src); i++ {
		dst[i] += src[i]
	}
	return dst
}

// Summarize aggregates flushed rows (plus this replica's unflushed tallies)
// since since.
func Summarize(since time.Time) (*Summary, error) {
	rows, err := db.ListRouteMetrics(since)
	if err != nil {
		return nil, err
	}
	mu.Lock()
	for k, t := range tallies {
		if !k.bucket.Before(since.Truncate(time.Hour)) {
			rows = append(rows, db.RouteMetricsRow{Bucket: k.bucket, Route: k.route, Method: k.method,
				Requests: t.requests, Errors4xx: t.e4, Errors5xx: t.e5, RateLimited: t.limited, TotalMs: t.totalMs,
				LatencyHist: append([]int64(nil), t.hist...)})
		}
	}
	mu.Unlock()
	return summarizeRows(rows), nil
}

func summarizeRows(rows []db.RouteMetricsRow) *Summary {
	type acc struct {
		s     RouteSummary
		total int64
		hist  []int64
	}
	byRoute := map[[2]string]*acc{}
	type hacc struct {
		p    HourPoint
		hist []int64
	}
	byHour := map[time.Time]*hacc{}
	for _, r := range rows {
		k := [2]string{r.Method, r.Route}
		a := byRoute[k]
		if a == nil {
			a = &acc{s: RouteSummary{Route: r.Route, Method: r.Method}}
			byRoute[k] = a
		}
		a.s.Requests += r.Requests
		a.s.Errors4xx += r.Errors4xx
		a.s.Errors5xx += r.Errors5xx
		a.s.RateLimited += r.RateLimited
		a.total += r.TotalMs
		a.hist = addHist(a.hist, r.LatencyHist)

		h := byHour[r.Bucket]
		if h == nil {
			h = &hacc{p: HourPoint{Bucket: r.Bucket}}
			byHour[r.Bucket] = h
		}
		h.p.Requests += r.Requests
		h.p.Errors5xx += r.Errors5xx
		h.hist = addHist(h.hist, r.LatencyHist)
	}
	out := &Summary{Routes: []RouteSummary{}, Hourly: []HourPoint{}, Edges: LatencyEdgesMs}
	for _, a := range byRoute {
		s := a.s
		if s.Requests > 0 {
			s.ErrorRate = float64(s.Errors5xx) / float64(s.Requests)
			s.AvgMs = float64(a.total) / float64(s.Requests)
		}
		s.P50Ms = percentile(a.hist, 0.50)
		s.P95Ms = percentile(a.hist, 0.95)
		s.P99Ms = percentile(a.hist, 0.99)
		out.Routes = append(out.Routes, s)
	}
	sort.Slice(out.Routes, func(i, j int) bool { return out.Routes[i].Requests > out.Routes[j].Requests })
	for _, h := range byHour {
		p := h.p
		p.P95Ms = percentile(h.hist, 0.95)
		out.Hourly = append(out.Hourly, p)
	}
	sort.Slice(out.Hourly, func(i, j int) bool { return out.Hourly[i].Bucket.Before(out.Hourly[j].Bucket) })
	return out
}
