package user

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

func TestResolveAuthorIdentities(t *testing.T) {
	origResolve, origGet, origPut := resolveAuthorIdentity, getCachedAuthorIdentity, putCachedAuthorIdentity
	defer func() {
		resolveAuthorIdentity, getCachedAuthorIdentity, putCachedAuthorIdentity = origResolve, origGet, origPut
	}()

	cache := map[string]*db.AuthorIdentity{
		"10.1/cached|ada lovelace": {AuthorID: "A1", Name: "Ada Lovelace", ORCID: "0000-0001"},
		"10.1/miss|nobody":         {AuthorID: ""},
	}
	var calls atomic.Int32
	puts := map[string]*db.AuthorIdentity{}
	getCachedAuthorIdentity = func(doi, key string) (*db.AuthorIdentity, error) { return cache[doi+"|"+key], nil }
	putCachedAuthorIdentity = func(doi, key string, a *db.AuthorIdentity) error { puts[doi+"|"+key] = a; return nil }
	resolveAuthorIdentity = func(_ context.Context, doi, name string) (*openalex.Author, error) {
		calls.Add(1)
		switch doi {
		case "10.1/fresh":
			return &openalex.Author{ID: "A2", Name: "Ada Example", Affiliation: "Example Labs"}, nil
		case "10.1/down":
			return nil, errors.New("upstream down")
		}
		return nil, nil
	}

	got := resolveAuthorIdentities(context.Background(), []authorIdentityQuery{
		{Name: "Ada Lovelace", DOI: "10.1/cached"},
		{Name: "Nobody", DOI: "10.1/miss"},
		{Name: "Ada Example", DOI: "10.1/fresh"},
		{Name: "Someone", DOI: "10.1/down"},
		{Name: "No Paper", DOI: ""},
	}, true)

	if len(got) != 5 {
		t.Fatalf("got %d results, want one per query", len(got))
	}
	if got[0].Identity == nil || got[0].Identity.ID != "A1" {
		t.Errorf("cached identity not served: %+v", got[0])
	}
	if got[1].Identity != nil {
		t.Errorf("cached miss served an identity: %+v", got[1])
	}
	if got[2].Identity == nil || got[2].Identity.Affiliation != "Example Labs" {
		t.Errorf("fresh lookup not returned: %+v", got[2])
	}
	if got[3].Identity != nil || got[4].Identity != nil {
		t.Errorf("failed or impossible lookups returned identities: %+v %+v", got[3], got[4])
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("OpenAlex was called %d times, want 2 (cache hits and DOI-less names skip it)", n)
	}
	if a, ok := puts["10.1/fresh|ada example"]; !ok || a == nil || a.AuthorID != "A2" {
		t.Errorf("fresh answer not cached: %+v", puts)
	}
	if _, ok := puts["10.1/down|someone"]; ok {
		t.Error("an upstream failure was cached as a miss")
	}

	// With OpenAlex switched off, only the cache answers.
	calls.Store(0)
	got = resolveAuthorIdentities(context.Background(), []authorIdentityQuery{
		{Name: "Ada Lovelace", DOI: "10.1/cached"},
		{Name: "Ada Example", DOI: "10.1/other"},
	}, false)
	if got[0].Identity == nil || got[1].Identity != nil || calls.Load() != 0 {
		t.Errorf("lookup=false: got %+v with %d calls", got, calls.Load())
	}
}
