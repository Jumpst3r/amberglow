package conversation

import (
	"context"
	"fmt"
	"sync"

	"github.com/Jumpst3r/amberglow/backend/rag"
)

// A request's query embeddings, shared by every search it runs. The same
// question is embedded by searches that run at once (a drill-down and its
// fallback, a filtered search and the unfiltered one) and again by research
// (reading a paper searches with the question): each text is embedded once,
// and a search that needs a text another is already embedding waits for it.

// embedTexts is the embedding call; tests replace it.
var embedTexts = rag.EmbedTextsCtx

type embedCacheKey struct{}

type embedEntry struct {
	done chan struct{}
	vec  []float32
	err  error
}

type embedCache struct {
	// ctx is the request's: an embedding outlives the search that started
	// it, since a search started alongside may be cancelled while another
	// waits for the same text.
	ctx context.Context
	mu  sync.Mutex
	m   map[string]*embedEntry
}

// withEmbedCache returns ctx carrying a fresh per-request embedding cache.
func withEmbedCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, embedCacheKey{}, &embedCache{ctx: ctx, m: map[string]*embedEntry{}})
}

// embedQueries embeds texts through the request's cache, when ctx has one,
// in one call for those not already embedded or being embedded.
func embedQueries(ctx context.Context, texts []string) ([][]float32, error) {
	c, _ := ctx.Value(embedCacheKey{}).(*embedCache)
	if c == nil {
		return embedTexts(ctx, texts)
	}
	entries := make([]*embedEntry, len(texts))
	var mine []string
	var mineEntries []*embedEntry
	c.mu.Lock()
	for i, t := range texts {
		e := c.m[t]
		if e == nil {
			e = &embedEntry{done: make(chan struct{})}
			c.m[t] = e
			mine = append(mine, t)
			mineEntries = append(mineEntries, e)
		}
		entries[i] = e
	}
	c.mu.Unlock()

	if len(mine) > 0 {
		vecs, err := embedTexts(c.ctx, mine)
		if err == nil && len(vecs) != len(mine) {
			err = fmt.Errorf("expected %d embeddings, got %d", len(mine), len(vecs))
		}
		c.mu.Lock()
		for i, e := range mineEntries {
			if err != nil {
				e.err = err
				delete(c.m, mine[i]) // a later search may try again
			} else {
				e.vec = vecs[i]
			}
			close(e.done)
		}
		c.mu.Unlock()
	}

	out := make([][]float32, len(texts))
	for i, e := range entries {
		select {
		case <-e.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if e.err != nil {
			return nil, e.err
		}
		out[i] = e.vec
	}
	return out, nil
}
