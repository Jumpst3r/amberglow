package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Jumpst3r/amberglow/backend/avatarproxy"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"mime"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Jumpst3r/amberglow/backend/admin"
	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/auth"
	"github.com/Jumpst3r/amberglow/backend/authz"
	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/bootstrap"
	"github.com/Jumpst3r/amberglow/backend/clientlog"
	"github.com/Jumpst3r/amberglow/backend/conversation"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/email"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"github.com/Jumpst3r/amberglow/backend/jobevents"
	"github.com/Jumpst3r/amberglow/backend/libraryassistant"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/mcpauth"
	"github.com/Jumpst3r/amberglow/backend/mcpserver"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/modelcheck"
	"github.com/Jumpst3r/amberglow/backend/notes"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
	"github.com/Jumpst3r/amberglow/backend/parserexec"
	"github.com/Jumpst3r/amberglow/backend/pdfinspect"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/reqstats"
	"github.com/Jumpst3r/amberglow/backend/rerank"
	"github.com/Jumpst3r/amberglow/backend/signup"
	"github.com/Jumpst3r/amberglow/backend/user"
	"github.com/Jumpst3r/amberglow/backend/workerauth"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

func main() {
	logging.Init("backend")
	bootstrap.MustHaveEnv(append(bootstrap.CommonRequired,
		"JWT_SECRET",
	)...)
	// A short JWT_SECRET is reported loudly rather than refused: production
	// and installs configured by hand set their own, and its length is not
	// known here, so refusing could stop a running site on upgrade. The
	// compose setup generates 32 random bytes (backend/docker/secrets.sh).
	if problem := middleware.JWTSecretProblem(); problem != "" {
		logging.Errorf("SECURITY: %s", problem)
	}
	if problem := middleware.SessionMaxAgeProblem(); problem != "" {
		logging.Errorf("%s", problem)
	}

	// Before anything stages a file: from here on every temp file this
	// process makes lands in the unlistable staging root.
	if err := staging.Init(); err != nil {
		logging.Errorf("staging area not private: %v (staged uploads stay in the shared temp directory)", err)
	}
	hardenAgainstParsers()

	shutdown := bootstrap.InitInfra(bootstrap.Options{JobEventsListener: true})
	defer shutdown()
	// Link tokens from before they were hashed: seal them and clear the
	// plaintext (see db/link_tokens.go). Until then they still resolve.
	logging.Go("db.SealLegacyLinkTokens", func() {
		n, err := db.SealLegacyLinkTokens()
		if err != nil {
			logging.Errorf("link tokens: converting stored plaintext: %v", err)
		}
		if n > 0 {
			logging.Infof("link tokens: %d stored as hashes, plaintext cleared", n)
		}
	})

	auth.Init()
	if !auth.SignInConfigured() {
		logging.Fatalf("no way to sign in: set AMBERGLOW_PASSWORD (or AMBERGLOW_PASSWORD_FILE)")
	}
	// Multi-user installs decide who may create an account (SIGNUP_MODE),
	// unless the deployment brought its own policy.
	if auth.HasProviders() && ext.Signup == nil {
		mode, err := signup.FromEnv()
		if err != nil {
			logging.Fatalf("%v", err)
		}
		ext.Signup = signup.Policy{Mode: mode}
	}
	llm.Init()
	rerank.Init()
	// Tell a self-hoster early when their models do not answer, rather than
	// when the first paper fails to process. In the background, and skipped
	// for a deployment's own model setup (see modelcheck.Start).
	modelcheck.Start()
	// Payload indexes for filtered search. The worker also creates them when
	// it starts, but it may not be running, so the API does it too rather than
	// leave a new install unindexed until the next upload. In the background:
	// a slow Qdrant must not hold up boot.
	logging.Go("rag.EnsurePayloadIndexes", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := rag.EnsurePayloadIndexes(ctx); err != nil {
			logging.Errorf("qdrant payload indexes: %v", err)
		}
	})

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(middleware.StructuredRecovery(), middleware.RequestLogger())
	// Deployment middleware that must see every request before anything else
	// answers it, CORS preflights included.
	ext.RunEngine(r)
	// Multipart bodies above this spill to temp files, well below the upload
	// limit, so a few concurrent uploads cannot exhaust the process's memory.
	r.MaxMultipartMemory = 16 << 20
	// Every request body is capped (1 MiB) unless its route raises the cap
	// with middleware.MaxBody; see middleware/bodylimit.go.
	r.Use(middleware.BodyLimit(middleware.DefaultBodyLimit))

	// Restrict which upstream hops are trusted for X-Forwarded-For so a client
	// cannot spoof its source IP (which keys the unauthenticated rate limiter).
	// By default only the loopback + private ranges a reverse proxy usually
	// lives in are trusted; override with
	// TRUSTED_PROXIES (comma-separated IPs/CIDRs) for other topologies.
	trustedProxies := []string{"127.0.0.1/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"}
	if tp := os.Getenv("TRUSTED_PROXIES"); tp != "" {
		trustedProxies = trustedProxies[:0]
		for _, p := range strings.Split(tp, ",") {
			if p = strings.TrimSpace(p); p != "" {
				trustedProxies = append(trustedProxies, p)
			}
		}
	}
	if err := r.SetTrustedProxies(trustedProxies); err != nil {
		logging.Fatalf("failed to set trusted proxies: %v", err)
	}

	// Security headers middleware.
	r.Use(func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Header("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		c.Header("Content-Security-Policy", strings.Join([]string{
			"default-src 'self'",
			"script-src 'self'",
			"style-src 'self' 'unsafe-inline'",
			"font-src 'self'",
			// Avatars come through /api/avatar; no third-party image host.
			"img-src 'self' data:",
			"connect-src 'self' blob:",
			"frame-src 'none'",
			"object-src 'none'",
			"base-uri 'self'",
		}, "; "))
		c.Next()
	})

	allowedOrigins := middleware.AllowedOrigins()
	r.Use(cors.New(cors.Config{
		AllowOriginFunc: func(origin string) bool {
			// Browser extensions (chrome-extension://, moz-extension://) call the
			// API with bearer auth; allow any extension origin.
			if strings.HasPrefix(origin, "chrome-extension://") || strings.HasPrefix(origin, "moz-extension://") {
				return true
			}
			return middleware.OriginAllowed(origin, allowedOrigins)
		},
		// MCP clients that run in a browser (an inspector, a web agent) call
		// the OAuth discovery, registration and token endpoints from their
		// own origin. None of those reads the session cookie.
		AllowOriginWithContextFunc: func(c *gin.Context, _ string) bool {
			return mcpauth.PublicPath(c.Request.URL.Path)
		},
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Content-Type", "Authorization", shareViewerHeader},
		ExposeHeaders:    []string{middleware.RequestIDHeader, bibgen.HeaderCitationBasis},
		AllowCredentials: true,
	}))

	r.Use(middleware.Auth())
	// Extension tokens are scoped, allowlisted credentials — not sessions. This
	// must sit directly after Auth() and before the first route so that no
	// group (including /mcp below) can be reached with one outside its scope.
	r.Use(middleware.ExtensionScopeGuard())

	// MCP server endpoint (bearer-token auth handled by the handler).
	// upload_document carries a PDF as base64 inside one JSON-RPC message;
	// anything larger than that tool accepts is refused before it is read.
	// mcpauth.Challenge lets a 401 name the OAuth metadata that leads an MCP
	// client to sign-in; RegisterWellKnown serves that metadata.
	r.Any("/mcp", middleware.MaxBody(mcpserver.MaxRequestBytes), mcpauth.Challenge(), gin.WrapH(mcpserver.Handler()))
	mcpauth.RegisterWellKnown(r)

	api := r.Group("/api")
	// Per-route request counts, error rates and latency for the console.
	api.Use(reqstats.Middleware())
	auth.RegisterRoutes(api)
	// OAuth for MCP clients: registration, authorization, tokens, and the
	// connected apps in settings.
	mcpauth.RegisterRoutes(api)
	// Public: share pages show their owner's avatar to signed-out visitors.
	api.GET("/avatar", middleware.RateLimiter(middleware.AvatarLimit()), avatarproxy.Handler)

	// Public endpoint: share link preview (no sensitive data, no auth required).
	api.GET("/share/preview/:token", middleware.RateLimiter(middleware.PublicShareLimit()), func(c *gin.Context) {
		token := c.Param("token")
		sl, err := db.GetShareLinkByToken(token)
		if err != nil || sl == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "share link not found"})
			return
		}
		if sl.Revoked {
			c.JSON(http.StatusGone, gin.H{"error": "this share link has been revoked"})
			return
		}
		if sl.IsExpired() {
			c.JSON(http.StatusGone, gin.H{"error": "this share link has expired"})
			return
		}
		col, err := db.GetCollectionByID(sl.CollectionID)
		if err != nil || col == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
			return
		}
		if !ownerSharing(c, col.OwnerID) {
			return
		}
		docCount, _ := db.CountDocumentsByCollectionID(sl.CollectionID)
		collectionTree, _ := db.CollectionPreviewTree(sl.CollectionID)

		// A handful of documents for the public preview cards: the owner-curated
		// set if they picked one, otherwise the most recent documents.
		previewDocs := sharePreviewDocuments(sl)

		// Team: owner + members who accepted the invite.
		// Public: no account identifier, and no name that is really an
		// email address. Anyone holding the link sees this before joining.
		type teamMember struct {
			Name      string `json:"name"`
			AvatarURL string `json:"avatar_url"`
		}
		var team []teamMember

		// Add owner.
		ownerName := "The owner"
		if u, err := db.GetUserByID(col.OwnerID); err == nil && u != nil && u.Username != "" {
			ownerName = publicName(u.Username, "The owner")
		}
		team = append(team, teamMember{
			Name:      ownerName,
			AvatarURL: db.AvatarURLFor(col.OwnerID),
		})

		// Add members.
		members, _ := db.ListCollectionMembers(sl.CollectionID)
		for _, m := range members {
			team = append(team, teamMember{
				Name:      publicName(m.Name, "A member"),
				AvatarURL: db.AvatarURLFor(m.UserID),
			})
		}

		c.JSON(http.StatusOK, gin.H{
			"collection_name": col.Name,
			"owner_name":      ownerName,
			"document_count":  docCount,
			"collection_tree": collectionTree,
			"permission":      sl.Permission,
			"preview_docs":    previewDocs,
			"note":            sl.Note,
			"team":            team,
		})
	})

	// Browser error reports (frontend/src/lib/errorReporting.ts).
	api.POST("/client-errors", middleware.RateLimiter(middleware.ClientErrorLimit()), clientlog.Handler)

	// Public endpoint: read-only conversation share. The response is a
	// deliberately sanitized snapshot; it does not expose the owner's email,
	// trace ID, or any authenticated conversation controls.
	api.GET("/share/conversation/:token", middleware.RateLimiter(middleware.PublicShareLimit()), func(c *gin.Context) {
		link, conv, ok := liveConversationShare(c)
		if !ok {
			return
		}
		// The owner's own file names stay private, as on the PDF route.
		// So do the sources the answer does not cite.
		sources, err := user.PublicConversationSources(json.RawMessage(conv.Sources), conv.StructuredAnswer)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "conversation share not found"})
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{
			"id":                conv.ID,
			"query":             conv.Query,
			"rewritten_query":   conv.RewrittenQuery,
			"answer":            conv.Answer,
			"structured_answer": conv.StructuredAnswer,
			"sources":           sources,
			"error":             conv.Error,
			"message":           conv.Message,
			"created_at":        conv.CreatedAt,
			"expires_at":        link.ExpiresAt,
		})
	})

	// Public PDF endpoint: a conversation share may serve only documents that
	// appear in that conversation's persisted source list and that its answer
	// shows. It never turns the
	// document library's authenticated PDF endpoints into public endpoints.
	api.GET("/share/conversation/:token/pdf/:docID", middleware.RateLimiter(middleware.PublicSharePDFLimit()), func(c *gin.Context) {
		// Only the share page's own viewer may fetch this. Opened directly in a
		// browser tab, the URL would show the browser's PDF viewer and its
		// Download button. This hides that button; it is not access control
		// (the token is), and the viewer necessarily holds the file it shows.
		if c.GetHeader(shareViewerHeader) != "1" {
			c.JSON(http.StatusNotFound, gin.H{"error": "source not found"})
			return
		}
		_, conv, ok := liveConversationShare(c)
		if !ok {
			return
		}
		doc := sharedDocument(conv, c.Param("docID"))
		if doc == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "source not found"})
			return
		}
		// The share token is the only thing gating this file, so it must not
		// outlive a revocation in any cache. The owner's own file name stays
		// private: the reader gets a neutral one.
		anon := *doc
		anon.FileName = user.PublicSourceFileName
		c.Header("X-Content-Type-Options", "nosniff")
		serveDocumentPDF(c, &anon, "inline", "no-store")
	})

	// Public figure endpoint: a figure or table of a paper the shared answer
	// shows, on the same terms as the paper's PDF. It is an <img> on the share
	// page, which cannot send the viewer's header.
	api.GET("/share/conversation/:token/figure/:docID/:key", middleware.RateLimiter(middleware.PublicShareFigureLimit()), func(c *gin.Context) {
		_, conv, ok := liveConversationShare(c)
		if !ok {
			return
		}
		doc := sharedDocument(conv, c.Param("docID"))
		if doc == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "source not found"})
			return
		}
		serveDocumentFigure(c, doc.ID, c.Param("key"), "no-store")
	})

	// Public endpoint: first-page thumbnail for the share-preview card at index
	// :idx. Streams a low-res PNG pre-rendered by the ingestion worker. Returns
	// 404 when the share is gone or no thumbnail exists yet, so the landing page
	// falls back to its metadata facsimile. :idx must match the preview ordering.
	api.GET("/share/preview/:token/thumb/:idx", middleware.RateLimiter(middleware.PublicShareLimit()), func(c *gin.Context) {
		sl, err := db.GetShareLinkByToken(c.Param("token"))
		if err != nil || sl == nil || !sl.IsLive() {
			c.Status(http.StatusNotFound)
			return
		}
		if col, err := db.GetCollectionByID(sl.CollectionID); err != nil || col == nil {
			c.Status(http.StatusNotFound)
			return
		} else if off, err := db.SharesSwitchedOff(col.OwnerID); err != nil || off {
			c.Status(http.StatusNotFound)
			return
		}
		idx, err := strconv.Atoi(c.Param("idx"))
		if err != nil || idx < 0 {
			c.Status(http.StatusNotFound)
			return
		}
		docs := sharePreviewDocuments(sl)
		if idx >= len(docs) {
			c.Status(http.StatusNotFound)
			return
		}
		data, err := blob.DownloadPDF(blob.ThumbnailBlobName(docs[idx].ID))
		if err != nil || len(data) == 0 {
			c.Status(http.StatusNotFound)
			return
		}
		// The bearer token in the path is the only thing gating this image, so
		// it must never outlive a revocation in a shared cache or a browser's
		// back/forward store: revocation is checked above on every request,
		// and an intermediary's copy could not be purged.
		c.Header("Cache-Control", "private, no-store, max-age=0")
		c.Header("Pragma", "no-cache")
		c.Header("Expires", "0")
		c.Data(http.StatusOK, "image/png", data)
	})

	// Public endpoint: a collection's BibTeX behind a secret link, for
	// Overleaf's "From external URL". The link is the only credential.
	user.RegisterPublicBibFeedRoutes(api)

	// Public endpoint: one-click unsubscribe from the weekly digest. The
	// signed token in the link is the only credential.
	email.RegisterPublicRoutes(api)

	// Public endpoint: document count (no sensitive data).
	api.GET("/rag/count", func(c *gin.Context) {
		count, err := db.CountDocuments()
		if err != nil {
			logging.Ctx(c.Request.Context()).Errorf("document count error: %v", err)
			c.JSON(http.StatusOK, gin.H{"count": 0})
			return
		}
		c.JSON(http.StatusOK, gin.H{"count": count})
	})

	// Conversation endpoints; writes are rate limited (middleware.AskLimit)
	// against LLM cost abuse. AuthRequired is enforced at the group level as
	// defense-in-depth.
	conversationRL := middleware.RateLimiter(middleware.AskLimit())
	convGroup := api.Group("")
	convGroup.Use(middleware.AuthRequired())
	convGroup.Use(middleware.ApprovedRequired())
	conversation.RegisterRoutes(convGroup, conversationRL)

	// --- Authenticated document endpoints ---
	docGroup := api.Group("/documents")
	docGroup.Use(middleware.AuthRequired())
	docGroup.Use(middleware.ApprovedRequired())

	// readableDocumentWith returns the document when the authenticated user
	// may read it (rules in package authz), and nil otherwise, so a handler
	// that has checked access does not load the same row again.
	//
	// load reads the row: db.GetDocument for the metadata route, which returns
	// all of it, and db.GetDocumentHeader for the PDF routes, which need only
	// the name and owner and run once per Range chunk of a streamed PDF.
	readableDocumentWith := func(c *gin.Context, docID string, load func(string) (*db.Document, error)) *db.Document {
		u := middleware.GetUser(c)
		if u == nil {
			return nil
		}
		doc, err := load(docID)
		if err != nil || doc == nil {
			return nil
		}
		// A trashed document reads as absent to everyone, admins included, so
		// its PDF, thumbnail and metadata all stop being served the moment it
		// is deleted — even though the blob is still there for a restore.
		if doc.DeletedAt != nil {
			return nil
		}
		// The uploader reads their own paper whatever its collections say
		// (authz.DocumentAccess checks the owner first), so skip the
		// collection and membership lookups for the common case.
		if doc.UserID == u.Email {
			return doc
		}
		// Everyone else goes through the lookup every document route shares:
		// a share on any collection the paper is filed in, or on one above
		// it, lets them read it.
		subject := authz.Subject{UserID: u.Email, IsAdmin: u.Role == "admin"}
		if !db.DocumentAccess(subject, docID).CanRead() {
			return nil
		}
		return doc
	}
	readableDocument := func(c *gin.Context, docID string) *db.Document {
		return readableDocumentWith(c, docID, db.GetDocument)
	}
	readablePDF := func(c *gin.Context, docID string) *db.Document {
		return readableDocumentWith(c, docID, db.GetDocumentHeader)
	}

	// The PDF itself. Streamed from storage as it arrives rather than read
	// whole into memory first, with Range and conditional requests answered by
	// http.ServeContent. no-cache plus the blob's ETag lets the browser keep
	// the file and revalidate it on each open: an unchanged PDF costs an empty
	// 304 instead of a re-download, and access is still checked every time.
	docGroup.GET("/:id/download", func(c *gin.Context) {
		doc := readablePDF(c, c.Param("id"))
		if doc == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
			return
		}
		serveDocumentPDF(c, doc, "attachment", "private, no-cache")
	})

	docGroup.GET("/:id/view", func(c *gin.Context) {
		doc := readablePDF(c, c.Param("id"))
		if doc == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
			return
		}
		serveDocumentPDF(c, doc, "inline", "private, no-cache")
	})

	// A figure or table of the paper as an image, for the answers that show
	// it. Read access is the PDF's, checked on every request.
	docGroup.GET("/:id/figures/:key", func(c *gin.Context) {
		doc := readablePDF(c, c.Param("id"))
		if doc == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
			return
		}
		serveDocumentFigure(c, doc.ID, c.Param("key"), "private, no-cache")
	})

	// Return lightweight metadata for a single document (no PDF binary).
	docGroup.GET("/:id/metadata", func(c *gin.Context) {
		id := c.Param("id")
		doc := readableDocument(c, id)
		if doc == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
			return
		}
		artifacts, artifactErr := db.ListDocumentArtifacts(id)
		if artifactErr != nil {
			logging.Ctx(c.Request.Context()).Errorf("document metadata: list artifacts for %s: %v", id, artifactErr)
			artifacts = nil
		}
		artifactsPending, pendingErr := db.HasPendingDocumentArtifacts(id)
		if pendingErr != nil {
			logging.Ctx(c.Request.Context()).Errorf("document metadata: pending artifacts for %s: %v", id, pendingErr)
			artifactsPending = false
		}

		// Extract bibtex key from raw_bibtex ("@type{key," → "key"). Anything
		// that does not open an entry (e.g. an HTML error page cached by an
		// older version) has no key to give.
		bibtexKey := ""
		if raw := strings.TrimSpace(doc.RawBibtex); strings.HasPrefix(raw, "@") {
			if i := strings.Index(raw, "{"); i >= 0 {
				rest := raw[i+1:]
				if j := strings.IndexAny(rest, ",\n"); j >= 0 {
					bibtexKey = strings.TrimSpace(rest[:j])
				}
			}
		}

		c.JSON(http.StatusOK, gin.H{
			"id":          doc.ID,
			"description": doc.Description,
			"authors":     doc.Authors,
			// A paper discovered from this reader belongs beside the paper
			// that cited it. The PDF reader uses this to file one-click
			// imports without making the reader choose a shelf again.
			"collection": doc.Collection,
			"venue":      doc.Venue,
			"pub_year":   doc.PubYear,
			"bibtex_key": bibtexKey,
			"page_count": doc.PageCount,
			// The structured creator list, when the document has one. The
			// detail pane edits these rows; "authors" above stays as the
			// derived display string every other view reads.
			"creators": doc.Creators,
			// Served here rather than on the library list: it is the largest
			// column on the row and only ever shown one document at a time.
			"abstract":          doc.Abstract,
			"artifacts":         artifacts,
			"artifacts_pending": artifactsPending,
			// The licence of the paper's open-access copy, when one is known.
			// "license_permissive" is whether it may appear on a public link.
			"license":            doc.License,
			"license_label":      oafetch.LicenseLabel(doc.License),
			"license_url":        doc.LicenseURL,
			"license_permissive": oafetch.Permissive(doc.License),
		})
	})

	adminGroup := api.Group("/admin")
	adminGroup.Use(middleware.AdminRequired())
	admin.RegisterRoutes(adminGroup)
	admin.RegisterTaxonomyRoutes(adminGroup)

	userGroup := api.Group("/user")
	userGroup.Use(middleware.AuthRequired())
	userGroup.Use(middleware.ApprovedRequired())
	user.RegisterRoutes(userGroup)
	// Organizing invokes the LLM, so it gets the same conservative
	// per-user budget as a research conversation. Applying an already reviewed
	// plan is a regular authenticated write.
	libraryassistant.RegisterRoutes(userGroup, middleware.RateLimiter(middleware.LibraryAssistantLimit()))

	taxonomyGroup := api.Group("/taxonomy")
	taxonomyGroup.Use(middleware.AuthRequired())
	taxonomyGroup.Use(middleware.ApprovedRequired())
	user.RegisterTaxonomyRoutes(taxonomyGroup)

	notesHub := notes.NewHub()
	notes.RegisterRoutes(userGroup, notesHub)

	// Time out jobs whose worker never picked them up or died mid-run. This
	// lives in the API rather than the worker so it still runs when no worker
	// is up, which is the case it exists to report.
	stallAfter := 20 * time.Minute
	if v := os.Getenv("JOB_STALL_TIMEOUT_MINUTES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			stallAfter = time.Duration(n) * time.Minute
		}
	}
	stopSweeper := make(chan struct{})

	// Discovery ranking is scheduled rather than paid for by whoever opens the
	// discovery page. The sweep that decides what is due lives here for the
	// same reason the stalled-job sweep does: the worker may be stopped while
	// its queue is empty, so a sweeper that only ran when there was already
	// work would never fill it. The passes themselves run in the worker.
	user.StartDiscoveryRankingScheduler(stopSweeper)
	// Documents stored without embedding while their owner's AI credits
	// could not cover it are indexed once they can; the sweep lives here for
	// the same reason.
	rag.StartCreditsReindexScheduler(stopSweeper)
	// Old conversations of the accounts that turned auto-delete on.
	user.StartConversationRetention(stopSweeper)

	// Admin console: overdue-signup alerts, the daily size snapshot and the
	// scheduled metadata jobs.
	admin.StartBackground(stopSweeper)
	// Notification emails (account approved, signup waiting, the weekly
	// digest) queued by db.NotifyUser, sent over SMTP or logged.
	email.Start(stopSweeper)
	reqstats.Start(stopSweeper)
	// Prices AI usage rows recorded before their model had rates.
	aiusage.StartCostBackfill(stopSweeper)

	// Deployment-specific routes and background work (see package ext).
	ext.RunAPI(ext.API{Group: api, Stop: stopSweeper})

	logging.GoForever("main.stalledJobSweep", func() {
		ticker := time.NewTicker(2 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				stalled, err := db.FailStalledJobs(stallAfter)
				if err != nil {
					logging.Errorf("stalled-job sweep: %v", err)
				}
				// One record per job, carrying job_id/job_type/user_ref and
				// the stage it stopped in, so a timed-out import can be
				// traced back through its own log lines.
				for _, j := range stalled {
					// The UPDATE emits no job event and open streams do not
					// poll: without this the card stays "queued".
					jobevents.Publish(jobevents.Event{UserID: j.UserID, JobID: j.ID, Type: j.Type, Status: "failed"})
					ctx := logging.WithUser(logging.WithJob(context.Background(), j.ID, j.Type), j.UserID)
					logging.Ctx(ctx).Errorf("stalled-job sweep: timed out job %s (type=%s, stage=%q, last message=%q, running for %s) after no progress for %s",
						j.ID, j.Type, j.Stage, j.LastMessage, time.Since(j.StartedAt).Round(time.Second), stallAfter)
				}
			case <-stopSweeper:
				return
			}
		}
	})

	// Public health check for liveness/readiness probes; no auth.
	r.GET("/healthz", func(c *gin.Context) {
		if err := db.DB.PingContext(c.Request.Context()); err != nil {
			// The driver's error names the database host and user: it goes
			// to the log (c.Error), not to whoever asked.
			_ = c.Error(err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unhealthy"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// Serve the frontend when its build is bundled into the image.
	if _, err := os.Stat("./static"); err == nil {
		r.Static("/assets", "./static/assets")
		r.StaticFile("/", "./static/index.html")
		r.NoRoute(func(c *gin.Context) {
			c.File("./static/index.html")
		})
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	srv := &http.Server{
		Addr:    ":" + port,
		Handler: r,
		// Bounds on how long a client may hold a connection without making
		// progress. No WriteTimeout: answers stream (chat, PDFs, exports)
		// and handlers bound their own work with contexts. ReadTimeout
		// covers the whole body, so it has to allow a large upload on a slow
		// line.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}

	// Start serving in a separate goroutine so we can handle shutdown signals.
	go func() {
		defer logging.Recover(context.Background(), "main.httpServer")
		logging.Infof("Server starting on :%s", port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logging.Fatalf("server error: %v", err)
		}
	}()

	// Wait for SIGINT or SIGTERM, then drain in-flight requests gracefully.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	logging.Infof("Shutdown signal received — draining in-flight requests (30s)…")
	close(stopSweeper)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logging.Ctx(shutdownCtx).Errorf("Server shutdown error: %v", err)
	}
	logging.Ctx(shutdownCtx).Infof("Server stopped")
}

// hardenAgainstParsers reports where this process's PDFs are parsed. This
// tier is internet-facing and holds every secret, so it does not run poppler
// or qpdf itself: pdfinspect sends each PDF to the ingestion worker. A
// deployment without the worker URL cannot inspect uploads at all, which is
// worth a loud line rather than a silent failure on the first upload.
//
// The process is still marked non-dumpable and the sandbox status is still
// logged, because a development API may parse in-process (PDF_INSPECT_LOCAL).
func hardenAgainstParsers() {
	if err := parserexec.HardenProcess(); err != nil {
		logging.Errorf("could not mark the process non-dumpable: %v", err)
	}
	mode := pdfinspect.Mode()
	switch mode {
	case "unavailable":
		logging.Errorf("PDF inspection unavailable: INGESTION_WORKER_URL is not set, so uploads, imports and paper chat will fail (set PDF_INSPECT_LOCAL=1 to parse in-process during development)")
	default:
		logging.Infof("PDF parsing: %s", mode)
	}
	if strings.HasPrefix(mode, "remote") {
		workerauth.WarnIfUnset("api")
	}
	if strings.HasPrefix(mode, "in-process") {
		if status := parserexec.SandboxStatus(); status != "seccomp+landlock" {
			logging.Warnf("PDF parser sandbox is degraded: %s", status)
		}
	}
}

// publicName is name as a public page may show it: never an email address,
// which is what an account without a display name falls back to.
func publicName(name, fallback string) string {
	if name == "" || strings.Contains(name, "@") {
		return fallback
	}
	return name
}

// sharePreviewDocuments resolves the documents shown as preview thumbnails on a
// share link's landing page: the owner's curated selection when one exists,
// otherwise the collection's most recent documents. The preview and thumbnail
// endpoints both call this so their indexing stays in lock-step.
func sharePreviewDocuments(sl *db.ShareLink) []db.DocumentPreview {
	var docs []db.DocumentPreview
	if len(sl.PreviewDocIDs) > 0 {
		docs, _ = db.PreviewDocumentsByIDs(sl.CollectionID, sl.PreviewDocIDs)
	} else {
		docs, _ = db.PreviewDocumentsByCollectionID(sl.CollectionID, 6)
	}
	if docs == nil {
		docs = []db.DocumentPreview{}
	}
	return docs
}

// shareViewerHeader marks a request from the public share page's PDF viewer.
const shareViewerHeader = "X-Share-Viewer"

// liveConversationShare resolves and validates a public conversation token.
// Errors intentionally collapse to the same not-found response so a revoked
// or expired token cannot be used to probe conversation existence.
// ownerSharing answers 410, as for a revoked link, and reports false when the
// collection owner's share links are switched off (db.SharesSwitchedOff).
func ownerSharing(c *gin.Context, ownerID string) bool {
	off, err := db.SharesSwitchedOff(ownerID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "share link unavailable"})
		return false
	}
	if off {
		c.JSON(http.StatusGone, gin.H{"error": "this share link is no longer available"})
		return false
	}
	return true
}

func liveConversationShare(c *gin.Context) (*db.ConversationShareLink, *db.Conversation, bool) {
	link, err := db.GetConversationShareLinkByToken(c.Param("token"))
	if err != nil || link == nil || !link.IsLive() {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation share not found"})
		return nil, nil, false
	}
	conv, err := db.GetConversation(link.ConversationID)
	if err != nil || conv == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation share not found"})
		return nil, nil, false
	}
	if off, err := db.SharesSwitchedOff(link.CreatedBy); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "conversation share unavailable"})
		return nil, nil, false
	} else if off {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation share not found"})
		return nil, nil, false
	}
	// Checked on every request, not only when the link was made: a link stops
	// serving once a cited paper's licence is (or has since been found to be)
	// restrictive, or once its creator can no longer read a cited paper
	// (trashed, deleted, or in a collection they have left). Which papers is
	// not said: this response goes to anyone holding the link.
	restricted, err := user.ConversationRestrictedSources(conv, link.CreatedBy)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "conversation share unavailable"})
		return nil, nil, false
	}
	if len(restricted) > 0 {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusForbidden, gin.H{
			"error": "This conversation is no longer shared publicly: it draws on papers that are no longer available or whose license doesn't allow them to be republished.",
			"code":  "license_restricted",
		})
		return nil, nil, false
	}
	return link, conv, true
}

