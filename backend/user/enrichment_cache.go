package user

import (
	"strings"
	"sync"
	"time"
)

// enrichmentCache keeps recent /paper-enrichment answers in memory per
// replica. Discovery calls the endpoint each time a reader opens a paper, and
// the same paper is opened again and again (back and forth in a feed, by
// several readers of one shared collection), each time a live OpenAlex call.
// OpenAlex's record for a work changes slowly, so a day-old answer is fine.
//
// Only answers OpenAlex actually gave are cached, including "no such work":
// an upstream error is never remembered.
type enrichmentCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	entries map[string]enrichmentEntry
	now     func() time.Time
}

type enrichmentEntry struct {
	value   paperEnrichment
	expires time.Time
}

func newEnrichmentCache(ttl time.Duration, max int) *enrichmentCache {
	return &enrichmentCache{ttl: ttl, max: max, entries: map[string]enrichmentEntry{}, now: time.Now}
}

// paperEnrichments holds ~2k entries of a few KB each (abstracts): a few MB.
var paperEnrichments = newEnrichmentCache(24*time.Hour, 2000)

func enrichmentKey(doi string) string {
	return strings.ToLower(strings.TrimSpace(doi))
}

func (c *enrichmentCache) get(doi string) (paperEnrichment, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[enrichmentKey(doi)]
	if !ok {
		return paperEnrichment{}, false
	}
	if c.now().After(e.expires) {
		delete(c.entries, enrichmentKey(doi))
		return paperEnrichment{}, false
	}
	return e.value, true
}

func (c *enrichmentCache) put(doi string, v paperEnrichment) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.entries) >= c.max {
		for k, e := range c.entries {
			if now.After(e.expires) {
				delete(c.entries, k)
			}
		}
		// Still full of live entries: drop arbitrary ones (map order) to make
		// room. Recency is not worth tracking for a cache this cheap to refill.
		for k := range c.entries {
			if len(c.entries) < c.max {
				break
			}
			delete(c.entries, k)
		}
	}
	c.entries[enrichmentKey(doi)] = enrichmentEntry{value: v, expires: now.Add(c.ttl)}
}
