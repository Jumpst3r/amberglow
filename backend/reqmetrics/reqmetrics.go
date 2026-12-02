// Package reqmetrics records one row per outgoing HTTP round trip to a
// third-party API so the admin console can chart request volume and status-code
// outcomes over time. It is exposed as an http.RoundTripper that wraps a base
// transport: clients opt in by labelling their *http.Client with Transport.
//
// Recording is best-effort and fully off the request hot path — round trips are
// handed to a buffered channel drained by a single background writer, and are
// dropped (never blocked) if the buffer is full. A failed insert is ignored:
// telemetry must never break a real request.
package reqmetrics

import (
	"github.com/Jumpst3r/amberglow/backend/ext"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// record is a single round trip awaiting persistence.
type record struct {
	api        string
	host       string
	method     string
	status     int // 0 when the transport returned an error (no response)
	durationMs int
}

// buffer is intentionally generous: the upstream APIs are rate-limited to a few
// requests per second, so 1024 absorbs any realistic burst without blocking.
var ch = make(chan record, 1024)

func init() {
	logging.GoForever("reqmetrics.worker", func() { worker() })
}

// worker is the sole DB writer; serialising inserts keeps connection use trivial.
func worker() {
	for r := range ch {
		if err := db.InsertUpstreamRequest(r.api, r.host, r.method, r.status, r.durationMs); err != nil {
			insertErrors.Add(1)
		}
		reportLosses()
	}
}

// Losses are counted, not logged per record: the point of dropping is that
// the system is already overloaded. At most one summary line a minute says
// how much of the upstream-request chart is missing and why.
var (
	dropped      atomic.Int64
	insertErrors atomic.Int64
	lastReport   atomic.Int64 // unix nanos
)

const reportEvery = time.Minute

func reportLosses() {
	now := time.Now().UnixNano()
	last := lastReport.Load()
	if now-last < int64(reportEvery) || !lastReport.CompareAndSwap(last, now) {
		return
	}
	d, e := dropped.Swap(0), insertErrors.Swap(0)
	if d == 0 && e == 0 {
		return
	}
	slog.Warn("upstream request metrics lost",
		slog.String("event", "reqmetrics.lost"),
		slog.String("component", "reqmetrics"),
		slog.Int64("dropped_buffer_full", d),
		slog.Int64("insert_errors", e),
	)
}

// emit enqueues a record, dropping it if the buffer is full so a recording
// backlog can never stall an in-flight request.
func emit(r record) {
	if !ext.RecordAnalytics {
		// Only the operator dashboards read this log (ext.RecordAnalytics).
		return
	}
	select {
	case ch <- r:
	default:
		dropped.Add(1)
		reportLosses()
	}
}

// transport is the recording http.RoundTripper returned by Transport.
type transport struct {
	api  string
	base http.RoundTripper
}

// Transport wraps base so every round trip it performs is recorded under the
// given API name. A nil base uses http.DefaultTransport.
func Transport(api string, base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &transport{api: api, base: base}
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := t.base.RoundTrip(req)
	durationMs := int(time.Since(start).Milliseconds())

	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	emit(record{
		api:        t.api,
		host:       req.URL.Host,
		method:     req.Method,
		status:     status,
		durationMs: durationMs,
	})
	return resp, err
}
