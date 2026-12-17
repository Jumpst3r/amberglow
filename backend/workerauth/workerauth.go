// Package workerauth guards the ingestion worker's internal HTTP endpoints
// (the wake-up kick and PDF inspection) with a shared bearer token.
//
// The worker listens on an internal address, but "internal" is only as narrow
// as the network around it: anything else on that network (another app in a
// shared Container Apps environment, a compromised neighbour container) could
// otherwise make the worker parse PDFs for it, on its CPU and its slots. The
// API and the worker are given the same WORKER_INTERNAL_TOKEN; callers send
// it with SetHeader and the worker checks it with Require.
//
// Without the variable the endpoints stay open, as they were, so an install
// that has not set it keeps working; both processes log a warning at startup.
package workerauth

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// EnvVar names the shared token.
const EnvVar = "WORKER_INTERNAL_TOKEN"

// Token returns the configured token, or "" when none is set.
func Token() string { return strings.TrimSpace(os.Getenv(EnvVar)) }

// Configured reports whether a token is set.
func Configured() bool { return Token() != "" }

// SetHeader adds the token to a request bound for the worker. It does nothing
// when no token is configured.
func SetHeader(req *http.Request) {
	if t := Token(); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
}

// Require wraps an internal endpoint so that, when a token is configured, a
// request without it is refused with 401. The comparison takes the same time
// whatever the presented value.
func Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := Token()
		if want == "" {
			next.ServeHTTP(w, r)
			return
		}
		if !valid(r.Header.Get("Authorization"), want) {
			logRefused(r)
			w.Header().Set("WWW-Authenticate", `Bearer realm="ingestion-worker"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func valid(header, want string) bool {
	got, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		return false
	}
	// Hashing first makes the comparison independent of the lengths too.
	a := sha256.Sum256([]byte(strings.TrimSpace(got)))
	b := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// lastRefusalLog throttles the refusal log line: a caller hammering the
// endpoint must not flood the logs.
var lastRefusalLog atomic.Int64

func logRefused(r *http.Request) {
	now := time.Now().UnixNano()
	last := lastRefusalLog.Load()
	if now-last < int64(time.Minute) || !lastRefusalLog.CompareAndSwap(last, now) {
		return
	}
	logging.Warnf("[workerauth] refused %s %s from %s: missing or wrong %s (further refusals this minute are not logged)",
		r.Method, r.URL.Path, r.RemoteAddr, EnvVar)
}

// WarnIfUnset logs, once at startup, that the worker's internal endpoints are
// open because no token is configured. role names the process for the line.
func WarnIfUnset(role string) {
	if Configured() {
		return
	}
	logging.Warnf("%s: %s is not set, so the ingestion worker's internal endpoints (wake-up, PDF inspection) accept requests from anything that can reach the worker; set the same random value on the API and the worker", role, EnvVar)
}
