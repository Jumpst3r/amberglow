package conversation

import (
	"context"
	"sync"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// overviewCache remembers the document overviews one request has already
// loaded. The reranker loads overviews for every candidate paper; the answer
// prompt then needs them again for the subset that survived. With the cache
// on the context the second lookup is served from memory instead of a second
// Postgres round trip.
type overviewCache struct {
	mu sync.Mutex
	m  map[string]db.DocumentOverview
	// missing records ids the database had no row for, so they are not
	// queried again either.
	missing map[string]bool
}

type overviewCacheKey struct{}

// withOverviewCache returns ctx carrying a fresh per-request overview cache.
func withOverviewCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, overviewCacheKey{}, &overviewCache{
		m:       make(map[string]db.DocumentOverview),
		missing: make(map[string]bool),
	})
}

// documentOverviews is db.GetDocumentOverviews through the request's cache,
// when ctx has one.
func documentOverviews(ctx context.Context, ids []string) (map[string]db.DocumentOverview, error) {
	ids = libraryDocIDs(ids)
	c, _ := ctx.Value(overviewCacheKey{}).(*overviewCache)
	if c == nil {
		return db.GetDocumentOverviews(ids)
	}
	c.mu.Lock()
	var todo []string
	for _, id := range ids {
		if _, ok := c.m[id]; !ok && !c.missing[id] {
			todo = append(todo, id)
		}
	}
	c.mu.Unlock()

	if len(todo) > 0 {
		_, span := tracing.Tracer().Start(ctx, "rag.overviews")
		span.SetAttributes(attribute.Int("rag.overviews.docs", len(todo)))
		fetched, err := db.GetDocumentOverviews(todo)
		span.End()
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		for _, id := range todo {
			if ov, ok := fetched[id]; ok {
				c.m[id] = ov
			} else {
				c.missing[id] = true
			}
		}
		c.mu.Unlock()
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]db.DocumentOverview, len(ids))
	for _, id := range ids {
		if ov, ok := c.m[id]; ok {
			out[id] = ov
		}
	}
	return out, nil
}