// sharedDocument returns the document docID when a public link to conv may
// serve it: one of the papers the shared answer shows, whose licences the
// link was checked against (user.ConversationRestrictedSources), and not in
// the trash. It returns nil otherwise.
func sharedDocument(conv *db.Conversation, docID string) *db.Document {
	for _, id := range user.PublicConversationDocIDs(conv) {
		if id != docID {
			continue
		}
		doc, err := db.GetDocument(docID)
		if err != nil || doc == nil || doc.DeletedAt != nil {
			return nil
		}
		return doc
	}
	return nil
}

// serveDocumentFigure streams the image of one of a document's figures or
// tables. The caller has checked that the document may be read. Responds 404
// when the document has no such figure.
func serveDocumentFigure(c *gin.Context, docID, key, cacheControl string) {
	fig, err := db.GetDocumentFigure(docID, key)
	if err != nil || fig == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "figure not found"})
		return
	}
	obj, err := blob.Open(c.Request.Context(), blob.FigureBlobName(docID, fig.Key))
	if err != nil || obj.Size() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "figure not found"})
		return
	}
	defer obj.Close()
	c.Header("Content-Type", fig.ContentType)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", cacheControl)
	if etag := obj.ETag(); etag != "" {
		c.Header("ETag", etag)
	}
	http.ServeContent(c.Writer, c.Request, "", obj.ModTime(), obj)
}

// serveDocumentPDF streams a document's PDF from blob storage. disposition is
// "inline" or "attachment"; cacheControl is sent as-is. Responds 404 when the
// document has no stored PDF.
func serveDocumentPDF(c *gin.Context, doc *db.Document, disposition, cacheControl string) {
	blobName, err := db.GetDocumentBlobName(doc.ID)
	if err != nil || blobName == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "PDF not available"})
		return
	}
	obj, err := blob.Open(c.Request.Context(), blobName)
	if err != nil || obj.Size() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "PDF not available"})
		return
	}
	defer obj.Close()
	// Set before ServeContent so it neither sniffs the type (a read and a
	// second download) nor omits the validators it compares against.
	c.Header("Content-Type", "application/pdf")
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": doc.FileName}))
	c.Header("Cache-Control", cacheControl)
	if etag := obj.ETag(); etag != "" {
		c.Header("ETag", etag)
	}
	http.ServeContent(c.Writer, c.Request, "", obj.ModTime(), obj)
}
