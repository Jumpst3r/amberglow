package user

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

// ── Author identities for library search ────────────────────────────────────
//
// The library search lists the authors whose names match the query, from the
// bylines already in the library. A byline is only a name; this says who the
// name is — the OpenAlex profile, its ORCID, the affiliation given on the
// paper — so a row can show them and offer to follow that person.
//
//	POST /api/user/author-identities  {authors: [{name, doi}]}  → {identities: [...]}
//
// Each name is resolved against one paper it appears on (see
// openalex.ResolveAuthor), and the answer is cached by (DOI, name), misses
// included, so a repeated search costs no upstream call.

// maxAuthorIdentities caps the names one request may ask about: the search
// shows a handful of author rows, never a whole library.
const maxAuthorIdentities = 10

// authorIdentityConcurrency bounds the OpenAlex calls one request makes.
const authorIdentityConcurrency = 4

type authorIdentityQuery struct {
	Name string `json:"name"`
	DOI  string `json:"doi"`
}

type authorIdentityResult struct {
	Name string `json:"name"`
	DOI  string `json:"doi"`
	// Identity is nil when the name could not be placed on the paper, or
	// when OpenAlex is switched off and nothing was cached.
	Identity *openalex.Author `json:"identity"`
}

// Seams for tests.
var (
	resolveAuthorIdentity = func(ctx context.Context, doi, name string) (*openalex.Author, error) {
		return resolveAuthorOnPaper(ctx, doi, name)
	}
	getCachedAuthorIdentity = db.GetAuthorIdentity
	putCachedAuthorIdentity = db.PutAuthorIdentity
)

func authorIdentitiesHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var req struct {
		Authors []authorIdentityQuery `json:"authors"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	if len(req.Authors) > maxAuthorIdentities {
		c.JSON(http.StatusBadRequest, gin.H{"error": "too many authors"})
		return
	}
	disableOpenAlex := false
	if user != nil {
		if _, _, _, oa, err := db.GetIntegrationPrefs(user.Email); err == nil {
			disableOpenAlex = oa
		}
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	results := resolveAuthorIdentities(ctx, req.Authors, !disableOpenAlex)
	c.JSON(http.StatusOK, gin.H{"identities": results})
}

// resolveAuthorIdentities answers each query from the cache, or from OpenAlex
// when lookup is allowed. Results come back in the order asked.
func resolveAuthorIdentities(ctx context.Context, queries []authorIdentityQuery, lookup bool) []authorIdentityResult {
	results := make([]authorIdentityResult, len(queries))
	sem := make(chan struct{}, authorIdentityConcurrency)
	var wg sync.WaitGroup
	for i, q := range queries {
		name := clipRunes(strings.TrimSpace(q.Name), 200)
		doi := strings.TrimSpace(q.DOI)
		results[i] = authorIdentityResult{Name: name, DOI: doi}
		key := normalizeAuthorName(name)
		if key == "" || doi == "" || len(doi) > 300 {
			continue
		}
		if cached, err := getCachedAuthorIdentity(doi, key); err != nil {
			logging.Ctx(ctx).Warnf("authorIdentities: reading cache: %v", err)
		} else if cached != nil {
			if cached.AuthorID != "" {
				results[i].Identity = &openalex.Author{
					ID: cached.AuthorID, Name: cached.Name, ORCID: cached.ORCID, Affiliation: cached.Affiliation,
				}
			}
			continue
		}
		if !lookup {
			continue
		}
		wg.Add(1)
		go func(i int, doi, name, key string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			found, err := resolveAuthorIdentity(ctx, doi, name)
			if err != nil {
				// Not cached: an upstream failure says nothing about the name.
				logging.Ctx(ctx).Warnf("authorIdentities: resolving: %v", err)
				return
			}
			results[i].Identity = found
			var row *db.AuthorIdentity
			if found != nil {
				row = &db.AuthorIdentity{AuthorID: found.ID, Name: found.Name, ORCID: found.ORCID, Affiliation: found.Affiliation}
			}
			if err := putCachedAuthorIdentity(doi, key, row); err != nil {
				logging.Ctx(ctx).Warnf("authorIdentities: writing cache: %v", err)
			}
		}(i, doi, name, key)
	}
	wg.Wait()
	return results
}
