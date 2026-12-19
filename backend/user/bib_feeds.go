package user

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/library"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/secevent"
)

// Bibliography feeds: a secret URL per collection (or the whole library) that
// serves its BibTeX to anything able to fetch a plain URL. Overleaf's
// "New file → From external URL" is the reason they exist: it fetches with a
// bare GET, no cookies or headers, and fetches again when the user presses
// Refresh on the file. The secret in the path is therefore the only thing
// gating the response.

// libraryFeedScope addresses the whole library, as it does for exports.
const libraryFeedScope = "__all"

// bibFeedPathPrefix is where feeds are served. The ".bib" suffix is cosmetic —
// Overleaf names the file itself — but makes the link read as what it is.
const bibFeedPathPrefix = "/api/bib/"

// RegisterBibFeedRoutes adds the owner's feed management endpoints. The group
// must already require an approved session.
func RegisterBibFeedRoutes(r *gin.RouterGroup) {
	r.GET("/bib-feeds/:scope", getBibFeedHandler)
	r.POST("/bib-feeds/:scope", middleware.RateLimiter(middleware.WriteLimit()), createBibFeedHandler)
	r.DELETE("/bib-feeds/:scope", deleteBibFeedHandler)
}

// RegisterPublicBibFeedRoutes adds the unauthenticated feed endpoint.
func RegisterPublicBibFeedRoutes(r *gin.RouterGroup) {
	r.GET("/bib/:file", middleware.RateLimiter(middleware.BibFeedLimit()), serveBibFeedHandler)
}

// tagFeedPrefix marks a :scope naming a tag rather than a collection.
const tagFeedPrefix = "tag:"

// resolveFeedScope turns the :scope parameter into what the feed covers:
// "__all" for the library, "tag:<id>" for one of the caller's tags, or a
// collection id. Only collections the caller owns can have a feed: a feed of a
// collection shared with them would hand its owner's metadata to whoever holds
// the link, outliving the share.
func resolveFeedScope(c *gin.Context, userID string) (db.FeedScope, bool) {
	scope := c.Param("scope")
	if scope == libraryFeedScope {
		return db.FeedScope{}, true
	}
	if tagID, ok := strings.CutPrefix(scope, tagFeedPrefix); ok {
		if _, err := uuid.Parse(tagID); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid tag id"})
			return db.FeedScope{}, false
		}
		tag, err := db.GetTagByID(userID, tagID)
		if err != nil {
			logging.Ctx(c.Request.Context()).Errorf("bibFeed: resolve tag %q: %v", tagID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load tag"})
			return db.FeedScope{}, false
		}
		if tag == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "tag not found"})
			return db.FeedScope{}, false
		}
		return db.FeedScope{TagID: tag.ID}, true
	}
	if _, err := uuid.Parse(scope); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scope must be __all, tag:<id> or a collection id"})
		return db.FeedScope{}, false
	}
	col, err := library.Resolve(userID, scope)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("bibFeed: resolve %q: %v", scope, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load collection"})
		return db.FeedScope{}, false
	}
	if col == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
		return db.FeedScope{}, false
	}
	return db.FeedScope{CollectionID: col.ID}, true
}

func bibFeedJSON(f *db.BibFeed) gin.H {
	return gin.H{
		"id":            f.ID,
		"collection_id": f.CollectionID,
		"tag_id":        f.TagID,
		"path":          bibFeedPathPrefix + f.Token + ".bib",
		"created_at":    f.CreatedAt,
		"last_used_at":  f.LastUsedAt,
	}
}

func getBibFeedHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	scope, ok := resolveFeedScope(c, user.Email)
	if !ok {
		return
	}
	f, err := db.GetBibFeed(user.Email, scope)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("bibFeed get: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load feed"})
		return
	}
	// A feed whose link cannot be recovered (sealed under a JWT_SECRET since
	// replaced) reads as none: the page offers a new link, which replaces it.
	if f == nil || f.Token == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "no feed for this collection"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, bibFeedJSON(f))
}

// createBibFeedHandler issues a new link, replacing any existing one: the
// same call makes the first link and rotates a leaked one.
func createBibFeedHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	// "Revoke every token" deletes feed links; a session it revoked must not
	// make a new one while Auth's cached check still lets it through.
	tokenVersion, err := db.GetTokenVersion(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("bibFeed create: token version: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create link"})
		return
	}
	if !middleware.SameGeneration(c, user, tokenVersion) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "session has been revoked", "code": "session_revoked"})
		return
	}
	scope, ok := resolveFeedScope(c, user.Email)
	if !ok {
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate link"})
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	f, err := db.ReplaceBibFeed(uuid.New().String(), user.Email, scope, token)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("bibFeed create: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create link"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.BibFeedCreated, Subject: user.Email, Target: f.ID, Detail: map[string]any{"scope": c.Param("scope")}})
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, bibFeedJSON(f))
}

func deleteBibFeedHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	scope, ok := resolveFeedScope(c, user.Email)
	if !ok {
		return
	}
	if err := db.DeleteBibFeed(user.Email, scope); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("bibFeed delete: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to turn off link"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.BibFeedRevoked, Subject: user.Email, Detail: map[string]any{"scope": c.Param("scope")}})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// A feed is fetched when someone presses Refresh, so a few a minute is
// generous; the cap is per feed rather than per IP because every Overleaf
// user's fetch arrives from the same few Overleaf proxy addresses.
const (
	bibFeedBurst     = 20
	bibFeedPerSecond = 0.2
)

// serveBibFeedHandler is public. Every failure — malformed, unknown, rotated,
// owner not approved, collection gone — is the same 404, so the endpoint says
// nothing about which links exist.
func serveBibFeedHandler(c *gin.Context) {
	// The response is gated by the secret in the path alone, so no cache
	// between here and Overleaf may keep it past a rotation, and a refresh
	// must see the library as it is now.
	c.Header("Cache-Control", "private, no-store, max-age=0")
	c.Header("X-Robots-Tag", "noindex, nofollow")

	notFound := func() { c.String(http.StatusNotFound, "bibliography feed not found\n") }

	token := strings.TrimSuffix(c.Param("file"), ".bib")
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		notFound()
		return
	}
	f, err := db.LookupBibFeed(token)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("bibFeed serve: lookup: %v", err)
		c.String(http.StatusInternalServerError, "failed to load bibliography\n")
		return
	}
	if f == nil {
		notFound()
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	allowed, err := db.ConsumeRateLimit(ctx, "bibfeed|"+f.ID, bibFeedBurst, bibFeedPerSecond, 1)
	cancel()
	// A limiter outage leaves the per-IP budget on the route as the bound.
	if err == nil && !allowed {
		c.Header("Retry-After", "10")
		c.String(http.StatusTooManyRequests, "too many requests for this feed; try again shortly\n")
		return
	}

	var docs []db.Document
	fileName := "library"
	switch {
	case f.TagID != "":
		// The foreign key removes a feed with its tag; GetTagByID checks the
		// tag still belongs to the feed's owner.
		tag, terr := db.GetTagByID(f.UserID, f.TagID)
		if terr != nil || tag == nil {
			notFound()
			return
		}
		fileName = tag.Name
		docs, err = db.ListDocumentsForCitationByTag(f.UserID, tag.ID)
	case f.CollectionID == "":
		docs, err = db.ListDocumentsForCitationByUser(f.UserID)
	default:
		// The foreign key removes a feed with its collection; the owner check
		// is for a collection that has changed hands since the link was made.
		col, cerr := db.GetCollectionByID(f.CollectionID)
		if cerr != nil || col == nil || col.OwnerID != f.UserID {
			notFound()
			return
		}
		fileName = col.Name
		docs, err = db.ListDocumentsForCitationBySubtree(f.UserID, col.ID)
	}
	if err != nil {
		logging.Ctx(ctx).Errorf("bibFeed serve: documents: %v", err)
		c.String(http.StatusInternalServerError, "failed to load bibliography\n")
		return
	}

	// An empty collection still answers 200: Overleaf refuses to link a URL
	// that fails, and a project is often set up before its first paper.
	body := "% No papers here yet.\n"
	if len(docs) > 0 {
		AssignCitationKeys(f.UserID, docs)
		body, err = bibgen.Render(bibgen.FromDocuments(docs), bibgen.FormatBibTeX)
		if err != nil {
			logging.Ctx(ctx).Errorf("bibFeed serve: render: %v", err)
			c.String(http.StatusInternalServerError, "failed to render bibliography\n")
			return
		}
	}

	name := sanitizeFileName(fileName)
	if name == "" {
		name = "bibliography"
	}
	c.Header("Content-Type", bibgen.FormatBibTeX.ContentType())
	c.Header("Content-Disposition", mime.FormatMediaType("inline",
		map[string]string{"filename": name + ".bib"}))
	c.String(http.StatusOK, body)
}
