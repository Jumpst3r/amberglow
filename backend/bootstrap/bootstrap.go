// Package bootstrap holds shared startup logic invoked by every cmd binary
// (cmd/api, cmd/worker) before it builds its own role-specific surface.
package bootstrap

import (
	"context"
	"os"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobevents"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// CommonRequired are env vars every binary in this module needs. The model
// APIs are checked by package aiprovider (or the deployment's own setup).
var CommonRequired = []string{
	"POSTGRES_URL",
}

// MustHaveEnv fatals if any of the requested env vars is unset.
func MustHaveEnv(keys ...string) {
	var missing []string
	for _, key := range keys {
		if os.Getenv(key) == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		logging.Fatalf("Missing required environment variables: %s", strings.Join(missing, ", "))
	}
}

// Options picks the role-specific parts of InitInfra.
type Options struct {
	// JobEventsListener holds a LISTEN connection open to relay job events to
	// this process's SSE subscribers. Only the API serves those; a worker
	// still publishes events (pg_notify needs no listener) and would only
	// spend one of the server's few connection slots per replica on it.
	JobEventsListener bool
}

// InitInfra runs the shared infrastructure init (tracing, blob, db, jobs,
// rag) and returns a shutdown function the caller must defer.
//
// Callers must invoke MustHaveEnv before this so missing config fails fast.
func InitInfra(opts Options) func() {
	tracing.Init()
	// LangSmith sees only the operator's own activity (see tracing.ExportAllowed).
	tracing.SetAdminCheck(func(id string) bool { return middleware.ResolveRole(id) == "admin" })
	blob.Init()
	db.Init()
	// Rate limit buckets are shared state now, so something has to retire the
	// ones that have gone quiet. Every replica sweeps; the deletes are
	// idempotent.
	db.StartRateLimitBucketSweeper()
	jobs.Init()
	// Every role publishes (pg_notify needs no listener); only the API
	// listens and relays to the open streams.
	db.OnInboxChanged = func(userIDs ...string) {
		jobevents.PublishTopic(jobevents.TopicNotifications, userIDs...)
	}
	db.OnConversationSaved = func(userID string) {
		jobevents.PublishTopic(jobevents.TopicConversations, userID)
	}
	if opts.JobEventsListener {
		jobevents.Init()
	}
	rag.Init()

	return func() {
		tracing.Shutdown(context.Background())
	}
}
