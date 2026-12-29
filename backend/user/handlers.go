package user

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/secevent"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/authz"
	"github.com/Jumpst3r/amberglow/backend/autofile"
	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/crossref"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobevents"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/library"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
	"github.com/Jumpst3r/amberglow/backend/openalex"
	"github.com/Jumpst3r/amberglow/backend/opencitations"
	"github.com/Jumpst3r/amberglow/backend/pdfinspect"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/reqlog"
	"github.com/Jumpst3r/amberglow/backend/tracing"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

const maxUploadBytes = 200 << 20 // 200 MB

// RegisterRoutes adds user-facing upload endpoints to the given router group.
// The group must already have AuthRequired middleware applied.
func RegisterRoutes(r *gin.RouterGroup) {
	// Every route below that spawns a parser, reaches a model, or fans out
	// into upstream fetches spends from a named cost-weighted budget; the
	// budgets themselves are collected in middleware/budgets.go. The
	// concurrency caps sit alongside them because a rate limit bounds how
	// often work starts, not how much of it is running at once.
	r.POST("/extract-metadata",
		middleware.MaxBody(maxUploadBytes+middleware.MultipartOverhead),
		middleware.RateLimiter(middleware.ParseLimit()),
		middleware.ConcurrencyLimiter("ingest.parse", 2),
		extractMetadataHandler)
	r.POST("/confirm-upload",
		middleware.RateLimiter(middleware.IngestLimit()),
		confirmUploadHandler)
	r.GET("/jobs", jobsHandler)
	r.GET("/events", eventsStreamHandler)
	r.GET("/jobs/stream", legacyJobsStreamHandler)
	r.POST("/warm-search", warmSearchHandler)
	r.DELETE("/jobs/:jobId", cancelJobHandler)
	r.POST("/jobs/:jobId/retry", middleware.RateLimiter(middleware.JobRetryLimit()), retryJobHandler)
	r.GET("/documents", documentsHandler)
	r.GET("/documents/by-source-url", documentBySourceURLHandler)
	r.GET("/documents/version", documentsVersionHandler)
	// A stored summary is served whatever the reader's AI credits; one that
	// has to be written says so when they cannot cover it.
	r.GET("/documents/:id/summary", middleware.RateLimiter(middleware.AIAuxLimit().WithoutCreditsGate()), documentSummaryHandler)
	// Chat with one paper from the reader: the whole paper goes to the heavy
	// model each turn, so it spends from the same budget as a conversation.
	r.POST("/documents/:id/chat", middleware.RateLimiter(middleware.AskLimit()), paperChatHandler)
	r.GET("/documents/questions", sampleQuestionsHandler)
	r.GET("/documents/:id/citations", documentCitationsHandler)
	// Raw bibliography links are resolved only when the reader opens one. The
	// tight limit protects the light-model extraction fallback from repeated
	// clicks while the frontend's session cache handles ordinary reopens.
	r.POST("/documents/:id/resolve-reference",
		middleware.RateLimiter(middleware.AIAuxLimit()),
		resolveReferencePreviewHandler)
	r.DELETE("/documents/:id", deleteDocumentHandler)
	r.PATCH("/documents/:id/collection", updateDocumentCollectionHandler)
	r.PATCH("/documents/:id/collections", updateDocumentCollectionsHandler)
	r.PATCH("/documents/collection", batchUpdateCollectionHandler)
	r.PATCH("/documents/collections", batchUpdateCollectionsHandler)
	r.GET("/collections", collectionsHandler)
	r.POST("/collections/suggest", middleware.RateLimiter(middleware.AIAuxLimit()), suggestCollectionHandler)
	r.GET("/documents/:id/autofile", getDocumentAutofileHandler)
	r.POST("/documents/:id/autofile/accept", acceptDocumentAutofileHandler)
	r.POST("/documents/:id/autofile/undo", undoDocumentAutofileHandler)
	r.POST("/documents/:id/autofile/dismiss", dismissDocumentAutofileHandler)
	r.GET("/preferences/auto-file", getAutoFileModeHandler)
	r.PUT("/preferences/auto-file", putAutoFileModeHandler)
	r.POST("/collections", createCollectionHandler)
	r.GET("/collection-folders", collectionFoldersHandler)
	r.POST("/collection-folders", createCollectionFolderHandler)
	r.PATCH("/collection-folders/:id", renameCollectionFolderHandler)
	r.DELETE("/collection-folders/:id", deleteCollectionFolderHandler)
	r.PATCH("/collections/:name/folder", setCollectionFolderHandler)
	r.PATCH("/collections/order", reorderCollectionsHandler)
	r.PATCH("/collections/:name/archive", archiveCollectionHandler)
	r.PATCH("/collections/:name", renameCollectionHandler)
	r.DELETE("/collections/:name", deleteCollectionHandler)
	// Collections nest, and a name is only unique among its siblings, so a
	// move is addressed by id. The path segment is still called :name because
	// gin needs one name per position and the sharing routes below already
	// pass an id through it.
	r.PATCH("/collections/:name/parent", moveCollectionHandler)
	r.GET("/citation-graph", citationGraphHandler)
	r.GET("/documents/:id/bib", documentBibHandler)
	r.GET("/collections/:name/bib", collectionBibHandler)
	r.POST("/citations/csl", citationsCSLHandler)
	r.GET("/citations/recent", recentCitableHandler)
	r.GET("/citations/index", citableIndexHandler)
	r.DELETE("/addin-key", revokeOwnAddinKeyHandler)
	r.GET("/library-filters", libraryFiltersHandler)
	r.GET("/search", searchLibraryHandler)
	// Who the authors in a library search are (see author_identities.go).
	r.POST("/author-identities", middleware.RateLimiter(middleware.LookupLimit()), authorIdentitiesHandler)
	r.POST("/citation-count-refresh", middleware.RateLimiter(middleware.BackfillLimit()), citationCountRefreshHandler)
	r.GET("/citation-count-job", citationCountJobStatusHandler)
	r.GET("/documents/:id/cited-by", middleware.RateLimiter(middleware.LookupLimit()), documentCitedByHandler)
	r.POST("/documents/:id/refetch-metadata", middleware.RateLimiter(middleware.LookupLimit()), refetchMetadataHandler)
	r.GET("/documents/:id/citation-trends", documentCitationTrendsHandler)
	r.GET("/citation-trends-bulk", citationTrendsBulkHandler)
	// Paper discovery, scoped to one collection at a time. The first route
	// lists the collections worth opening; the second is the fast
	// deterministic feed for one of them; the insight routes layer the LLM
	// ranking on top of it (see discovery.go).
	r.GET("/discovery-collections", discoveryCollectionsHandler)
	// The phone's Discover front page: each collection's top papers (see discovery_overview.go).
	r.GET("/discovery-overview", discoveryOverviewHandler)
	// The citation map behind the collection picker. Library-wide on purpose:
	// see paper_graph.go.
	r.GET("/paper-graph", paperGraphHandler)
	r.GET("/paper-graph/citers", paperGraphCitersHandler)
	r.GET("/paper-graph/common", paperGraphCommonHandler)
	r.GET("/discovered-papers", discoveredPapersHandler)
	// Without AI credits the feed is still served, in its citation order,
	// with the model's ranking paused (see serveInsights).
	r.GET("/discovery-insights", middleware.RateLimiter(middleware.AIAuxLimit().WithoutCreditsGate()), discoveryInsightsHandler)
	r.POST("/discovery-insights/refresh", middleware.RateLimiter(middleware.DiscoveryInsightsLimit().WithoutCreditsGate()), discoveryInsightsRefreshHandler)
	r.GET("/discovery-feedback", discoveryFeedbackListHandler)
	r.POST("/discovery-feedback", discoveryFeedbackHandler)
	r.DELETE("/discovery-feedback", discoveryFeedbackDeleteHandler)
	// Followed authors and their recent works (see discovery_authors.go).
	r.GET("/discovery-authors", followedAuthorsHandler)
	r.POST("/discovery-authors", middleware.RateLimiter(middleware.LookupLimit()), followAuthorHandler)
	r.DELETE("/discovery-authors/:id", unfollowAuthorHandler)
	// Saved topic watches and their suggested queries (see discovery_watches.go).
	r.GET("/discovery-watches", listWatchesHandler)
	r.POST("/discovery-watches", middleware.RateLimiter(middleware.LookupLimit()), createWatchHandler)
	r.PATCH("/discovery-watches/:id", middleware.RateLimiter(middleware.LookupLimit()), updateWatchHandler)
	r.DELETE("/discovery-watches/:id", deleteWatchHandler)
	// The watching page: both of the above as one list (see watchlist.go).
	r.GET("/watchlist", watchlistHandler)
	r.GET("/watchlist/unseen", watchlistUnseenHandler)
	r.POST("/watchlist/visit", watchlistVisitHandler)
	// Suggestions are a convenience: without AI credits the list is empty
	// and the reader types a topic, so no refusal at the door.
	r.GET("/discovery-watch-suggestions", middleware.RateLimiter(middleware.AIAuxLimit().WithoutCreditsGate()), watchSuggestionsHandler)
	// The weekly discovery digest's settings and a preview (see discovery_digest.go).
	r.GET("/discovery-digest", digestSettingsHandler)
	r.PUT("/discovery-digest", setDigestSettingsHandler)
	r.GET("/discovery-digest/preview", middleware.RateLimiter(middleware.LookupLimit()), digestPreviewHandler)
	// Discovery's top picks as rows in the library (see library_picks.go).
	r.GET("/library-picks", libraryPicksHandler)
	r.POST("/library-picks/impressions", libraryPickImpressionsHandler)
	// Collections kept out of discovery (see discovery_excluded.go).
	r.GET("/discovery-exclusions", discoveryExclusionsHandler)
	r.PUT("/discovery-exclusions", putDiscoveryExclusionHandler)
	r.GET("/preferences/library-picks", getLibraryPicksPrefHandler)
	r.PUT("/preferences/library-picks", putLibraryPicksPrefHandler)
	r.POST("/citing-papers-backfill", middleware.RateLimiter(middleware.BackfillLimit()), citingPapersBackfillHandler)
	r.GET("/citing-papers-backfill-job", citingPapersBackfillJobStatusHandler)
	// Per-user rate limit (1 rps, burst 10) sits in front of the global
	// Crossref limiter so a single account cannot starve the polite-pool budget.
	r.GET("/papers-by-author", middleware.RateLimiter(middleware.LookupLimit()), papersByAuthorHandler)
	// Lazy per-paper OpenAlex enrichment, fetched when a discovery result is opened.
	r.GET("/paper-enrichment", middleware.RateLimiter(middleware.LookupLimit()), paperEnrichmentHandler)
	r.GET("/resolve-unpaywall", middleware.RateLimiter(middleware.LookupLimit()), resolveUnpaywallHandler)
	r.POST("/import-from-url",
		middleware.RateLimiter(middleware.URLImportLimit()),
		// A fetch streams to disk and holds no parser or model, so four at
		// once is cheap; it is what lets a shelf of papers arrive together.
		middleware.ConcurrencyLimiter("ingest.url-import", 4),
		importFromURLHandler)
	r.POST("/import-zotero",
		middleware.MaxBody(maxZoteroImportBytes+middleware.MultipartOverhead),
		middleware.RateLimiter(middleware.BulkImportLimit()),
		middleware.ConcurrencyLimiter("ingest.bulk-import", 1),
		importZoteroHandler)
	// The same import, with the export sent in pieces (zotero_upload.go):
	// what the web app uses, since one request cannot carry a large export
	// through the edge proxy.
	r.POST("/import-zotero/uploads",
		middleware.RateLimiter(middleware.BulkImportLimit()),
		zoteroUploadStartHandler)
	r.PUT("/import-zotero/uploads/:uploadId/chunks/:index",
		middleware.MaxBody(zoteroChunkBytes),
		middleware.RateLimiter(middleware.ZoteroChunkLimit()),
		middleware.ConcurrencyLimiter("ingest.zotero-chunk", 4),
		zoteroUploadChunkHandler)
	r.POST("/import-zotero/uploads/:uploadId/complete",
		middleware.RateLimiter(middleware.ZoteroCompleteLimit()),
		middleware.ConcurrencyLimiter("ingest.bulk-import", 1),
		zoteroUploadCompleteHandler)
	r.GET("/zotero-import/:jobId", zoteroImportStatusHandler)
	r.POST("/zotero-import/:jobId/confirm", zoteroImportConfirmHandler)
	r.GET("/zotero-imports", zoteroImportListHandler)
	r.POST("/import-refs",
		middleware.MaxBody(maxRefImportBytes+maxRefImportPDFsBytes+middleware.MultipartOverhead),
		middleware.RateLimiter(middleware.BulkImportLimit()),
		middleware.ConcurrencyLimiter("ingest.bulk-import", 1),
		importRefsHandler)
	r.GET("/refimport/:jobId", refImportStatusHandler)
	r.POST("/refimport/:jobId/resolve", middleware.RateLimiter(middleware.LookupLimit()), refImportResolveHandler)
	r.GET("/stats", userStatsHandler)
	// What the reader is storing, against the per-account limit. Read by the
	// sidebar meter on every route.
	r.GET("/storage", storageUsageHandler)
	// This month's AI credits against the account's allowance, in credits:
	// the settings page and the sidebar meter read it.
	r.GET("/ai-credits", aiCreditsHandler)
	r.PATCH("/documents/:id/metadata", updateDocumentMetadataHandler)
	r.PATCH("/documents/:id/reading-progress", updateReadingProgressHandler)
	r.POST("/documents/:id/opened", markDocumentOpenedHandler)
	// Index now a document stored without embedding for want of AI credits,
	// rather than wait for the sweep (rag.QueueCreditsReindex).
	r.POST("/documents/:id/reindex", middleware.RateLimiter(middleware.ReindexLimit()), reindexDocumentHandler)
	r.PUT("/documents/:id/read-later", setReadLaterHandler)
	r.DELETE("/documents/:id/duplicate-flag", dismissDuplicateFlagHandler)
	r.GET("/tags", listTagsHandler)
	r.POST("/tags", middleware.RateLimiter(middleware.WriteLimit()), createTagHandler)
	r.DELETE("/tags/:tagId", deleteTagHandler)
	r.PUT("/documents/:id/tags", setDocumentTagsHandler)
	r.GET("/documents/:id/tags", getDocumentTagsHandler)

	// Trash: the shelf a deleted paper sits on until the reaper takes it.
	registerTrashRoutes(r)

	// Highlight routes.
	r.GET("/highlights", listHighlightsHandler)
	r.POST("/highlights", middleware.RateLimiter(middleware.WriteLimit()), createHighlightHandler)
	r.PATCH("/highlights/:id", updateHighlightHandler)
	r.DELETE("/highlights/:id", deleteHighlightHandler)

	// User preference routes.
	r.GET("/preferences/tour-dismissed", getTourDismissedHandler)
	r.POST("/preferences/tour-dismissed", setTourDismissedHandler)
	// Settings can put the tour back.
	r.DELETE("/preferences/tour-dismissed", clearTourDismissedHandler)
	r.GET("/preferences/achievements", getAchievementsHandler)
	r.PUT("/preferences/achievements", putAchievementsHandler)
	// Appearance and reading preferences, so theme, typography, highlight
	// defaults and library density follow the reader to a second machine
	// instead of living only in one browser's localStorage.
	r.GET("/preferences/ui", getUIPrefsHandler)
	r.PUT("/preferences/ui", putUIPrefsHandler)
	// Which collections are folded up in the library's tree. Stored per user,
	// not per browser: a library has one shape wherever it is opened.
	r.GET("/preferences/collapsed-collections", getCollapsedCollectionsHandler)
	r.PUT("/preferences/collapsed-collections", putCollapsedCollectionsHandler)
	// Whether this account's questions, generated answers and document text
	// may be exported to the external tracing service. Off until asked for.
	r.GET("/preferences/trace-content", getTraceContentConsentHandler)
	r.PUT("/preferences/trace-content", putTraceContentConsentHandler)
	// Whether conversations left alone for three months are deleted. Off until
	// asked for (see conversation_retention.go).
	r.GET("/preferences/auto-delete-conversations", getAutoDeleteConversationsHandler)
	r.PUT("/preferences/auto-delete-conversations", putAutoDeleteConversationsHandler)

	// User profile routes.
	r.GET("/profile", getUserProfileHandler)
	r.PUT("/profile", putUserProfileHandler)

	// Third-party opt-outs. Their own endpoint rather than four fields of the
	// profile: PUT /profile completes onboarding as a side effect, and flipping
	// a privacy switch is not a statement about your academic field.
	r.GET("/integrations", getIntegrationsHandler)
	r.PATCH("/integrations", patchIntegrationsHandler)

	// Everything the account holds, in one file. The counterpart to
	// DELETE /account: nobody should have to choose between keeping their
	// library and closing their account.
	r.GET("/export",
		middleware.RateLimiter(middleware.BackfillLimit()),
		middleware.ConcurrencyLimiter("account.export", 1),
		exportAccountHandler)

	// Collection sharing routes.
	RegisterShareRoutes(r)
	RegisterReferenceRoutes(r)
	RegisterBulkRoutes(r)

	// Notification inbox.
	RegisterNotificationRoutes(r)

	// Account management.
	r.DELETE("/account", deleteAccountHandler)

	// Browser extension.
	r.GET("/extension-tokens", listExtensionTokensHandler)
	r.POST("/extension-tokens", createExtensionTokenHandler)
	r.DELETE("/extension-tokens/:id", deleteExtensionTokenHandler)

	// Secret bibliography links for Overleaf and other fetch-by-URL tools.
	RegisterBibFeedRoutes(r)
	// Per-user rate limit (1/minute steady-state, burst 30) protects against
	// accidental bulk-import storms that could look like scraping to publishers.
	r.POST("/extension-import",
		middleware.MaxBody(maxUploadBytes+middleware.MultipartOverhead),
		middleware.RateLimiter(middleware.ExtensionImportLimit()),
		middleware.ConcurrencyLimiter("ingest.extension-import", 3),
		extensionImportHandler)
	r.GET("/extension.zip", extensionDownloadHandler)
}

// discardStagedUpload removes a PDF staged for a pending upload whose row was
// never written: from blob storage or the local upload directory, whichever
// holds it. Best effort; a failure is only logged.
func discardStagedUpload(ctx context.Context, blobName, filePath string) {
	if blobName != "" {
		if err := blob.DeletePDF(blobName); err != nil {
			logging.Ctx(ctx).Warnf("user extractMetadata: removing staged blob %s: %v", blobName, err)
		}
	}
	if filePath != "" {
		if err := os.Remove(filePath); err != nil && !os.IsNotExist(err) {
			logging.Ctx(ctx).Warnf("user extractMetadata: removing staged file %s: %v", filePath, err)
		}
	}
}

func extractMetadataHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	file, err := c.FormFile("file")
	if err != nil {
		if middleware.BodyTooLarge(err) {
			middleware.RespondBodyTooLarge(c)
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": msgNoFile})
		return
	}
	if !strings.EqualFold(filepath.Ext(file.Filename), ".pdf") {
		c.JSON(http.StatusBadRequest, gin.H{"error": msgNotPDF})
		return
	}
	if file.Size > maxUploadBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": msgPDFTooLarge})
		return
	}
	// Checked before a byte is staged: the alternative is uploading 180 MB to
	// blob storage and then telling the reader it did not fit. Reserved, not
	// only checked, until the pending upload is recorded (it counts from
	// then on), so parallel uploads cannot all fit into the same room.
	_, releaseReservation, ok := reserveIngest(c, user.Email, file.Size, 1)
	if !ok {
		return
	}
	defer releaseReservation()

	src, err := file.Open()
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgUploadFailed})
		return
	}
	defer src.Close()

	// Stream the upload through a hasher into a temp file so we never hold
	// the full 200 MB in memory. The temp file is the canonical local copy
	// for everything that follows: the worker's inspection (page count and
	// first-page text) and the blob upload (when enabled).
	tmp, err := staging.CreateTemp("techno-rag-extract-*.pdf")
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgUploadFailed})
		return
	}
	tmpPath := tmp.Name()
	cleanupTmp := func() { os.Remove(tmpPath) }
	hasher := sha256.New()
	// The staged size comes from the bytes actually written, not from the
	// multipart header: that is what counts against the storage quota.
	stagedBytes, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(src, maxUploadBytes))
	if err != nil {
		tmp.Close()
		cleanupTmp()
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgUploadFailed})
		return
	}
	if err := tmp.Close(); err != nil {
		cleanupTmp()
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgUploadFailed})
		return
	}
	contentHash := hex.EncodeToString(hasher.Sum(nil))

	// One inspection answers everything this handler needs from the PDF:
	// whether it has text, its page count and page 1. The ingestion worker
	// runs the parsers; this internet-facing process never does.
	// Its text covers the pages the metadata extractor reads: the number,
	// issuer and date of a report are often on the page after its cover.
	inspected, err := pdfinspect.Inspect(c.Request.Context(), tmpPath, max(2, rag.InferencePages), pdfinspect.WithLastPage(), pdfinspect.ForAccount(user.Email))
	if err != nil {
		cleanupTmp()
		logging.Ctx(c.Request.Context()).Errorf("user extractMetadata: inspect %q: %v", file.Filename, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": msgPDFNotChecked})
		return
	}

	// Reject scanned / image-only PDFs up-front so we don't stage a doc
	// that the worker will only fail on. OCR is explicitly unsupported.
	if inspected.TextErr() != nil || !rag.TextIsExtractable(firstPagesOf(inspected.Text, 2)) {
		cleanupTmp()
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": msgPDFScanned})
		return
	}

	// Check for duplicate scoped to this user.
	isDuplicate := false
	duplicateOf := ""
	if existing, err := db.FindDocumentByHashAndUser(contentHash, user.Email); err == nil && existing != nil {
		isDuplicate = true
		duplicateOf = existing.FileName
	}

	token := uuid.New().String()

	// Stage the PDF: prefer blob (stream from temp file); otherwise leave it
	// at a stable local path so the worker can read it later.
	pendingBlobName := ""
	pendingFilePath := ""
	if blob.Enabled() {
		pendingBlobName = blob.BlobName("pending-" + token)
		f, openErr := os.Open(tmpPath)
		if openErr != nil {
			cleanupTmp()
			_ = c.Error(openErr)
			c.JSON(http.StatusInternalServerError, gin.H{"error": msgUploadFailed})
			return
		}
		uploadErr := blob.UploadStream(pendingBlobName, f)
		f.Close()
		if uploadErr != nil {
			logging.Ctx(c.Request.Context()).Warnf("user extractMetadata: blob upload error for %q: %v; falling back to local file", file.Filename, uploadErr)
			pendingBlobName = ""
		}
	}
	if pendingBlobName == "" {
		uploadDir := filepath.Join(os.TempDir(), "techno-rag-uploads")
		if mkErr := staging.EnsureDir(uploadDir); mkErr != nil {
			logging.Ctx(c.Request.Context()).Errorf("user extractMetadata: mkdir error: %v", mkErr)
			cleanupTmp()
			c.JSON(http.StatusInternalServerError, gin.H{"error": msgUploadFailed})
			return
		}
		pendingFilePath = filepath.Join(uploadDir, token+".pdf")
		if renameErr := os.Rename(tmpPath, pendingFilePath); renameErr != nil {
			logging.Ctx(c.Request.Context()).Errorf("user extractMetadata: rename error: %v", renameErr)
			cleanupTmp()
			c.JSON(http.StatusInternalServerError, gin.H{"error": msgUploadFailed})
			return
		}
		// The worker reads the file from pendingFilePath; nothing to clean up.
	} else {
		// Blob path: the blob is the staged copy now.
		defer cleanupTmp()
	}

	// confirmUpload reads the page count from the pending row instead of
	// reopening the PDF.
	pageCount := inspected.PageCount

	// Persist the pending record. Purge stale records (older than 30 min),
	// and the PDFs they staged, as a side effect.
	if stale, err := db.PurgeStalePendingUploads(30 * time.Minute); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user extractMetadata: purge stale uploads: %v", err)
	} else if len(stale) > 0 {
		go rag.RemoveStagedFiles("pending-uploads", stale)
	}
	if err := db.InsertPendingUpload(db.PendingUpload{
		Token:       token,
		UserID:      user.Email,
		FileName:    file.Filename,
		ContentHash: contentHash,
		BlobName:    pendingBlobName,
		FilePath:    pendingFilePath,
		PageCount:   pageCount,
		SizeBytes:   stagedBytes,
		CreatedAt:   time.Now(),
	}); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user extractMetadata: InsertPendingUpload error: %v", err)
		// Without its row nothing would ever confirm, purge or reap the
		// staged copy, so remove it here.
		discardStagedUpload(c.Request.Context(), pendingBlobName, pendingFilePath)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgUploadFailed})
		return
	}

	// The LLM timeout below covers only the inference call.
	pageText, err := rag.FirstPageTextFrom(inspected.Text)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user extractMetadata: first-page text for %q: %v", file.Filename, err)
		c.JSON(http.StatusOK, gin.H{
			"token":             token,
			"file_name":         file.Filename,
			"description":       "",
			"authors":           "",
			"version":           "",
			"is_research_paper": false,
			"work_inference":    db.WorkInferenceNoText,
			"is_duplicate":      isDuplicate,
			"duplicate_of":      duplicateOf,
		})
		return
	}

	usageCtx := aiusage.WithAttribution(c.Request.Context(), user.Email, "ingestion_metadata", token)
	// The page text belongs to the paper the reader is uploading, so their
	// own consent covers it.
	usageCtx = tracing.WithContentConsent(usageCtx, db.TraceContentConsent(user.Email), user.Email)
	ctx, cancel := context.WithTimeout(usageCtx, 120*time.Second)
	defer cancel()

	// With the dialog's destination set to Auto, the collection suggestion
	// runs alongside title inference on the same first-page text, so it adds
	// no wait of its own. It never decides anything here: the dialog shows it
	// and the reader confirms the upload with whatever destination they end
	// up with.
	var suggestion <-chan *autofileSuggestionJSON
	if c.PostForm("auto_collection") == "1" {
		// The first page carries the title and abstract; a file name like
		// "2004.12832v2.pdf" would only mislead.
		suggestion = suggestCollectionAsync(usageCtx, user.Email, autofile.PaperSignal{
			PageText: pageText,
			CacheKey: contentHash,
		})
	}

	in := rag.WorkInputFromInspection(inspected.Text, inspected.Info, inspected.LastPage, inspected.PageCount)
	meta, err := rag.InferWork(ctx, in)
	// Out of AI credits the dialog still opens, with the fields to fill in by
	// hand and a line saying why they are empty.
	noCredits := errors.Is(err, aiusage.ErrAICreditsExhausted)
	if err != nil && !noCredits {
		logging.Ctx(ctx).Errorf("user extractMetadata: metadata inference error for %q: %v", file.Filename, err)
	}
	if err != nil {
		meta = rag.InferredMetadata{}
	}

	resp := gin.H{
		"token":             token,
		"file_name":         file.Filename,
		"description":       meta.Description,
		"authors":           meta.Authors,
		"version":           meta.Version,
		"is_research_paper": meta.IsResearchPaper,
		"item_type":         meta.ItemType,
		"publisher":         meta.Publisher,
		"number":            meta.Number,
		"pub_date":          meta.Date,
		"genre":             meta.Genre,
		"isbn":              meta.ISBN,
		"extra":             meta.Extra,
		// Echoed back on confirm: a read that failed here is made again by
		// the worker instead of leaving the entry untyped.
		"work_inference": rag.WorkInferenceOutcome(meta, err, in.HasText()),
		"is_duplicate":   isDuplicate,
		"duplicate_of":   duplicateOf,
	}
	if noCredits {
		resp["ai_unavailable"] = middleware.AICreditsExhaustedCode
	}
	if suggestion != nil {
		if s := <-suggestion; s != nil {
			resp["auto_collection"] = s
		}
	}
	c.JSON(http.StatusOK, resp)
}

func confirmUploadHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	var body struct {
		Token           string `json:"token"             binding:"required"`
		Description     string `json:"description"`
		Authors         string `json:"authors"`
		Version         string `json:"version"`
		IsResearchPaper bool   `json:"is_research_paper"`
		Collection      string `json:"collection"`
		CollectionID    string `json:"collection_id"`
		// What the first page said about the kind of work, as the dialog
		// last had it: the reader may have changed the type.
		ItemType  string `json:"item_type"`
		Publisher string `json:"publisher"`
		Number    string `json:"number"`
		PubDate   string `json:"pub_date"`
		Genre     string `json:"genre"`
		ISBN      string `json:"isbn"`
		// The type's other facts the dialog was told (a chapter's book, a
		// talk's event, a book's place and edition).
		Extra map[string]string `json:"extra"`
		// What came of the dialog's read of the pages (db.WorkInferenceOK,
		// …): the worker reads them again unless it settled the type.
		WorkInference string `json:"work_inference"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusBadRequest, gin.H{"error": msgBadRequest})
		return
	}

	// If uploading to a shared collection (by ID), verify write access.
	// Checked before the pending upload is taken, so a refusal leaves it
	// staged for another try rather than orphaning its PDF.
	var resolvedCollectionID string
	if body.CollectionID != "" {
		ok, err := db.UserHasCollectionAccess(user.Email, body.CollectionID, "write")
		if err != nil || !ok {
			c.JSON(http.StatusForbidden, gin.H{"error": msgNoWriteAccess})
			return
		}
		col, err := db.GetCollectionByID(body.CollectionID)
		if err != nil || col == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": msgCollectionGone})
			return
		}
		resolvedCollectionID = col.ID
	}

	pending, err := db.GetAndDeletePendingUpload(body.Token, user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user confirmUpload: GetAndDeletePendingUpload: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgUploadFailed})
		return
	}
	if pending == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": msgUploadExpired})
		return
	}

	// The pending blob name (or local file path) is the canonical PDF for
	// this document — confirmUpload does NOT re-read or re-upload bytes.
	// page_count was captured once at extract-metadata time.
	newDocID := uuid.New().String()

	collectionName := body.Collection
	if resolvedCollectionID != "" {
		collectionName = ""
	}

	meta := rag.Metadata{
		DocID:           newDocID,
		FileName:        pending.FileName,
		Description:     body.Description,
		Authors:         body.Authors,
		Version:         body.Version,
		UserName:        user.Name,
		UserID:          user.Email,
		PageCount:       pending.PageCount,
		IsResearchPaper: body.IsResearchPaper,
		Collection:      collectionName,
		CollectionID:    resolvedCollectionID,
		ContentHash:     pending.ContentHash,
		BlobName:        pending.BlobName,
		// What the job's storage reservation holds while it runs: the
		// pending row that counted it is gone now.
		FileSizeBytes: pending.SizeBytes,
	}
	if t := strings.TrimSpace(body.ItemType); db.KnownItemType(t) && !db.IsWebItemType(t) {
		meta.ItemType = t
		meta.Publisher = clip(strings.TrimSpace(body.Publisher), 300)
		meta.Number = clip(strings.TrimSpace(body.Number), 100)
		meta.PubDate = strings.TrimSpace(body.PubDate)
		meta.Genre = clip(strings.TrimSpace(body.Genre), 100)
		meta.ISBN = clip(strings.TrimSpace(body.ISBN), 40)
		meta.WorkExtra = rag.CleanWorkExtra(t, body.Extra)
		// The type decides whether the indexes are asked about it.
		if db.IsPaperItemType(t) {
			meta.IsResearchPaper = true
		} else if t != "report" {
			meta.IsResearchPaper = false
		}
	}

	if db.ValidWorkInference(body.WorkInference) {
		meta.WorkInference = body.WorkInference
	}

	jobID, err := rag.SubmitJob(pending.FilePath, meta)
	if err != nil {
		_ = c.Error(err)
		// The pending row is gone and no job took the PDF: nothing else
		// would ever delete it.
		rag.RemoveStagedFiles("confirm-upload", []db.StagedFile{{BlobName: pending.BlobName, FilePath: pending.FilePath}})
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgUploadFailed})
		return
	}
	logging.Ctx(c.Request.Context()).Infof("user confirmUpload: enqueued job %s for %q (doc_id=%s, user=%s)", jobID, logsafe.Ref(pending.FileName), newDocID, logsafe.User(user.Email))

	c.JSON(http.StatusAccepted, gin.H{"job_id": jobID, "doc_id": newDocID})
}

func jobsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	jobs := rag.GetIngestJobsByUserID(user.Email)
	if jobs == nil {
		jobs = []rag.Job{}
	}
	c.JSON(http.StatusOK, jobs)
}

// eventsStreamHandler is the signed-in user's live event stream (SSE). A client
// that holds it open needs no polling timers for jobs, the citation-count job
// or the notification inbox.
//
//   - "snapshot" is sent on connect and whenever events may have been lost
//     (see jobevents.Subscription.Resync): the job list and citation-count
//     status, exactly as GET /jobs and GET /citation-count-job return them.
//   - "job" is sent per job transition or progress step. It keeps the old
//     pointer fields (job_id, type, status, stage) and adds the current state:
//     `job` for an ingest job (one entry of GET /jobs), `citation` for the
//     citation-count job.
//   - "notifications" says the inbox gained an entry.
//   - "library" says the user's own document list changed, and
//     "shared-library" (with collection_id) that a shared collection's did.
//     Both come from database triggers; clients re-read the list.
//   - "conversations" says an answer was saved to the conversation list.
//   - The snapshot's "topics" lists which of these this server sends.
//   - "ping" is a heartbeat every 25s. It is a named event rather than an SSE
//     comment so the client can see it and spot a silently dead connection.
//
// Served at /events and, for clients built before it, /jobs/stream: those
// only listen for "job" and read its pointer fields, which are unchanged.
func eventsStreamHandler(c *gin.Context) { serveUserEvents(c, false) }

// legacyJobsStreamHandler serves clients built before /events. They re-read
// GET /jobs on every "job" event, so throttled progress updates (about one a
// second per running job) are left out; transitions reach them as before.
func legacyJobsStreamHandler(c *gin.Context) { serveUserEvents(c, true) }

func serveUserEvents(c *gin.Context, legacy bool) {
	u := middleware.GetUser(c)

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "streaming not supported"})
		return
	}

	// Subscribe before reading the snapshot, so a change landing in between
	// arrives as an event rather than falling in the gap.
	sub, unsubscribe := jobevents.Subscribe(u.Email)
	defer unsubscribe()

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeaderNow()

	send := func(event string, v any) {
		payload, err := json.Marshal(v)
		if err != nil {
			return
		}
		fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, payload)
		flusher.Flush()
	}
	// A snapshot the client cannot trust is worse than none: it replaces the
	// client's job list wholesale and switches its polling off. So a failed
	// read ends the stream instead, and the client polls until it reconnects
	// and gets a real one.
	sendSnapshot := func(resync bool) bool {
		snap, err := userEventsSnapshot(u.Email)
		if err != nil {
			logging.Ctx(c.Request.Context()).Errorf("events stream: snapshot for %s: %v", logsafe.User(u.Email), err)
			return false
		}
		if resync {
			snap["resync"] = true
		}
		send("snapshot", snap)
		return true
	}

	if !sendSnapshot(false) {
		return
	}

	// Heartbeat keeps intermediaries (reverse proxies, load balancers) from
	// idling the connection out during long quiet periods, and lets the client
	// notice a dead connection.
	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	// The session is checked at the door only; a stream can stay open for
	// days, so it is checked again every so often and ends once the session
	// would no longer be let in.
	liveUntil := u.LiveUntil()
	recheck := time.NewTicker(streamRecheckPeriod)
	defer recheck.Stop()

	ctx := c.Request.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-recheck.C:
			if !streamSessionValid(u, liveUntil) {
				return
			}
		case <-sub.Resync:
			if !sendSnapshot(true) {
				return
			}
		case ev := <-sub.Events:
			if ev.Topic != "" {
				payload := gin.H{"topic": ev.Topic}
				if ev.CollectionID != "" {
					payload["collection_id"] = ev.CollectionID
				}
				send(ev.Topic, payload)
				continue
			}
			if legacy && ev.Progress {
				continue
			}
			send("job", jobEventPayload(u.Email, ev))
		case <-heartbeat.C:
			send("ping", gin.H{})
		}
	}
}

// streamRecheckPeriod is how often an open events stream checks its session
// again. A variable so tests can shorten it.
var streamRecheckPeriod = 30 * time.Second

// streamSessionValid reports whether the session an events stream opened
// with would still be let in, as middleware.Auth and ApprovedRequired decide
// on each request: not past liveUntil, the account approved and on the same
// token generation (cached for a few seconds per process).
var streamSessionValid = func(u *middleware.UserClaims, liveUntil time.Time) bool {
	if !liveUntil.IsZero() && time.Now().After(liveUntil) {
		return false
	}
	status, tv, err := db.GetStatusAndTokenVersionCached(u.Email)
	return err == nil && status == db.UserStatusApproved && tv == u.TokenVersion
}

// userEventsSnapshot is everything a fresh stream needs to be current. It
// fails rather than report an empty state it did not actually read.
func userEventsSnapshot(userID string) (gin.H, error) {
	list, err := rag.ListIngestJobsByUserID(userID)
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	citation, err := citationCountPayload(userID)
	if err != nil {
		return nil, fmt.Errorf("citation-count job: %w", err)
	}
	return gin.H{"jobs": list, "citation": citation, "topics": streamTopics}, nil
}

// streamTopics are the change topics this server sends. Clients poll for any
// topic missing from it, so a frontend deployed ahead of the backend that
// introduces a topic keeps working.
var streamTopics = []string{jobevents.TopicLibrary, jobevents.TopicSharedLibrary, jobevents.TopicConversations, jobevents.TopicDiscoveryPicks}

// ingestJobTypes are the job types GET /jobs lists.
var ingestJobTypes = map[string]bool{rag.JobType: true, ZoteroImportJobType: true, RefImportJobType: true}

// jobEventPayload adds the job's current state to an event. A row that cannot
// be read, or belongs to someone else, leaves the bare pointer, which tells
// the client to re-read the list itself.
func jobEventPayload(userID string, ev jobevents.Event) gin.H {
	out := gin.H{"job_id": ev.JobID, "type": ev.Type, "status": ev.Status, "stage": ev.Stage}
	switch {
	case ingestJobTypes[ev.Type]:
		row, err := db.GetJobByID(ev.JobID)
		if err == nil && row != nil && row.UserID == userID {
			out["job"] = rag.JobFromRow(*row)
		}
	case ev.Type == citationCountJobType:
		if citation, err := citationCountPayload(userID); err == nil {
			out["citation"] = citation
		}
	}
	return out
}

func cancelJobHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	jobID := c.Param("jobId")

	job := jobs.R.GetByID(jobID)
	if job == nil {
		// Job was submitted on a different replica — restore from DB.
		if row, err := db.GetJobByID(jobID); err == nil && row != nil {
			job = jobs.R.Restore(*row)
		}
	}
	if job == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": msgImportGone})
		return
	}
	if job.UserID() != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": msgImportGone})
		return
	}

	extra := job.Extra()

	if job.Type() != rag.JobType {
		// A batch import (Zotero, .bib/.ris): its worker notices the failed
		// row and stops; papers it already added stay in the library, and
		// their own PDF jobs can be cancelled one by one. Its staged upload
		// is the worker's to remove.
		if !jobs.IsTerminalStatus(job.Status()) {
			jobs.R.FailJob(job, "cancelled by user")
		}
		// One waiting on its owner (a preview, a review) is held out of its
		// queue; release it so the worker claims it, sees it cancelled and
		// removes the staged upload.
		var unholdErr error
		switch job.Type() {
		case ZoteroImportJobType:
			unholdErr = db.UnholdZoteroImport(jobID)
		case RefImportJobType:
			unholdErr = db.UnholdRefImport(jobID)
		}
		if unholdErr != nil {
			logging.Ctx(c.Request.Context()).Errorf("user cancelJob: release held import %s: %v", jobID, unholdErr)
		}
		workerwake.Notify()
		c.JSON(http.StatusOK, gin.H{"status": "cancelled"})
		return
	}

	// Delete any partial state asynchronously: the documents row is removed
	// inline (so the user-visible state flips immediately), and Qdrant chunks
	// + the pre-uploaded PDF blob are reaped by the ingestion-worker.
	docID, _ := extra["doc_id"].(string)
	pendingBlob, _ := extra["blob_name"].(string)
	cleanupBlob := pendingBlob
	attachExisting, _ := extra["attach_existing"].(bool)
	if docID != "" && attachExisting {
		// Attaching a PDF to a paper already in the library: the paper, with
		// its notes and tags, stays; only what this job added goes.
		if err := db.EnqueueDocumentCleanup(docID, pendingBlob); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user cancelJob: enqueue cleanup error: %v", err)
		} else {
			workerwake.Notify()
		}
		// An imported paper waiting on this PDF now has none coming.
		if err := db.ClearDocumentPDFPending(docID); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user cancelJob: clear pdf_pending: %v", err)
		}
		docID = ""
	}
	if docID != "" {
		if doc, err := db.GetDocument(docID); err == nil {
			if doc.PDFBlobName != "" {
				cleanupBlob = doc.PDFBlobName
			}
			// A cancelled ingestion never became a paper, so there is nothing
			// to put in the trash: this is the partial row going for good.
			if dbErr := db.PurgeDocument(docID); dbErr != nil {
				logging.Ctx(c.Request.Context()).Errorf("user cancelJob: PurgeDocument error: %v", dbErr)
			}
		}
		if err := db.EnqueueDocumentCleanup(docID, cleanupBlob); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user cancelJob: enqueue cleanup error: %v", err)
		} else {
			workerwake.Notify()
		}
	}

	// Remove the temp PDF file (best-effort; may not exist in blob mode).
	if filePath, _ := extra["file_path"].(string); filePath != "" {
		if err := os.Remove(filePath); err != nil && !os.IsNotExist(err) {
			logging.Ctx(c.Request.Context()).Errorf("user cancelJob: remove temp file %s: %v", filePath, err)
		}
	}

	jobs.R.FailJob(job, "cancelled by user")
	c.JSON(http.StatusOK, gin.H{"status": "cancelled"})
}

func retryJobHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	jobID := c.Param("jobId")

	job := jobs.R.GetByID(jobID)
	if job == nil {
		// Job was submitted on a different replica — restore from DB.
		if row, err := db.GetJobByID(jobID); err == nil && row != nil {
			job = jobs.R.Restore(*row)
		}
	}
	if job == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": msgImportGone})
		return
	}
	if job.UserID() != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": msgImportGone})
		return
	}
	retryFailedJob(c, job, user.Email, user.Name)
}

// AdminRetryJob re-runs another account's failed upload as that account, for
// the admin console's failed-jobs list.
func AdminRetryJob(c *gin.Context, jobID string) {
	job := jobs.R.GetByID(jobID)
	if job == nil {
		if row, err := db.GetJobByID(jobID); err == nil && row != nil {
			job = jobs.R.Restore(*row)
		}
	}
	if job == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": msgImportGone})
		return
	}
	owner, err := db.GetUserByID(job.UserID())
	if err != nil || owner == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "The account this import belonged to no longer exists."})
		return
	}
	name := owner.DisplayName
	if name == "" {
		name = owner.Username
	}
	retryFailedJob(c, job, owner.UserID, name)
}

// retryFailedJob re-submits a failed upload for its owner (ownerID, shown as
// ownerName) and answers the request.
func retryFailedJob(c *gin.Context, job *jobs.Job, ownerID, ownerName string) {
	jobID := job.ID()
	if job.Status() != "failed" {
		c.JSON(http.StatusConflict, gin.H{"error": msgRetryNotFailed})
		return
	}

	if job.Type() != rag.JobType {
		c.JSON(http.StatusConflict, gin.H{"error": msgRetryBatch})
		return
	}

	extra := job.Extra()
	attachExisting, _ := extra["attach_existing"].(bool)

	// Clean up any partial data written by the failed run. The documents row is
	// removed inline so the retry starts from a clean slate; Qdrant chunks are
	// reaped asynchronously by the worker. The pre-uploaded blob is not: the
	// retry below reuses it, and queueing it for deletion would race the
	// retry's own read of it.
	docID, _ := extra["doc_id"].(string)
	if docID != "" && attachExisting {
		// The paper the PDF was being attached to stays and the retry
		// attaches to the same row. Nothing is queued for cleanup: the
		// pipeline already drops a failed run's chunks, and a cleanup by
		// document id would race the retry's own.
	} else if docID != "" {
		pendingBlob, _ := extra["blob_name"].(string)
		cleanupBlob := ""
		if doc, err := db.GetDocument(docID); err == nil {
			if doc.PDFBlobName != "" && doc.PDFBlobName != pendingBlob {
				cleanupBlob = doc.PDFBlobName
			}
			// Same as cancel: a failed run's partial row is not a paper, and
			// the retry needs a clean slate rather than a trashed twin.
			if dbErr := db.PurgeDocument(docID); dbErr != nil {
				logging.Ctx(c.Request.Context()).Warnf("user retryJob: PurgeDocument error: %v", dbErr)
			}
		}
		if err := db.EnqueueDocumentCleanup(docID, cleanupBlob); err != nil {
			logging.Ctx(c.Request.Context()).Warnf("user retryJob: enqueue cleanup error: %v", err)
		} else {
			workerwake.Notify()
		}
	}

	strVal := func(key string) string { v, _ := extra[key].(string); return v }
	boolVal := func(key string) bool { v, _ := extra[key].(bool); return v }

	// Reuse the existing blob/file path from the failed job; the PDF is
	// already staged. We only need to confirm reachability and to compute
	// page count for the new document row.
	blobName := strVal("blob_name")
	filePath := strVal("file_path")
	usePath := ""

	if blobName != "" && blob.Enabled() {
		// Reachability check: open the stream, immediately discard.
		rc, dlErr := blob.OpenStream(blobName)
		if dlErr == nil {
			rc.Close()
		} else {
			logging.Ctx(c.Request.Context()).Warnf("user retryJob: blob open error: %v", dlErr)
			blobName = ""
		}
	}
	if blobName == "" && filePath != "" {
		// Validate the file path is within the expected upload directory.
		expectedUploadDir := filepath.Join(os.TempDir(), "techno-rag-uploads")
		cleanPath := filepath.Clean(filePath)
		if !strings.HasPrefix(cleanPath, expectedUploadDir+string(filepath.Separator)) || !(strings.HasSuffix(cleanPath, ".pdf") || (boolVal("web_capture") && strings.HasSuffix(cleanPath, ".html"))) {
			logging.Ctx(c.Request.Context()).Errorf("user retryJob: job %s names a file outside the upload directory", jobID)
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": msgPDFGone})
			return
		}
		if _, statErr := os.Stat(cleanPath); statErr != nil {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": msgPDFGone})
			return
		}
		usePath = cleanPath
	}
	if blobName == "" && usePath == "" {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": msgPDFGone})
		return
	}

	// The prior job's page_count is reused (it does not change across
	// retries); when it has none the worker counts the pages.
	pageCount := 0
	if v, ok := extra["page_count"].(float64); ok {
		pageCount = int(v)
	}
	newDocID := uuid.New().String()
	if attachExisting && docID != "" {
		newDocID = docID
	}

	meta := rag.Metadata{
		DocID:           newDocID,
		FileName:        strVal("file_name"),
		Description:     strVal("description"),
		Authors:         strVal("authors"),
		Version:         strVal("version"),
		UserName:        ownerName,
		UserID:          ownerID,
		PageCount:       pageCount,
		IsResearchPaper: boolVal("is_research_paper"),
		Collection:      strVal("collection"),
		CollectionID:    strVal("collection_id"),
		ContentHash:     strVal("content_hash"),
		BlobName:        blobName,
		SourceURL:       strVal("source_url"),
		ImportedVia:     strVal("imported_via"),
		AttachExisting:  attachExisting,
		InferTitle:      boolVal("infer_title"),
		// What the first attempt was told about the kind of work.
		ItemType:   strVal("item_type"),
		AccessDate: strVal("access_date"),
		PubDate:    strVal("pub_date"),
		Venue:      strVal("venue"),
		Publisher:  strVal("publisher"),
		Number:     strVal("number"),
		Genre:      strVal("genre"),
		ISBN:       strVal("isbn"),
		WorkExtra:  rag.StringMapFromExtra(extra, "work_extra"),
		// A read that settled the type is not made again; a failed one is.
		WorkInference: strVal("work_inference"),
		// A capture whose conversion failed is still HTML; one converted
		// before a later step failed is a PDF, which the worker measures
		// instead of converting again. Either way it keeps its origin.
		WebCapture: boolVal("web_capture"),
	}

	newJobID, err := rag.SubmitJob(usePath, meta)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgImportFailed})
		return
	}
	logging.Ctx(c.Request.Context()).Infof("user retryJob: re-enqueued failed job %s as new job %s for %q (user=%s)", jobID, newJobID, logsafe.Ref(meta.FileName), logsafe.User(ownerID))
	c.JSON(http.StatusAccepted, gin.H{"job_id": newJobID, "doc_id": newDocID})
}

func documentsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	// Server-Timing splits this response's wait into its parts in the
	// browser's network panel: it is the largest read on every library load,
	// and the place to look first when that load is slow.
	start := time.Now()
	// The fingerprint is computed from the listed rows themselves (one pass
	// over the library instead of two), so it describes exactly this list.
	// Sending it with the list lets the client's next version check skip a
	// list it already holds.
	docs, v, err := db.ListDocumentsWithVersion(user.Email)
	listDone := time.Now()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user documents: ListDocumentsWithVersion error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list documents"})
		return
	}
	c.Header("X-Library-Version", fmt.Sprintf("%d:%s", v.Count, v.UpdatedAt))
	if docs == nil {
		docs = []db.Document{}
	}
	// Attach tags to each document.
	docIDs := make([]string, len(docs))
	for i, d := range docs {
		docIDs[i] = d.ID
	}
	tagMap, err := db.ListTagsForDocuments(user.Email, docIDs)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user documents: ListTagsForDocuments error: %v", err)
	}
	for i := range docs {
		if tags, ok := tagMap[docs[i].ID]; ok {
			docs[i].Tags = tags
		}
		if docs[i].Tags == nil {
			docs[i].Tags = []db.Tag{}
		}
	}
	tagsDone := time.Now()
	body, err := json.Marshal(docs)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user documents: marshal error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list documents"})
		return
	}
	c.Header("Server-Timing", serverTiming(
		timing{"list", listDone.Sub(start)},
		timing{"tags", tagsDone.Sub(listDone)},
		timing{"encode", time.Since(tagsDone)},
	))
	writeJSONWithETag(c, body)
}

// serverTiming formats name/duration pairs as a Server-Timing header value
// ("list;dur=12.3, tags;dur=4.0"). Durations only: names are fixed strings,
// so nothing about the reader's data reaches the header.
type timing struct {
	name string
	d    time.Duration
}

func serverTiming(parts ...timing) string {
	var b strings.Builder
	for _, p := range parts {
		if b.Len() > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s;dur=%.1f", p.name, float64(p.d.Microseconds())/1000)
	}
	return b.String()
}

// writeJSONWithETag sends body with a content-hash ETag and answers a matching
// If-None-Match with an empty 304. The whole-library list is the largest
// response the app reads, and it is usually unchanged since the last read, so
// revalidation saves the transfer from origin to edge and edge to browser.
// no-cache (not no-store) lets the browser keep it and revalidate every time;
// private keeps it out of shared caches.
func writeJSONWithETag(c *gin.Context, body []byte) {
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	c.Header("ETag", etag)
	c.Header("Cache-Control", "private, no-cache")
	if etagMatches(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

// etagMatches applies If-None-Match's weak comparison. A proxy or CDN that
// compresses a response may turn a strong ETag weak, so the browser may send
// back W/"…" for a tag this server issued as "…".
func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	want := strings.TrimPrefix(etag, "W/")
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || strings.TrimPrefix(candidate, "W/") == want {
			return true
		}
	}
	return false
}

// generateDocumentSummary is rag.GenerateDocumentSummary, a variable so tests
// can run the handler without a model.
var generateDocumentSummary = rag.GenerateDocumentSummary

// canWriteDocument reports whether an access level from checkDocAccess lets
// the caller change the document itself: its owner (or the owner of a
// collection it is filed in) or a collaborator with write access.
func canWriteDocument(access string) bool {
	return access == string(authz.Owner) || access == string(authz.Write)
}

func documentSummaryHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	access := checkDocAccess(user.Email, id)
	if access == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	summary, err := db.GetDocumentSummary(id)
	if err == nil && summary != "" {
		c.JSON(http.StatusOK, gin.H{"summary": summary})
		return
	}
	// A web page gets no summary (see processEnrichment), and the paper
	// prompt is not one to spend on it at a client's asking either. Nor does
	// a document stored without embedding: the summary is written from its
	// chunks. The page says why from the document's embedding_skipped.
	if doc, derr := db.GetDocument(id); derr == nil && doc != nil && (doc.IsWebPage() || doc.EmbeddingSkipped != "") {
		c.JSON(http.StatusOK, gin.H{"summary": ""})
		return
	}

	// The caller pays for the summary they asked for, whoever owns the
	// paper; the chunks it is written from are read from the owner's index
	// (rag.GenerateDocumentSummary).
	usageCtx := aiusage.WithAttribution(c.Request.Context(), user.Email, "document_summary", id)
	ctx, cancel := context.WithTimeout(usageCtx, 120*time.Second)
	defer cancel()
	summary, err = generateDocumentSummary(ctx, id, user.Email)
	if errors.Is(err, aiusage.ErrAICreditsExhausted) {
		// Not an error to show as one: the page says why there is no
		// summary, and asks again once the credits renew.
		c.JSON(http.StatusOK, gin.H{"summary": "", "unavailable": middleware.AICreditsExhaustedCode,
			"message": db.AICreditsRefusalMessage(err), "resets_at": db.AICreditsResetAt()})
		return
	}
	if errors.Is(err, aiusage.ErrAICreditsUnavailable) {
		c.JSON(http.StatusServiceUnavailable, middleware.AICreditsUnavailableBody())
		return
	}
	if err != nil {
		logging.Ctx(ctx).Errorf("user documentSummary: GenerateDocumentSummary error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate summary"})
		return
	}

	// Only someone who may edit the paper stores the summary on it: a
	// read-only collaborator gets theirs, but does not write to the owner's
	// paper.
	if canWriteDocument(access) {
		if err := db.SetDocumentSummary(id, summary); err != nil {
			logging.Ctx(ctx).Errorf("user documentSummary: SetDocumentSummary error: %v", err)
		}
	}

	c.JSON(http.StatusOK, gin.H{"summary": summary})
}

func documentCitationsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	if access := checkDocAccess(user.Email, id); access == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	citations, err := db.GetCitationsByDocID(id)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user documentCitations: GetCitationsByDocID error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get citations"})
		return
	}
	if citations == nil {
		citations = []db.Citation{}
	}
	c.JSON(http.StatusOK, citations)
}

type resolvedReferencePreviewResponse struct {
	rag.ReferencePreview
	MatchedDocID *string `json:"matched_doc_id"`
}

// resolveReferencePreviewHandler resolves a bibliography entry that was not
// present in the DOI-based citation table. It is intentionally scoped to a
// readable source document: a caller cannot turn this into a general-purpose
// metadata or LLM endpoint.
func resolveReferencePreviewHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	docID := c.Param("id")
	if access := checkDocAccess(user.Email, docID); access == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	var body struct {
		RawReference string `json:"raw_reference" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "raw_reference is required"})
		return
	}
	if len(body.RawReference) > 6000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "reference is too long"})
		return
	}

	_, disableDBLP, _, disableOpenAlex, err := db.GetIntegrationPrefs(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("resolve reference: integration preferences for %s: %v", logsafe.User(user.Email), err)
	}
	usageCtx := aiusage.WithAttribution(c.Request.Context(), user.Email, "reference_preview", docID)
	usageCtx = tracing.WithContentConsent(usageCtx, db.TraceContentConsent(user.Email), user.Email)
	ctx, cancel := context.WithTimeout(usageCtx, 25*time.Second)
	defer cancel()

	preview, err := rag.ResolveReferencePreview(ctx, body.RawReference, !disableDBLP, !disableOpenAlex)
	if err != nil {
		logging.Ctx(ctx).Errorf("resolve reference for doc %s: %v", docID, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "reference could not be resolved"})
		return
	}
	response := resolvedReferencePreviewResponse{ReferencePreview: preview}
	if preview.DOI != "" {
		if index, indexErr := db.ListDocumentDOIsByUserID(user.Email); indexErr == nil {
			if matchedID, ok := index[preview.DOI]; ok {
				response.MatchedDocID = &matchedID
			}
		}
	}
	c.JSON(http.StatusOK, response)
}

func citationGraphHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	collectionsParam := c.Query("collections")
	var collections []string
	if collectionsParam != "" {
		for _, s := range strings.Split(collectionsParam, ",") {
			s = strings.TrimSpace(s)
			if s != "" {
				collections = append(collections, s)
			}
		}
	}

	edges, err := db.GetCitationGraph(user.Email, collections)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user citationGraph: GetCitationGraph error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get citation graph"})
		return
	}
	if edges == nil {
		edges = []db.CitationEdge{}
	}

	// Build nodes and adjacency from edges.
	type Node struct {
		ID        string `json:"id"`
		Label     string `json:"label"`
		InLibrary bool   `json:"in_library"`
		Authors   string `json:"authors,omitempty"`
		Year      string `json:"year,omitempty"`
		DblpRec   string `json:"dblp_rec,omitempty"`
		DOI       string `json:"doi,omitempty"`
	}
	nodeMap := make(map[string]Node)
	type Edge struct {
		Source string `json:"source"`
		Target string `json:"target"`
	}
	var graphEdges []Edge

	// Build a map of document dblp_rec values for internal nodes.
	docDblpRec := make(map[string]string)
	if userDocs, err := db.ListDocumentsByUserID(user.Email); err == nil {
		for _, d := range userDocs {
			if d.DblpRec != "" {
				docDblpRec[d.ID] = d.DblpRec
			}
		}
	}

	// Deduplicate external refs by normalized key (first_author + year).
	externalKeyToID := make(map[string]string)
	// Track DOIs by dedup key so we can merge them.
	externalKeyDOI := make(map[string]string)

	for _, e := range edges {
		// Ensure source doc node exists.
		if _, ok := nodeMap[e.SourceDocID]; !ok {
			nodeMap[e.SourceDocID] = Node{ID: e.SourceDocID, Label: e.SourceLabel, InLibrary: true, DblpRec: docDblpRec[e.SourceDocID]}
		}

		var targetID string
		if e.MatchedDocID != nil {
			targetID = *e.MatchedDocID
			if _, ok := nodeMap[targetID]; !ok {
				nodeMap[targetID] = Node{ID: targetID, Label: e.MatchedLabel, InLibrary: true, DblpRec: docDblpRec[targetID]}
			}
		} else {
			// Deduplicate external refs by authors+year.
			key := strings.ToLower(e.ParsedAuthors) + "|" + e.ParsedYear
			if key == "|" {
				key = e.RawReference // fallback: use raw text as key
			}
			if existing, ok := externalKeyToID[key]; ok {
				targetID = existing
				// Merge DOI if found on a later edge.
				if e.ReferenceDOI != "" && externalKeyDOI[key] == "" {
					externalKeyDOI[key] = e.ReferenceDOI
					n := nodeMap[targetID]
					n.DOI = e.ReferenceDOI
					nodeMap[targetID] = n
				}
			} else {
				targetID = "ext-" + strconv.Itoa(len(externalKeyToID))
				externalKeyToID[key] = targetID
				externalKeyDOI[key] = e.ReferenceDOI
				label := rag.CleanDisplayTitle(e.ParsedTitle)
				// Build a readable label: prefer title, fall back to "Author (Year)"
				if label == "" || len(label) < 10 {
					if e.ParsedAuthors != "" && e.ParsedYear != "" {
						// Use first author surname + year
						author := e.ParsedAuthors
						if ci := strings.Index(author, ","); ci > 0 {
							author = strings.TrimSpace(author[:ci])
						} else if parts := strings.Fields(author); len(parts) > 0 {
							author = parts[0]
						}
						label = author + " (" + e.ParsedYear + ")"
					} else if e.ParsedAuthors != "" {
						author := e.ParsedAuthors
						if ci := strings.Index(author, ","); ci > 0 {
							author = strings.TrimSpace(author[:ci])
						}
						label = author
					} else {
						label = rag.CleanDisplayTitle(e.RawReference)
						if label == "" {
							label = e.RawReference
							if len(label) > 60 {
								label = label[:60] + "…"
							}
						}
					}
				}
				nodeMap[targetID] = Node{ID: targetID, Label: label, InLibrary: false, Authors: e.ParsedAuthors, Year: e.ParsedYear, DblpRec: e.DblpRec, DOI: e.ReferenceDOI}
			}
		}

		graphEdges = append(graphEdges, Edge{Source: e.SourceDocID, Target: targetID})
	}

	nodes := make([]Node, 0, len(nodeMap))
	for _, n := range nodeMap {
		nodes = append(nodes, n)
	}
	if graphEdges == nil {
		graphEdges = []Edge{}
	}

	c.JSON(http.StatusOK, gin.H{"nodes": nodes, "edges": graphEdges})
}

func sampleQuestionsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var collections []string
	if param := c.Query("collections"); param != "" {
		for _, col := range strings.Split(param, ",") {
			if col = strings.TrimSpace(col); col != "" {
				collections = append(collections, col)
			}
		}
	}
	questions, err := db.GetSampleQuestionsByCollections(user.Email, collections)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user sampleQuestions: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get sample questions"})
		return
	}
	if questions == nil {
		questions = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"questions": questions})
}

func collectionsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	// The collection rows (ids, nesting, order) serve the sharing features and
	// the tree; the names are derived from the same rows, read once.
	colObjects, err := db.ListCollectionsByOwnerID(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user collections: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list collections"})
		return
	}
	cols, err := db.ListCollectionNames(user.Email, colObjects)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user collections: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list collections"})
		return
	}
	if cols == nil {
		cols = []string{}
	}

	// Lazy-sync: ensure every document-level collection name has a row in
	// the collections table so the share button appears for all collections.
	// The names on documents are paths, so a document filed into a nested
	// collection creates the levels it needs, exactly as an upload would.
	paths := db.CollectionPaths(colObjects)
	known := make(map[string]bool, len(colObjects))
	for _, path := range paths {
		known[path] = true
	}
	synced := false
	for _, name := range cols {
		if !known[name] {
			if _, err := db.EnsureCollection(user.Email, name); err == nil {
				synced = true
			}
		}
	}
	if synced {
		colObjects, _ = db.ListCollectionsByOwnerID(user.Email)
		paths = db.CollectionPaths(colObjects)
	}

	type colInfo struct {
		ID string `json:"id"`
		// Name is the full path ("Thesis/Related Work"): every name-addressed
		// surface — the filter tabs, documents.collection, the bibliography
		// route — identifies a collection by it, and a bare name stops being
		// unique once collections nest.
		Name string `json:"name"`
		// Label is the collection's own name, without its ancestors, for a
		// tree that already draws the nesting.
		Label string `json:"label"`
		// ParentID is the collection this one sits in, empty at the root.
		ParentID string `json:"parent_id,omitempty"`
		// MemberCount is how many people the owner has shared this collection
		// with. The library uses it to warn before an action removes their
		// access — moving a paper out of a shared collection, for instance.
		MemberCount int    `json:"member_count"`
		SortOrder   int    `json:"sort_order"`
		Archived    bool   `json:"archived"`
		FolderID    string `json:"folder_id,omitempty"`
	}
	var colInfos []colInfo
	archivedPaths := make(map[string]bool)
	colIDs := make([]string, len(colObjects))
	for i, co := range colObjects {
		colIDs[i] = co.ID
	}
	memberCounts, merr := db.CountCollectionMembers(colIDs)
	if merr != nil {
		logging.Ctx(c.Request.Context()).Errorf("user collections: CountCollectionMembers: %v", merr)
	}
	for _, co := range colObjects {
		parentID := ""
		if co.ParentID != nil {
			parentID = *co.ParentID
		}
		folderID := ""
		if co.FolderID != nil {
			folderID = *co.FolderID
		}
		colInfos = append(colInfos, colInfo{
			ID:          co.ID,
			Name:        paths[co.ID],
			Label:       co.Name,
			ParentID:    parentID,
			MemberCount: memberCounts[co.ID],
			SortOrder:   co.SortOrder,
			Archived:    co.ArchivedAt != nil,
			FolderID:    folderID,
		})
		if co.ArchivedAt != nil {
			archivedPaths[paths[co.ID]] = true
		}
	}
	if colInfos == nil {
		colInfos = []colInfo{}
	}

	// Fold in collections that exist as formal rows but hold no documents yet
	// (e.g. created empty from the Library or extension) so they still surface
	// as selectable tabs/pills. Document-derived names already live in cols.
	seen := make(map[string]bool, len(cols))
	for _, name := range cols {
		seen[name] = true
	}
	for _, co := range colObjects {
		if path := paths[co.ID]; !seen[path] {
			cols = append(cols, path)
			seen[path] = true
		}
	}
	// The flat names are also consumed by the conversation picker. Return them
	// in the same sibling order as the tree, so a drag in the library is visible
	// everywhere collections are displayed.
	ordered := orderedCollectionPaths(colObjects, paths)
	seenOrdered := make(map[string]bool, len(ordered))
	for _, path := range ordered {
		seenOrdered[path] = true
	}
	var legacy []string
	for _, path := range cols {
		if !seenOrdered[path] {
			legacy = append(legacy, path)
		}
	}
	sort.Strings(legacy)
	cols = append(ordered, legacy...)
	active := make([]string, 0, len(cols))
	archived := make([]string, 0)
	for _, path := range cols {
		if archivedPaths[path] {
			archived = append(archived, path)
		} else {
			active = append(active, path)
		}
	}

	folders, ferr := db.ListCollectionFolders(user.Email)
	if ferr != nil {
		logging.Ctx(c.Request.Context()).Errorf("user collections: folders: %v", ferr)
		folders = []db.CollectionFolder{}
	}
	c.JSON(http.StatusOK, gin.H{
		"collections":          cols,
		"active_collections":   active,
		"archived_collections": archived,
		"collection_details":   colInfos,
		"folders":              folders,
	})
}

func orderedCollectionPaths(cols []db.Collection, paths map[string]string) []string {
	children := make(map[string][]db.Collection)
	for _, col := range cols {
		parent := ""
		if col.ParentID != nil {
			parent = *col.ParentID
		}
		children[parent] = append(children[parent], col)
	}
	for parent := range children {
		sort.SliceStable(children[parent], func(i, j int) bool {
			if children[parent][i].SortOrder != children[parent][j].SortOrder {
				return children[parent][i].SortOrder < children[parent][j].SortOrder
			}
			return children[parent][i].Name < children[parent][j].Name
		})
	}
	ordered := make([]string, 0, len(cols))
	var visit func(string)
	visit = func(parent string) {
		for _, col := range children[parent] {
			ordered = append(ordered, paths[col.ID])
			visit(col.ID)
		}
	}
	visit("")
	return ordered
}

// resolveCollectionTarget is db.ResolveCollectionTarget with the logging these
// handlers want: a collection that could not be resolved still files the paper
// under the requested text, so the move is not silently dropped.
func resolveCollectionTarget(ownerID, requested string) (collectionID, path string) {
	id, path, err := db.ResolveCollectionTarget(ownerID, requested)
	if err != nil {
		logging.Errorf("user collections: resolving collection %q: %v", requested, err)
	}
	return id, path
}

func resolveCollectionTargets(ownerID string, requested []string) ([]string, []string, error) {
	var ids, paths []string
	seen := make(map[string]bool)
	for _, value := range requested {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		id, path, err := db.ResolveCollectionTarget(ownerID, value)
		if err != nil {
			return nil, nil, err
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		paths = append(paths, path)
	}
	return ids, paths, nil
}

func collectionFolderNameError(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "folder name is required"
	}
	if len([]rune(name)) > 100 {
		return "folder name is too long"
	}
	if strings.ContainsAny(name, "/\\") {
		return "folder names cannot contain / or \\"
	}
	return ""
}

func collectionFoldersHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	folders, err := db.ListCollectionFolders(user.Email)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list collection folders"})
		return
	}
	if folders == nil {
		folders = []db.CollectionFolder{}
	}
	c.JSON(http.StatusOK, folders)
}

func createCollectionFolderHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	if msg := collectionFolderNameError(body.Name); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}
	folder, err := db.CreateCollectionFolder(user.Email, strings.TrimSpace(body.Name))
	if err != nil {
		if strings.Contains(err.Error(), "collection_folders_owner_id_name_key") {
			c.JSON(http.StatusConflict, gin.H{"error": "a folder with that name already exists"})
			return
		}
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create collection folder"})
		return
	}
	c.JSON(http.StatusOK, folder)
}

func renameCollectionFolderHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	if msg := collectionFolderNameError(body.Name); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}
	if err := db.RenameCollectionFolder(user.Email, c.Param("id"), strings.TrimSpace(body.Name)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "folder not found"})
			return
		}
		if strings.Contains(err.Error(), "collection_folders_owner_id_name_key") {
			c.JSON(http.StatusConflict, gin.H{"error": "a folder with that name already exists"})
			return
		}
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to rename collection folder"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func deleteCollectionFolderHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if err := db.DeleteCollectionFolder(user.Email, c.Param("id")); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "folder not found"})
			return
		}
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete collection folder"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func setCollectionFolderHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		FolderID string `json:"folder_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	col, err := library.Resolve(user.Email, c.Param("name"))
	if err != nil || col == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
		return
	}
	if err := db.SetCollectionFolder(user.Email, col.ID, strings.TrimSpace(body.FolderID)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "collection or folder not found"})
			return
		}
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update collection folder"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// createCollectionHandler creates an empty collection so users can organize
// documents into it (or share it) before any document has been uploaded.
// Names are case-sensitive and unique per owner; the underlying upsert makes
// this idempotent, so re-creating an existing collection returns it as-is.
func createCollectionHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	var body struct {
		Name string `json:"name"`
		// ParentID nests the new collection inside an existing one. Omit it
		// for a top-level collection, which is what every client that predates
		// nesting sends.
		ParentID string `json:"parent_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}

	var parentID *string
	if id := strings.TrimSpace(body.ParentID); id != "" {
		parent, err := library.Resolve(user.Email, id)
		if err != nil || parent == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "parent collection not found"})
			return
		}
		parentID = &parent.ID
	}

	col, path, err := library.Create(user.Email, strings.TrimSpace(body.Name), parentID)
	if err != nil {
		if errors.Is(err, library.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "parent collection not found"})
			return
		}
		if msg, ok := collectionShapeError(err); ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": msg})
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("user createCollection: Create error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create collection"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"id": col.ID, "name": path, "label": col.Name, "parent_id": body.ParentID})
}

// collectionShapeError maps the tree-shaping failures onto the message the
// client should see, and reports whether the error was one of them. Everything
// else is a server fault and is logged rather than shown.
func collectionShapeError(err error) (string, bool) {
	var nameErr *library.NameError
	switch {
	case errors.As(err, &nameErr):
		return nameErr.Error(), true
	case errors.Is(err, db.ErrCollectionCycle),
		errors.Is(err, db.ErrCollectionTooDeep),
		errors.Is(err, db.ErrCollectionNameTaken),
		errors.Is(err, library.ErrNameTaken):
		return err.Error(), true
	default:
		return "", false
	}
}

// moveCollectionHandler re-parents a collection. The :name segment carries the
// collection's id: a move is the one operation that cannot be addressed by
// name, since the name it is moving to may already exist somewhere else in the
// tree.
//
// Cycles and over-deep moves come back as 400 with the reason, so the library
// can say what went wrong instead of reporting a failure.
func moveCollectionHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("name")

	var body struct {
		// ParentID is the collection to move into; empty moves it back to the
		// top level.
		ParentID string `json:"parent_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}

	var parentID *string
	if p := strings.TrimSpace(body.ParentID); p != "" {
		parentID = &p
	}

	res, err := library.Move(user.Email, id, parentID)
	if err != nil {
		if errors.Is(err, library.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
			return
		}
		if msg, ok := collectionShapeError(err); ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": msg})
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("user moveCollection: Move %s: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to move collection"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok", "name": res.Path, "updated": res.Updated})
}

func reorderCollectionsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || len(body.IDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a non-empty collection id list is required"})
		return
	}
	if err := db.ReorderCollections(user.Email, body.IDs); err != nil {
		if errors.Is(err, db.ErrCollectionNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "collections must be siblings"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func archiveCollectionHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Archived *bool `json:"archived"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Archived == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "archived must be a boolean"})
		return
	}
	ref := c.Param("name")
	col, err := library.Resolve(user.Email, ref)
	if err != nil || col == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
		return
	}
	if err := db.ArchiveCollection(col.ID, user.Email, *body.Archived); err != nil {
		if errors.Is(err, db.ErrCollectionNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("user archiveCollection: %s: %v", ref, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update collection archive state"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "archived": *body.Archived})
}

func updateDocumentCollectionHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	doc, err := db.GetDocument(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	if doc.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your document"})
		return
	}

	var body struct {
		Collection string `json:"collection"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}

	// Sync the collections table. The target is a path, so moving a paper into
	// "Thesis/Related Work" creates the levels it needs — and the row then
	// stores the path that collection actually has, not the string that was
	// typed, which may differ in spacing.
	colID, path := resolveCollectionTarget(user.Email, body.Collection)
	if err := db.UpdateDocumentFields(id, map[string]string{"collection": path}); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user updateDocumentCollection: UpdateDocumentFields error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update collection"})
		return
	}
	// An empty id is the uncategorized case, and clears the column: a paper
	// that keeps its old collection_id goes on counting towards the collection
	// it just left.
	if err := db.SyncDocumentCollectionID(id, colID); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user updateDocumentCollection: SyncDocumentCollectionID error: %v", err)
	}

	// Qdrant payload sync is deferred to the ingestion worker so we don't block
	// the request on a Qdrant cold-start. The library reflects the change as
	// soon as the Postgres row is updated (same model as document delete).
	if err := db.EnqueueCollectionPayloadUpdate(id, path, colID); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user updateDocumentCollection: EnqueuePayloadUpdate error: %v", err)
	}
	workerwake.Notify()
	markAutofileOverridden(id)

	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// updateDocumentCollectionsHandler replaces the complete set of collections
// for one owned paper. The first collection remains the legacy primary path;
// the normalized table preserves every selected membership.
func updateDocumentCollectionsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")
	var body struct {
		Collections []string `json:"collections"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	doc, err := db.GetDocument(id)
	if err != nil || doc == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	if doc.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your document"})
		return
	}
	if err := applyDocumentCollections(user.Email, id, body.Collections); err != nil {
		if errors.Is(err, db.ErrCollectionTooDeep) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("user updateDocumentCollections: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update collections"})
		return
	}
	markAutofileOverridden(id)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func applyDocumentCollections(ownerID, docID string, requested []string) error {
	ids, paths, err := resolveCollectionTargets(ownerID, requested)
	if err != nil {
		return err
	}
	primaryID := ""
	primaryPath := ""
	if len(ids) > 0 {
		primaryID, primaryPath = ids[0], paths[0]
	}
	if err := db.SetDocumentCollections(docID, ids, primaryID); err != nil {
		return err
	}
	if err := db.UpdateDocumentFields(docID, map[string]string{"collection": primaryPath}); err != nil {
		return err
	}
	if err := db.EnqueueCollectionPayloadUpdate(docID, primaryPath, primaryID); err != nil {
		return err
	}
	workerwake.Notify()
	return nil
}

func batchUpdateCollectionHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	var body struct {
		DocIDs     []string `json:"doc_ids"`
		Collection string   `json:"collection"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || len(body.DocIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}

	// Pre-ensure the target collection exists, once for the whole batch.
	colID, path := resolveCollectionTarget(user.Email, body.Collection)

	updated := 0
	for _, id := range body.DocIDs {
		doc, err := db.GetDocument(id)
		if err != nil || doc.UserID != user.Email {
			continue
		}
		if err := db.UpdateDocumentFields(id, map[string]string{"collection": path}); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("batchUpdateCollection: UpdateDocumentFields error for %s: %v", id, err)
			continue
		}
		if err := db.SyncDocumentCollectionID(id, colID); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("batchUpdateCollection: SyncDocumentCollectionID error for %s: %v", id, err)
		}
		// Defer the Qdrant payload write to the ingestion worker (see
		// updateDocumentCollectionHandler) so the batch returns immediately.
		if err := db.EnqueueCollectionPayloadUpdate(id, path, colID); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("batchUpdateCollection: EnqueuePayloadUpdate error for %s: %v", id, err)
		}
		markAutofileOverridden(id)
		updated++
	}

	if updated == 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": "no documents updated"})
		return
	}
	workerwake.Notify()
	c.JSON(http.StatusOK, gin.H{"status": "ok", "updated": updated})
}

func batchUpdateCollectionsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		DocIDs      []string `json:"doc_ids"`
		Collections []string `json:"collections"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || len(body.DocIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	updated := 0
	for _, id := range body.DocIDs {
		doc, err := db.GetDocument(id)
		if err != nil || doc == nil || doc.UserID != user.Email {
			continue
		}
		if err := applyDocumentCollections(user.Email, id, body.Collections); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("batchUpdateCollections: %s: %v", id, err)
			continue
		}
		markAutofileOverridden(id)
		updated++
	}
	if updated == 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": "no documents updated"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "updated": updated})
}

func deleteDocumentHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	doc, err := db.GetDocument(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	if doc.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your document"})
		return
	}

	if err := db.SoftDeleteDocument(id, user.Email); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user deleteDocument: SoftDeleteDocument error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete document"})
		return
	}
	markTrashedInQdrant(id, true)

	// Nothing is enqueued for cleanup: the chunks and the blob have to outlive
	// the delete for a restore to give the paper back. The reaper enqueues them
	// once the retention window closes.
	c.JSON(http.StatusOK, gin.H{"status": "deleted", "trashed": true})
}

// markTrashedInQdrant flips the `deleted` flag on the document's chunks through
// the existing payload-sync queue.
//
// The chunks stay in Qdrant until the reaper runs, so retrieval has to be told
// to skip them — otherwise a trashed paper keeps turning up as a source in
// generated answers. The queue keeps the Qdrant write off the request path, the
// same as every other payload edit.
func markTrashedInQdrant(docID string, trashed bool) {
	value := ""
	if trashed {
		value = "true"
	}
	if err := db.EnqueuePayloadUpdate(docID, "deleted", value); err != nil {
		logging.Errorf("user markTrashedInQdrant: EnqueuePayloadUpdate %s: %v", docID, err)
		return
	}
	workerwake.Notify()
}

// renameCollectionHandler renames an owned collection. The collection name is
// stored both as a formal row (collections) and denormalized onto every
// document (documents.collection + the Qdrant payload), so all three are
// updated to keep the library, filters and search in sync.
func renameCollectionHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	var body struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}

	// The :name segment carries either an id or a path; library.Rename takes
	// both, and renames a collection that only exists as text on documents by
	// rewriting those documents.
	res, err := library.Rename(user.Email, c.Param("name"), body.Name)
	if err != nil {
		if errors.Is(err, library.ErrNameTaken) {
			c.JSON(http.StatusConflict, gin.H{"error": "a collection with that name already exists"})
			return
		}
		if errors.Is(err, library.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
			return
		}
		if msg, ok := collectionShapeError(err); ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": msg})
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("user renameCollection: Rename %s: %v", c.Param("name"), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to rename collection"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok", "name": res.Path, "updated": res.Updated})
}

// deleteCollectionHandler deletes an owned collection and trashes the papers
// filed directly in it — the gesture the library offers, where "delete this
// collection" means the papers go too, recoverably.
//
// The collections nested inside it are kept: they move up to take its place,
// so the papers filed inside them stay where they are.
func deleteCollectionHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	res, err := library.Delete(user.Email, c.Param("name"), library.TrashDocuments)
	if err != nil {
		if errors.Is(err, library.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("user deleteCollection: Delete %s: %v", c.Param("name"), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete collection"})
		return
	}
	if res.Trashed == 0 && res.Failed > 0 {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete documents", "deleted": 0})
		return
	}

	c.JSON(http.StatusOK, gin.H{"deleted": res.Trashed})
}

func documentBibHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	format, ok := bibgen.ParseFormat(c.Query("format"))
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported format; expected one of " + bibgen.SupportedFormats})
		return
	}

	if access := checkDocAccess(user.Email, id); access == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	doc, err := db.GetDocument(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	// A document that has never been matched against DBLP gets one lookup now,
	// so the first citation of a freshly uploaded paper is fully populated. The
	// lookup only fills empty columns, so it cannot overwrite user edits.
	if doc.RawBibtex == "" && doc.DblpRec != "" {
		if meta, raw, rec, ferr := rag.LookupDblpBibtex(doc.DblpRec); ferr == nil {
			if storeErr := db.SetDocumentBibtexMeta(id, *meta, raw); storeErr != nil {
				logging.Ctx(c.Request.Context()).Errorf("documentBib: cache error for doc %s: %v", id, storeErr)
			}
			doc.RawBibtex = raw
			// The same first-citation lookup is the first chance this paper has
			// had at structured creators, so take it: the entry we just cached
			// would otherwise be rendered from a re-parse of the author string.
			if creators := rag.DblpCreators(rec); len(creators) > 0 {
				if wrote, cerr := db.ReplaceCreatorsFromSource(id, creators, db.CreatorSourceDblp); cerr != nil {
					logging.Ctx(c.Request.Context()).Errorf("documentBib: store creators for doc %s: %v", id, cerr)
				} else if wrote {
					doc.Creators, _ = db.ListCreators(id)
				}
			}
		} else {
			logging.Ctx(c.Request.Context()).Errorf("documentBib: dblp lookup failed for %s: %v", doc.DblpRec, ferr)
		}
	}

	// A paper with a DOI gets one Crossref lookup on its first citation too,
	// for the fields DBLP does not carry (ISSN, full date) or for papers DBLP
	// does not cover at all. The result is cached, a miss included, so this
	// runs once. Only for the owner: it fills the owner's row.
	// An arXiv paper looked up before arXiv's API was consulted holds the
	// Crossref miss marker; it gets the arXiv lookup the same way.
	needsRecord := doc.RawCSL == "" || (doc.RawCSL == "{}" && rag.IsArxivDOI(doc.DOI))
	if doc.UserID == user.Email && doc.DOI != "" && needsRecord {
		if _, _, disableCrossref, _, perr := db.GetIntegrationPrefs(doc.UserID); perr == nil && !disableCrossref {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
			if rag.StoreCrossrefRecord(ctx, id, doc.DOI) {
				if fresh, gerr := db.GetDocument(id); gerr == nil {
					doc = fresh
				}
			}
			cancel()
		}
	}

	docs := []db.Document{*doc}
	AssignCitationKeys(user.Email, docs)
	// Tells the cite popover whether to warn that the citation is only what
	// was read off the PDF.
	c.Header(bibgen.HeaderCitationBasis, string(bibgen.BasisOf(docs[0])))
	ref := bibgen.FromDocument(docs[0])
	out, err := bibgen.Render([]bibgen.Reference{ref}, format)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("documentBib: render error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to render citation"})
		return
	}

	writeBibliography(c, out, format, ref.Key)
}

// writeBibliography sends a rendered bibliography as a download.
func writeBibliography(c *gin.Context, body string, format bibgen.Format, baseName string) {
	name := sanitizeFileName(baseName)
	if name == "" {
		name = "bibliography"
	}
	c.Header("Content-Type", format.ContentType())
	c.Header("Content-Disposition", mime.FormatMediaType("attachment",
		map[string]string{"filename": name + "." + format.Extension()}))
	c.String(http.StatusOK, body)
}

// sanitizeFileName reduces a collection or cite key to something safe to put in
// a Content-Disposition filename.
func sanitizeFileName(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.':
			b.WriteRune('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

func collectionBibHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	// Either an id or a path, plus the two sentinels below. A nested
	// collection is addressed by id, since its path cannot survive a URL
	// segment.
	name := c.Param("name")

	format, ok := bibgen.ParseFormat(c.Query("format"))
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported format; expected one of " + bibgen.SupportedFormats})
		return
	}

	// __default is a sentinel for the uncategorized collection (empty string).
	// __all is a sentinel for the entire library across every collection.
	var docs []db.Document
	var err error
	switch name {
	case "__all":
		docs, err = db.ListDocumentsForCitationByUser(user.Email)
	case "__default":
		docs, err = db.ListDocumentsForCitationByCollection(user.Email, "")
	default:
		// A bibliography of a collection includes the collections nested
		// inside it: citing "Thesis" means citing the papers filed under it,
		// wherever in its tree they sit. Collections that only exist as text
		// on documents have no tree, and fall back to the flat match.
		if col, cerr := library.Resolve(user.Email, name); cerr == nil && col != nil {
			docs, err = db.ListDocumentsForCitationBySubtree(user.Email, col.ID)
		} else {
			docs, err = db.ListDocumentsForCitationByCollection(user.Email, name)
		}
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("collectionBib: DB error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load documents"})
		return
	}
	if len(docs) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "this collection has no documents to export"})
		return
	}

	AssignCitationKeys(user.Email, docs)
	out, err := bibgen.Render(bibgen.FromDocuments(docs), format)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("collectionBib: render error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to render bibliography"})
		return
	}

	fileName := name
	switch name {
	case "__all":
		fileName = "library"
	case "__default":
		fileName = "uncategorized"
	}
	writeBibliography(c, out, format, fileName)
}

// libraryFiltersHandler returns available filter values for the library view.
func libraryFiltersHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	venues, _ := db.ListDistinctVenuesByUserID(user.Email)
	years, _ := db.ListDistinctYearsByUserID(user.Email)
	tags, _ := db.ListTagsByUserID(user.Email)
	if venues == nil {
		venues = []string{}
	}
	if years == nil {
		years = []string{}
	}
	if tags == nil {
		tags = []db.Tag{}
	}

	// Include the user's taxonomy venues (from onboarding: followed venues or field subcategory).
	var taxonomyVenues []db.AcademicVenue
	if profile, err := db.GetUserProfile(user.Email); err == nil {
		if len(profile.FollowedVenueIDs) > 0 {
			taxonomyVenues, _ = db.GetVenuesByIDs(profile.FollowedVenueIDs)
		} else if profile.FieldSubcategoryID != nil {
			taxonomyVenues, _ = db.GetVenuesForSubcategory(*profile.FieldSubcategoryID)
		}
	}
	if taxonomyVenues == nil {
		taxonomyVenues = []db.AcademicVenue{}
	}

	c.JSON(http.StatusOK, gin.H{
		"venues":          venues,
		"years":           years,
		"tags":            tags,
		"taxonomy_venues": taxonomyVenues,
	})
}

// ── Citation-count job (one per user, fetches from OpenCitations + OpenAlex) ──

const citationCountJobType = "citation-count"

// maxCitingPapers caps how many citing papers each source enriches with
// metadata per document. The total citation count is always accurate (a single
// API call), but fetching bibliographic metadata for every citer does not
// scale: a paper cited 1K+ times would otherwise issue 1K+ requests. We keep a
// representative sample so the "cited by" list, trends, and discovery still
// work while the per-document work stays bounded. OpenCitations metadata is
// batched 50 DOIs to a request and OpenAlex returns it inline with the citer
// list, so this sample costs a handful of requests per document.
const maxCitingPapers = 100

// maxMergedCitingPapers caps the union of both sources' lists. The two indexes
// overlap heavily, so the merge is usually far short of this; the ceiling only
// bounds the pathological case where they share almost nothing.
const maxMergedCitingPapers = 2 * maxCitingPapers

// CitationCountResult reports the global citation count each source returned for
// a paper, and the best (largest) answer among the sources that responded.
type CitationCountResult struct {
	Best          int
	OpenCitations rag.SourceResult
	OpenAlex      rag.SourceResult
}

// anySourceAnswered reports whether at least one enabled source responded
// without error, so Best is meaningful (including a legitimate 0).
func (r CitationCountResult) anySourceAnswered() bool {
	return (r.OpenCitations.Queried && r.OpenCitations.Err == nil) ||
		(r.OpenAlex.Queried && r.OpenAlex.Err == nil)
}

// firstErr returns the first source error, for when no source answered.
func (r CitationCountResult) firstErr() error {
	if r.OpenCitations.Err != nil {
		return r.OpenCitations.Err
	}
	return r.OpenAlex.Err
}

// CitingPapersResult is the merged cited-by list plus the per-source breakdown
// behind it.
type CitingPapersResult struct {
	Papers        []db.CitingPaper
	OpenCitations rag.SourceResult
	OpenAlex      rag.SourceResult
}

// anySourceAnswered reports whether at least one enabled source responded
// without error, so an empty Papers list means "no citing papers" rather than
// "could not reach the sources".
func (r CitingPapersResult) anySourceAnswered() bool {
	return (r.OpenCitations.Queried && r.OpenCitations.Err == nil) ||
		(r.OpenAlex.Queried && r.OpenAlex.Err == nil)
}

// CitationCountJobResponse is the JSON shape for citation-count job polling.
type CitationCountJobResponse struct {
	UserID    string    `json:"user_id"`
	Status    string    `json:"status"`
	Progress  int       `json:"progress"`
	Done      int       `json:"done"`
	Total     int       `json:"total"`
	Message   string    `json:"message,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// StartCitationCountRefresh starts a citation count refresh job for the given user.
func StartCitationCountRefresh(userID string) (string, error) {
	job, err := jobs.R.Start(citationCountJobType, userID, nil)
	if err != nil {
		return "", err
	}
	logging.Go("user.citationCountWork", func() { citationCountWork(job) })
	return "refresh started", nil
}

// citationCountPayload is the citation-count status as GET
// /citation-count-job, the stream snapshot and job events all send it:
// the latest job, or {"status": "idle"} when the user has none. A failed
// read is an error, not idle.
func citationCountPayload(userID string) (any, error) {
	snap, err := citationCountJobStatus(userID)
	if err != nil {
		return nil, err
	}
	if snap == nil {
		return gin.H{"status": "idle"}, nil
	}
	return snap, nil
}

// citationCountJobStatus is the user's latest citation-count job, nil with no
// error when there is none.
func citationCountJobStatus(userID string) (*CitationCountJobResponse, error) {
	row, err := db.GetLatestJobByUserAndType(userID, citationCountJobType)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	progress := 0
	if row.ProgressTotal > 0 {
		progress = row.ProgressCurrent * 100 / row.ProgressTotal
	}
	return &CitationCountJobResponse{
		UserID:    row.UserID,
		Status:    row.Status,
		Progress:  progress,
		Done:      row.ProgressCurrent,
		Total:     row.ProgressTotal,
		Message:   row.Message,
		CreatedAt: row.StartedAt,
	}, nil
}

func citationCountRefreshHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	_, err := StartCitationCountRefresh(user.Email)
	if err != nil {
		// Job-registry errors carry table and driver detail; the caller only
		// needs to know a refresh is already in flight.
		logging.Ctx(c.Request.Context()).Errorf("user citationCountRefresh for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusConflict, gin.H{
			"error": "a citation count refresh is already running",
			"code":  "refresh_in_progress",
		})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"status": "refresh started"})
}

func citationCountJobStatusHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	// A failed read answers idle; the client polls again.
	citation, err := citationCountPayload(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("citation-count job status for %s: %v", logsafe.User(user.Email), err)
		citation = gin.H{"status": "idle"}
	}
	c.JSON(http.StatusOK, citation)
}

func citationCountWork(job *jobs.Job) {
	userID := job.UserID()

	disableOC, _, _, disableOA, prefErr := db.GetIntegrationPrefs(userID)
	if prefErr != nil {
		logging.Errorf("[citation-job] failed to load integration prefs for %s: %v", logsafe.User(userID), prefErr)
	}
	if disableOC && disableOA {
		logging.Infof("[citation-job] skipped: user %s has disabled both OpenCitations and OpenAlex", logsafe.User(userID))
		job.Complete("skipped")
		return
	}
	useOC, useOA := !disableOC, !disableOA

	docs, err := db.ListDocumentsWithDOIByUserID(userID)
	if err != nil {
		logging.Errorf("[citation-job] failed to list documents for user %s: %v", logsafe.User(userID), err)
		job.FailWithStatus("error", err)
		return
	}

	total := len(docs)
	logging.Infof("[citation-job] starting for user %s: %d documents with DOI", logsafe.User(userID), total)

	if total == 0 {
		job.Complete("done")
		return
	}

	steps := 0
	totalSteps := total * 2
	job.SetProgress(0, totalSteps, "Starting")

	for _, doc := range docs {
		// Tag the context so every upstream request this document costs is
		// logged with its exact URL, attributed to this job and paper.
		tagged := reqlog.WithTag(context.Background(),
			fmt.Sprintf("citation-job user=%s doc=%s doi=%s", logsafe.User(userID), doc.ID, doc.DOI))

		job.SetProgress(steps, totalSteps, "Fetching citation counts")
		ctx, cancel := context.WithTimeout(tagged, 30*time.Second)
		count, err := FetchCitationCount(ctx, doc.DOI, useOC, useOA)
		cancel()
		steps++
		if err != nil {
			logging.Ctx(ctx).Errorf("[citation-job] failed to get count for doi %s (doc %s): %v", doc.DOI, doc.ID, err)
			steps++
			job.SetProgress(steps, totalSteps, "")
			continue
		}
		if err := db.SetDocumentCitationCount(doc.ID, count); err != nil {
			logging.Ctx(ctx).Errorf("[citation-job] failed to store count for doc %s: %v", doc.ID, err)
		}

		job.SetProgress(steps, totalSteps, "Fetching citing papers")
		cctx, ccancel := context.WithTimeout(tagged, 90*time.Second)
		papers := FetchCitingPapers(cctx, doc.DOI, useOC, useOA)
		ccancel()
		steps++
		if len(papers) > 0 {
			if err := db.UpsertCitingPapers(doc.ID, papers); err != nil {
				logging.Ctx(ctx).Errorf("[citation-job] failed to cache citing papers for doc %s: %v", doc.ID, err)
			}
		}
		job.SetProgress(steps, totalSteps, "")
	}

	job.Complete("done")
	logging.Infof("[citation-job] completed for user %s: %d documents processed", logsafe.User(userID), total)
}

const citingPapersBackfillJobType = "citing-papers-backfill"

// maxBackfillDocs caps how many documents a single backfill pass processes, so
// one discovery-page visit cannot fan out into thousands of upstream API calls.
// Repeated visits continue filling any remaining gaps.
const maxBackfillDocs = 100

// StartCitingPapersBackfill launches a background job that fills in citing
// papers for accessible documents (owned or shared) that have none cached yet.
// Returns an error when a backfill is already running for the user — the jobs
// registry enforces one per user+type.
func StartCitingPapersBackfill(userID string) error {
	job, err := jobs.R.Start(citingPapersBackfillJobType, userID, nil)
	if err != nil {
		return err
	}
	// This job fires on every discovery-page visit; keep only a little history
	// in memory so frequent visits don't accumulate stale snapshots.
	jobs.R.Prune(citingPapersBackfillJobType, 20)
	logging.Go("user.citingPapersBackfillWork", func() { citingPapersBackfillWork(job) })
	return nil
}

// citingPapersBackfillWork populates the citing_papers cache for accessible
// documents that have a DOI but no citing papers yet, merging both citation
// sources. Unlike the citation-count job it never touches
// citation_count_fetched_at — it only fills the discovery-feeding cache, so it
// works for shared-collection documents a collaborator does not own.
func citingPapersBackfillWork(job *jobs.Job) {
	userID := job.UserID()

	disableOC, _, _, disableOA, prefErr := db.GetIntegrationPrefs(userID)
	if prefErr != nil {
		logging.Errorf("[citing-backfill] failed to load integration prefs for %s: %v", logsafe.User(userID), prefErr)
	}
	if disableOC && disableOA {
		job.Complete("skipped")
		return
	}
	useOC, useOA := !disableOC, !disableOA

	docs, err := db.ListAccessibleDocsWithoutCitingPapers(userID, maxBackfillDocs)
	if err != nil {
		logging.Errorf("[citing-backfill] failed to list documents for %s: %v", logsafe.User(userID), err)
		job.FailWithStatus("error", err)
		return
	}
	// No early return when every document already has citing papers: that is
	// the steady state of an established library, and the title and impact
	// heals below are exactly what it still needs.
	total := len(docs)
	if total > 0 {
		logging.Infof("[citing-backfill] starting for user %s: %d documents", logsafe.User(userID), total)
	}

	filled := 0
	for i, doc := range docs {
		job.SetProgress(i, total, "Looking for citing papers")
		tagged := reqlog.WithTag(context.Background(),
			fmt.Sprintf("citing-backfill user=%s doc=%s doi=%s", logsafe.User(userID), doc.ID, doc.DOI))
		ctx, cancel := context.WithTimeout(tagged, 90*time.Second)
		papers := FetchCitingPapers(ctx, doc.DOI, useOC, useOA)
		cancel()
		if len(papers) > 0 {
			if err := db.UpsertCitingPapers(doc.ID, papers); err != nil {
				logging.Ctx(ctx).Errorf("[citing-backfill] failed to cache citing papers for doc %s: %v", doc.ID, err)
			} else {
				filled++
			}
		}
	}

	// Repair cached rows without a title (written by an older version, or from
	// OpenCitations records OpenAlex has since gained). Only OpenAlex carries
	// the metadata, so skip when opted out.
	if useOA {
		if titled := healMissingCitingTitles(userID); titled > 0 {
			job.SetExtra("titles_healed", titled)
		}
		// Citation counts for rows cached before counts were stored, and for
		// counts older than the refresh interval. Discovery ranks on them.
		if counted := healCitingImpact(userID); counted > 0 {
			job.SetExtra("counts_refreshed", counted)
		}
	}

	job.SetExtra("docs_filled", filled)
	job.Complete("done")
	logging.Infof("[citing-backfill] completed for user %s: %d/%d documents filled", logsafe.User(userID), filled, total)

	// New citation data is new candidates, which is the other way a collection
	// crosses the bar for its first ranking. Checking now spares the reader the
	// wait for the next sweep.
	if filled > 0 {
		EnqueueDiscoveryRankingForUser(userID)
	}
}

// maxTitleHealPerRun caps how many missing-title DOIs a single backfill pass
// resolves from OpenAlex, keeping the healing work bounded per discovery visit.
const maxTitleHealPerRun = 200

// healMissingCitingTitles resolves titles for the user's cached citing papers
// that have none, looking the DOIs up in OpenAlex in one batched pass and
// writing the results back. DOIs OpenAlex cannot resolve are stamped as
// attempted so they wait out the retry interval. Returns the number of DOIs
// that gained a title.
func healMissingCitingTitles(userID string) int {
	dois, err := db.ListCitingDOIsMissingTitle(userID, maxTitleHealPerRun)
	if err != nil {
		logging.Errorf("[citing-backfill] failed to list untitled citing papers for %s: %v", logsafe.User(userID), err)
		return 0
	}
	if len(dois) == 0 {
		return 0
	}

	tagged := reqlog.WithTag(context.Background(), fmt.Sprintf("citing-backfill user=%s title-heal", logsafe.User(userID)))
	ctx, cancel := context.WithTimeout(tagged, 90*time.Second)
	defer cancel()
	enriched, err := openalex.DefaultClient.EnrichByDOIs(ctx, dois)
	if err != nil {
		logging.Ctx(ctx).Errorf("[citing-backfill] openalex title lookup failed for %s (%d DOIs): %v", logsafe.User(userID), len(dois), err)
		return 0
	}

	titled := 0
	for _, doi := range dois {
		w, ok := enriched[strings.ToLower(strings.TrimSpace(doi))]
		if !ok || w.Title == "" {
			continue
		}
		if err := db.FillCitingPaperTitle(doi, w.Title, w.Authors, w.PubYear, w.Venue); err != nil {
			logging.Ctx(ctx).Errorf("[citing-backfill] failed to write title for %s: %v", doi, err)
			continue
		}
		titled++
	}

	// Stamp every attempted DOI (rows still untitled) so unresolved DOIs are not
	// re-queried until the retry interval elapses.
	if err := db.MarkCitingTitleAttempted(dois); err != nil {
		logging.Ctx(ctx).Errorf("[citing-backfill] failed to stamp title attempts for %s: %v", logsafe.User(userID), err)
	}
	logging.Ctx(ctx).Infof("[citing-backfill] title heal for user %s: %d/%d DOIs titled", logsafe.User(userID), titled, len(dois))
	return titled
}

// citingPapersBackfillHandler kicks off a background pass that fills citing
// papers for accessible documents lacking them. A backfill already in flight is
// reported as a no-op success so the frontend can simply poll for completion.
func citingPapersBackfillHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if err := StartCitingPapersBackfill(user.Email); err != nil {
		c.JSON(http.StatusOK, gin.H{"status": "already running"})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"status": "backfill started"})
}

// citingPapersBackfillJobStatusHandler returns the latest backfill job snapshot
// for the current user, or an idle marker when none has run.
func citingPapersBackfillJobStatusHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	snap := jobs.R.Get(citingPapersBackfillJobType, user.Email)
	if snap == nil {
		c.JSON(http.StatusOK, gin.H{"status": "idle"})
		return
	}
	c.JSON(http.StatusOK, snap)
}

// FetchCitingPapers returns the papers that cite doi, merged from every enabled
// source. It is the convenience wrapper the bulk jobs use; see
// FetchCitingPapersDetailed for the per-source breakdown the refetch UI needs.
func FetchCitingPapers(ctx context.Context, doi string, useOC, useOA bool) []db.CitingPaper {
	return FetchCitingPapersDetailed(ctx, doi, useOC, useOA).Papers
}

// FetchCitingPapersDetailed queries OpenCitations and OpenAlex concurrently for
// the papers that cite doi and merges their results, deduplicating on DOI and
// filling each row's gaps from whichever source knows more.
//
// Neither index subsumes the other: OpenCitations covers established literature
// broadly, while OpenAlex is often the only one that knows about recent or
// niche-venue citers. Querying only one (or treating one as authoritative)
// leaves whole citers out of the discovery feed, so both are always asked and
// the union is what gets cached. Either source is skipped when the user has
// opted out of it. Rate limits and circuit breakers are enforced by the shared
// DefaultClients, so this is safe to call in a tight loop.
func FetchCitingPapersDetailed(ctx context.Context, doi string, useOC, useOA bool) CitingPapersResult {
	var res CitingPapersResult

	var (
		mu       sync.Mutex
		ocPapers []db.CitingPaper
		oaPapers []db.CitingPaper
		wg       sync.WaitGroup
	)

	if useOC {
		res.OpenCitations.Queried = true
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "user.FetchCitingPapersDetailed")
			defer wg.Done()
			papers, ok := openCitationsCitingPapers(ctx, doi)
			mu.Lock()
			defer mu.Unlock()
			if !ok {
				res.OpenCitations.Err = errors.New("opencitations citing papers request failed")
				return
			}
			ocPapers = papers
			res.OpenCitations.Count = len(papers)
		}()
	}

	if useOA {
		res.OpenAlex.Queried = true
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "user.FetchCitingPapersDetailed")
			defer wg.Done()
			papers, err := openAlexCitingPapers(ctx, doi)
			mu.Lock()
			defer mu.Unlock()
			// A mid-paging failure still yields the pages that did arrive.
			oaPapers = papers
			res.OpenAlex.Count = len(papers)
			if err != nil {
				res.OpenAlex.Err = err
			}
		}()
	}

	wg.Wait()

	res.Papers = mergeCitingPapers(ocPapers, oaPapers)

	// Rows that arrived without a title — OpenCitations indexes citation edges
	// but often not the paper behind them, and a citer absent from OpenAlex's
	// cites listing is not necessarily absent from OpenAlex — get one batched
	// lookup, so the discovery feed does not show "Untitled paper".
	if useOA && len(res.Papers) > 0 {
		backfillCitingTitlesFromOpenAlex(ctx, res.Papers)
	}
	return res
}

// mergeCitingPapers unions two citing-paper lists, deduplicating on the
// lower-cased DOI and preserving first-seen order (OpenCitations first, then the
// citers only OpenAlex knows). Where both sources describe the same paper, any
// field the first is missing is filled from the second. The merged list is
// capped at maxMergedCitingPapers.
func mergeCitingPapers(lists ...[]db.CitingPaper) []db.CitingPaper {
	merged := make([]db.CitingPaper, 0, maxMergedCitingPapers)
	index := make(map[string]int)
	for _, list := range lists {
		for _, p := range list {
			key := strings.ToLower(strings.TrimSpace(p.CitingDOI))
			if key == "" {
				continue
			}
			if i, ok := index[key]; ok {
				fillCitingGaps(&merged[i], p)
				continue
			}
			if len(merged) >= maxMergedCitingPapers {
				continue
			}
			index[key] = len(merged)
			merged = append(merged, p)
		}
	}
	if len(merged) == 0 {
		return nil
	}
	return merged
}

// fillCitingGaps copies the bibliographic fields src has and dst lacks. Neither
// source is authoritative, so nothing already present is overwritten.
func fillCitingGaps(dst *db.CitingPaper, src db.CitingPaper) {
	if dst.Title == "" {
		dst.Title = src.Title
	}
	if dst.Authors == "" {
		dst.Authors = src.Authors
	}
	if dst.PubYear == "" {
		dst.PubYear = src.PubYear
	}
	if dst.Venue == "" {
		dst.Venue = src.Venue
	}
	if dst.CitedByCount == nil && src.CitedByCount != nil {
		n := *src.CitedByCount
		dst.CitedByCount = &n
	}
	if dst.VenueType == "" {
		dst.VenueType = src.VenueType
	}
}

// maxImpactHealPerRun caps how many citing DOIs one backfill pass looks up
// citation counts for. At 50 DOIs per OpenAlex request that is at most 10
// requests per discovery visit; a large backlog drains across visits.
const maxImpactHealPerRun = 500

// healCitingImpact fills in (or refreshes) the global citation count and venue
// type of the user's cached citing papers, never-looked-up DOIs first. DOIs
// OpenAlex does not know are stamped as attempted so they wait out the refresh
// interval. Returns the number of DOIs that received a count.
func healCitingImpact(userID string) int {
	dois, err := db.ListCitingDOIsNeedingCounts(userID, maxImpactHealPerRun)
	if err != nil {
		logging.Errorf("[citing-backfill] failed to list citing papers needing counts for %s: %v", logsafe.User(userID), err)
		return 0
	}
	if len(dois) == 0 {
		return 0
	}

	tagged := reqlog.WithTag(context.Background(), fmt.Sprintf("citing-backfill user=%s impact-heal", logsafe.User(userID)))
	ctx, cancel := context.WithTimeout(tagged, 90*time.Second)
	defer cancel()
	impact, err := openalex.DefaultClient.ImpactByDOIs(ctx, dois)
	if err != nil {
		// Keep what arrived, but stamp nothing as attempted: an outage should
		// not push every remaining DOI out by a month.
		logging.Ctx(ctx).Errorf("[citing-backfill] openalex impact lookup failed for %s (%d DOIs, %d answered): %v", logsafe.User(userID), len(dois), len(impact), err)
		dois = nil
	}

	found := make(map[string]db.CitingImpact, len(impact))
	for doi, imp := range impact {
		found[doi] = db.CitingImpact{CitedByCount: imp.CitedByCount, VenueType: imp.VenueType}
	}
	if err := db.FillCitingPaperImpact(found, dois); err != nil {
		logging.Ctx(ctx).Errorf("[citing-backfill] failed to write citation counts for %s: %v", logsafe.User(userID), err)
		return 0
	}
	return len(found)
}

// backfillCitingTitlesFromOpenAlex fills in the bibliographic fields of any
// citing papers that arrived without a title (typically from OpenCitations,
// which indexes citation edges but often lacks paper metadata). It looks the
// missing DOIs up in OpenAlex in a single batched call and mutates papers in
// place. Papers already carrying a title, and those with no DOI to look up, are
// left untouched; an OpenAlex miss simply leaves the row as-is.
//
// The same lookup also supplies each paper's global citation count and venue
// type, so rows that arrived titled but without a count (OpenCitations-only
// citers) ride along in the batch: one request per 50 such DOIs.
func backfillCitingTitlesFromOpenAlex(ctx context.Context, papers []db.CitingPaper) {
	missing := make([]string, 0)
	for _, p := range papers {
		if strings.TrimSpace(p.CitingDOI) == "" {
			continue
		}
		if strings.TrimSpace(p.Title) == "" || p.CitedByCount == nil {
			missing = append(missing, p.CitingDOI)
		}
	}
	if len(missing) == 0 {
		return
	}
	enriched, err := openalex.DefaultClient.EnrichByDOIs(ctx, missing)
	if err != nil {
		logging.Ctx(ctx).Errorf("[citing-papers] openalex title backfill failed for %d DOIs: %v", len(missing), err)
		return
	}
	for i := range papers {
		w, ok := enriched[strings.ToLower(strings.TrimSpace(papers[i].CitingDOI))]
		if !ok {
			continue
		}
		if papers[i].CitedByCount == nil {
			n := w.CitedByCount
			papers[i].CitedByCount = &n
		}
		if papers[i].VenueType == "" {
			papers[i].VenueType = w.VenueType
		}
		if strings.TrimSpace(papers[i].Title) != "" || w.Title == "" {
			continue
		}
		papers[i].Title = w.Title
		if papers[i].Authors == "" {
			papers[i].Authors = w.Authors
		}
		if papers[i].PubYear == "" {
			papers[i].PubYear = w.PubYear
		}
		if papers[i].Venue == "" {
			papers[i].Venue = w.Venue
		}
	}
}

// openCitationsCitingPapers fetches the citing DOIs for doi from OpenCitations
// and enriches them with bibliographic metadata. The returned ok is true when
// OpenCitations answered the request (HTTP success), even if the paper has no
// citing records — an empty result is then an authoritative "0 citing papers",
// not a failure. ok is false only when the request errored, so callers can tell
// "no citations" apart from "couldn't reach OpenCitations".
func openCitationsCitingPapers(ctx context.Context, doi string) (papers []db.CitingPaper, ok bool) {
	citingDOIs, err := opencitations.DefaultClient.GetCitingDOIs(ctx, doi)
	if err != nil {
		logging.Ctx(ctx).Errorf("[citing-papers] opencitations citing DOIs failed for doi %s: %v", doi, err)
		return nil, false
	}
	if len(citingDOIs) == 0 {
		return nil, true
	}
	if len(citingDOIs) > maxCitingPapers {
		citingDOIs = citingDOIs[:maxCitingPapers]
	}
	metaByDOI, err := opencitations.DefaultClient.GetPaperMetadataBatch(ctx, citingDOIs)
	if err != nil {
		logging.Ctx(ctx).Errorf("[citing-papers] opencitations metadata batch failed for doi %s: %v", doi, err)
	}
	return buildCitingPapers(citingDOIs, metaByDOI), true
}

// openAlexCitingPapers fetches the citing works for doi from OpenAlex and maps
// them to citing-paper rows. OpenAlex returns each citer's metadata inline, so
// no separate metadata lookup is needed. Whatever arrived before a mid-paging
// failure is returned alongside the error; the caller merges it with the other
// source rather than discarding it.
func openAlexCitingPapers(ctx context.Context, doi string) ([]db.CitingPaper, error) {
	works, err := openalex.DefaultClient.GetCitingWorks(ctx, doi, maxCitingPapers)
	if err != nil {
		logging.Ctx(ctx).Errorf("[citing-papers] openalex citing works failed for doi %s (%d partial): %v", doi, len(works), err)
	}
	papers := make([]db.CitingPaper, 0, len(works))
	for _, w := range works {
		p := db.CitingPaper{
			CitingDOI: w.DOI,
			Title:     w.Title,
			Authors:   w.Authors,
			PubYear:   w.PubYear,
			Venue:     w.Venue,
			VenueType: w.VenueType,
		}
		// The count arrives on the same page as the rest of the record, so
		// an OpenAlex-sourced citer costs no extra request to rank by impact.
		if w.HasCitedBy {
			n := w.CitedByCount
			p.CitedByCount = &n
		}
		papers = append(papers, p)
	}
	return papers, err
}

// FetchCitationCount returns the best available global citation count for doi.
// An error is returned only when every enabled source failed.
func FetchCitationCount(ctx context.Context, doi string, useOC, useOA bool) (int, error) {
	res := FetchCitationCountDetailed(ctx, doi, useOC, useOA)
	if !res.anySourceAnswered() {
		return 0, res.firstErr()
	}
	return res.Best, nil
}

// FetchCitationCountDetailed asks every enabled source for doi's global citation
// count and keeps the larger answer, reporting what each source said.
//
// The two indexes disagree routinely — they cover different corpora — and
// neither is a superset of the other, so taking the maximum is the closest
// available estimate of the true count. A source that answers 0 is recorded as
// having answered: 0 is a real count for an uncited paper, and the merge only
// lets it lose to a larger number, never to a failure. Rate limits and circuit
// breakers are enforced by the shared DefaultClients, so this is safe to call in
// a tight loop.
func FetchCitationCountDetailed(ctx context.Context, doi string, useOC, useOA bool) CitationCountResult {
	var res CitationCountResult
	var mu sync.Mutex
	var wg sync.WaitGroup

	if useOC {
		res.OpenCitations.Queried = true
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "user.FetchCitationCountDetailed")
			defer wg.Done()
			count, err := opencitations.DefaultClient.GetCitationCount(ctx, doi)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				res.OpenCitations.Err = err
				logging.Ctx(ctx).Errorf("[citation-count] opencitations count failed for doi %s: %v", doi, err)
				return
			}
			res.OpenCitations.Count = count
		}()
	}

	if useOA {
		res.OpenAlex.Queried = true
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "user.FetchCitationCountDetailed")
			defer wg.Done()
			count, err := openalex.DefaultClient.GetCitationCount(ctx, doi)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				res.OpenAlex.Err = err
				logging.Ctx(ctx).Errorf("[citation-count] openalex count failed for doi %s: %v", doi, err)
				return
			}
			res.OpenAlex.Count = count
		}()
	}

	wg.Wait()

	if res.OpenCitations.Err == nil && res.OpenCitations.Count > res.Best {
		res.Best = res.OpenCitations.Count
	}
	if res.OpenAlex.Err == nil && res.OpenAlex.Count > res.Best {
		res.Best = res.OpenAlex.Count
	}
	return res
}

// buildCitingPapers maps a list of citing DOIs to CitingPaper rows, attaching
// metadata from metaByDOI (keyed by lower-cased DOI) when available. DOIs with
// no metadata are still recorded so the citing DOI remains visible.
func buildCitingPapers(citingDOIs []string, metaByDOI map[string]*opencitations.PaperMetadata) []db.CitingPaper {
	papers := make([]db.CitingPaper, 0, len(citingDOIs))
	for _, doi := range citingDOIs {
		p := db.CitingPaper{CitingDOI: doi}
		if meta := metaByDOI[strings.ToLower(doi)]; meta != nil {
			p.Title = meta.Title
			p.Authors = meta.Authors
			p.PubYear = meta.PubYear
			p.Venue = meta.Venue
		}
		papers = append(papers, p)
	}
	return papers
}

// documentCitedByHandler returns the list of papers that cite the requested
// document: the cached citing_papers rows, or else a live fetch from the
// enabled citation sources, which is cached before it is returned.
func documentCitedByHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	docID := c.Param("id")

	// Access check (owner or shared-collection member).
	if access := checkDocAccess(user.Email, docID); access == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	// Only the DOI is needed here; GetDocument would load the whole record.
	doc, err := db.GetDocumentHeader(docID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	cached, err := db.GetCitingPapersByDocID(docID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[cited-by] db lookup failed for doc %s: %v", docID, err)
	}
	if len(cached) > 0 {
		c.JSON(http.StatusOK, cached)
		return
	}

	// No cached data — fall back to an empty list when there is no DOI.
	if doc.DOI == "" {
		c.JSON(http.StatusOK, []db.CitingPaper{})
		return
	}

	// A paper nobody cites caches no rows. When the sources were asked about
	// this DOI recently, that empty answer stands rather than keeping the pane
	// waiting on two upstream APIs on every open.
	if fresh, err := db.CitedByCheckedSince(docID, doc.DOI, time.Now().Add(-citedByEmptyTTL)); err == nil && fresh {
		c.JSON(http.StatusOK, []db.CitingPaper{})
		return
	}

	// Respect the user's opt-outs. With both citing-paper sources disabled
	// there is nothing left to query.
	disableOC, _, _, disableOA, _ := db.GetIntegrationPrefs(user.Email)
	if disableOC && disableOA {
		c.JSON(http.StatusOK, []db.CitingPaper{})
		return
	}

	// Fetch live from both sources and merge. The tag logs every upstream
	// request this refresh makes with its exact URL.
	tagged := reqlog.WithTag(context.Background(), fmt.Sprintf("cited-by-refresh user=%s doc=%s doi=%s", logsafe.User(user.Email), docID, doc.DOI))
	ctx, cancel := context.WithTimeout(tagged, 90*time.Second)
	defer cancel()

	res := FetchCitingPapersDetailed(ctx, doc.DOI, !disableOC, !disableOA)
	papers := res.Papers
	if papers == nil {
		papers = []db.CitingPaper{}
	}

	if len(papers) > 0 {
		if err := db.UpsertCitingPapers(docID, papers); err != nil {
			logging.Ctx(ctx).Errorf("[cited-by] failed to cache citing papers for doc %s: %v", docID, err)
		}
	}
	// Only an answer counts as a check: an outage must not be remembered as
	// "no citing papers".
	if res.anySourceAnswered() {
		if err := db.MarkCitedByChecked(docID, doc.DOI); err != nil {
			logging.Ctx(ctx).Errorf("[cited-by] failed to record the check for doc %s: %v", docID, err)
		}
	}

	c.JSON(http.StatusOK, papers)
}

// citedByEmptyTTL is how long an empty cited-by answer is served from the
// database before the sources are asked again. A paper that gets cited
// meanwhile shows up as soon as anything caches its list (the admin metadata
// backfill, a manual refetch), since cached rows are served before this check.
const citedByEmptyTTL = 7 * 24 * time.Hour

// documentCitationTrendsHandler returns per-year citation counts for a document.
func documentCitationTrendsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	docID := c.Param("id")

	if access := checkDocAccess(user.Email, docID); access == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	trends, err := db.GetCitationsByYear(docID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[citation-trends] error for doc %s: %v", docID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get citation trends"})
		return
	}
	if trends == nil {
		trends = []db.CitationsByYear{}
	}
	c.JSON(http.StatusOK, trends)
}

// citationTrendsBulkHandler returns per-year citation counts for all of the
// authenticated user's documents in a single response.
func citationTrendsBulkHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	trends, err := db.GetCitationTrendsByUserID(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[citation-trends-bulk] error for user %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get citation trends"})
		return
	}
	if trends == nil {
		trends = map[string][]db.CitationsByYear{}
	}
	c.JSON(http.StatusOK, trends)
}

// respondNotImportable answers an import the server will not fetch itself.
// A licence that does not allow it is 403 with code "license_restricted", the
// licence, and the page the reader can get the paper from, so the client can
// send the reader there.
//
// When the licence cannot be checked right now (the source is down or busy),
// the answer is 503 with code "license_unchecked" and, where the link names
// one, the paper's DOI: the reader can still add it as a reference without
// its PDF, or upload a PDF they have, instead of only waiting to try again.
func respondNotImportable(c *gin.Context, link string, err error) {
	var restricted *oafetch.RestrictedError
	switch {
	case errors.As(err, &restricted):
		c.JSON(http.StatusForbidden, gin.H{
			"error":         restrictedMessage(restricted.License),
			"code":          "license_restricted",
			"license":       restricted.License.ID,
			"license_label": restricted.License.Label(),
			"landing_url":   restricted.LandingURL,
		})
	case errors.Is(err, oafetch.ErrLicenseLookup), errors.Is(err, oafetch.ErrBusy):
		_ = c.Error(err)
		c.Header("Retry-After", "10")
		resp := gin.H{
			"error": "Couldn't check this paper's license right now, so its PDF can't be fetched yet. Please try again in a moment.",
			"code":  "license_unchecked",
		}
		if doi := linkDOI(link); doi != "" {
			resp["doi"] = doi
		}
		c.JSON(http.StatusServiceUnavailable, resp)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": msgHostUnsupported})
	}
}

// restrictedMessage says why the server won't fetch a paper itself, and how
// the reader can bring it in.
func restrictedMessage(lic oafetch.License) string {
	why := "This paper has no open license, so Amberglow can't download it for you."
	if label := lic.Label(); label != "" {
		why = "This paper's license (" + label + ") doesn't let Amberglow download it for you."
	}
	return why + " Open it and save it with the browser extension, or download it and upload the file."
}

// resolveUnpaywallHandler resolves a DOI's open-access copy (oafetch.Resolve:
// arXiv DOIs straight to arXiv, anything else through Unpaywall) and returns
// the best PDF URL, preferring one the import button can actually fetch.
// Keeping the call server-side keeps the contact email out of frontend bundles.
func resolveUnpaywallHandler(c *gin.Context) {
	doi := c.Query("doi")
	if doi == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Enter a DOI to look up."})
		return
	}
	requester := ""
	if u := middleware.GetUser(c); u != nil {
		requester = u.Email
	}
	// A DOI the library already holds needs no lookup at all.
	if requester != "" {
		if m, err := localDuplicate(requester, "", doi, "", ""); err != nil {
			logging.Ctx(c.Request.Context()).Warnf("[resolve-unpaywall] duplicate check: %v", err)
		} else if m != nil {
			c.JSON(http.StatusOK, gin.H{
				"is_duplicate": true,
				"duplicate_of": m.FileName,
				"document_id":  m.DocumentID,
			})
			return
		}
	}
	fetchCtx := oafetch.ForRequester(c.Request.Context(), requester)
	loc, err := resolveOA(fetchCtx, doi)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusBadGateway, gin.H{"error": msgDOILookupFailed})
		return
	}
	// server_import says whether import-from-url will fetch pdf_url: it must
	// be on an import host and carry a permissive licence. When it is false
	// the client sends the reader to landing_url, to save the paper with the
	// browser extension or download it themselves.
	resp := gin.H{
		"is_oa":         loc.IsOA,
		"pdf_url":       loc.PDFURL,
		"landing_url":   loc.LandingURL,
		"server_import": false,
		"license":       oafetch.NormalizeLicense(loc.License),
	}
	if loc.PDFURL != nil {
		lic, err := checkImportable(fetchCtx, *loc.PDFURL)
		if lic.Source != "" {
			resp["license"] = lic.ID
		}
		resp["server_import"] = err == nil
		// Not a licence that forbids it: one that could not be read just now.
		resp["license_unchecked"] = errors.Is(err, oafetch.ErrLicenseLookup) || errors.Is(err, oafetch.ErrBusy)
	}
	resp["license_label"] = oafetch.LicenseLabel(resp["license"].(string))
	c.JSON(http.StatusOK, resp)
}

// openAccessHTTPClient is a dedicated HTTP client for open-access imports.
// oafetch.ImportHostAllowed is the narrower policy for what a user may ask
// this endpoint to fetch, and redirects are held to it too; netegress, the
// broader process-wide egress allowlist, checks every hop as well and rejects
// targets that resolve to private or link-local addresses.
var openAccessHTTPClient = oafetch.ImportClient(60 * time.Second)

// importFromURLHandler downloads an open-access PDF and enqueues it for processing.
func importFromURLHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	var body struct {
		URL         string `json:"url"         binding:"required"`
		Description string `json:"description"`
		Authors     string `json:"authors"`
		Year        string `json:"year"`
		Venue       string `json:"venue"`
		// Collection files the paper on arrival. Discovery sends the
		// collection whose feed the recommendation came from: a paper found
		// because it cites the reader's robotics shelf belongs on that shelf,
		// and asking them to go and file it afterwards is the step this saves.
		// Empty means unfiled, as it does everywhere else.
		Collection string `json:"collection"`
		// CollectionMode "auto" with no Collection asks the import worker to
		// choose one of the reader's collections (autofile).
		CollectionMode string `json:"collection_mode"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusBadRequest, gin.H{"error": msgBadRequest})
		return
	}

	parsed, err := url.ParseRequestURI(body.URL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		c.JSON(http.StatusBadRequest, gin.H{"error": msgBadLink})
		return
	}
	if !oafetch.ImportHostAllowed(parsed.Host) {
		c.JSON(http.StatusBadRequest, gin.H{"error": msgHostUnsupported})
		return
	}

	// The server only fetches a copy whose licence lets anyone redistribute
	// it. Anything else is the reader's to bring in: saved with the browser
	// extension from the paper's page, or as a file they downloaded.
	// The hosts' budgets are shared between accounts (oafetch.ForRequester).
	// A paper the library already has is said so first, from the library
	// alone: before the licence lookup and the download, which can be slow
	// or down, and which there is no point in making for it.
	if m, err := localDuplicate(user.Email, body.URL, "", body.Description, body.Authors); err != nil {
		logging.Ctx(c.Request.Context()).Warnf("[import-from-url] duplicate check: %v", err)
	} else if m != nil {
		c.JSON(http.StatusOK, gin.H{
			"is_duplicate": true,
			"duplicate_of": m.FileName,
			"document_id":  m.DocumentID,
		})
		return
	}

	fetchCtx := oafetch.ForRequester(c.Request.Context(), user.Email)
	if _, err := checkImportable(fetchCtx, body.URL); err != nil {
		respondNotImportable(c, body.URL, err)
		return
	}

	// A library with no room left is told so before the fetch: downloading a
	// paper only to throw it away wastes the reader's time and the source's
	// bandwidth. The real size is checked again once it has landed.
	if !enforceStorageQuota(c, user.Email, 0, 1) {
		return
	}

	// Download the PDF (up to 200 MB, 60 s).
	dlCtx, dlCancel := context.WithTimeout(fetchCtx, 60*time.Second)
	defer dlCancel()

	// Paced per host and retried on 429/503, in step with the batch
	// importers' downloads from the same host.
	resp, err := oafetch.Get(dlCtx, openAccessHTTPClient, body.URL, nil)
	if err != nil {
		logging.Ctx(dlCtx).Errorf("[import-from-url] download error for %s: %v", logsafe.URL(body.URL), err)
		if errors.Is(err, oafetch.ErrBusy) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": msgHostBusy})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"error": msgDownloadFailed})
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		logging.Ctx(dlCtx).Warnf("[import-from-url] %s returned %s", logsafe.URL(body.URL), resp.Status)
		c.JSON(http.StatusBadGateway, gin.H{"error": msgDownloadFailed})
		return
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(ct, "pdf") && !strings.Contains(ct, "octet-stream") {
		logging.Ctx(dlCtx).Infof("[import-from-url] %s is not a PDF (content-type %q)", logsafe.URL(body.URL), ct)
		c.JSON(http.StatusBadRequest, gin.H{"error": msgLinkNotPDF})
		return
	}

	uploadDir := filepath.Join(os.TempDir(), "techno-rag-uploads")
	if err := staging.EnsureDir(uploadDir); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgImportFailed})
		return
	}

	token := uuid.New().String()
	tmpPath := filepath.Join(uploadDir, token+".pdf")

	// Stream the download into the temp file while computing the SHA256
	// content hash in one pass — we never hold the full PDF in memory.
	out, err := os.Create(tmpPath)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgImportFailed})
		return
	}
	hasher := sha256.New()
	downloadedBytes, err := io.Copy(io.MultiWriter(out, hasher), io.LimitReader(resp.Body, maxUploadBytes))
	if err != nil {
		out.Close()
		os.Remove(tmpPath)
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgDownloadFailed})
		return
	}
	if err := out.Close(); err != nil {
		os.Remove(tmpPath)
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgImportFailed})
		return
	}
	contentHash := hex.EncodeToString(hasher.Sum(nil))

	// Now the size is known, so the limit can be applied to it properly, and
	// the room set aside until the job takes it over: parallel imports
	// cannot all fit into it.
	reservation, releaseReservation, ok := reserveIngest(c, user.Email, downloadedBytes, 1)
	if !ok {
		os.Remove(tmpPath)
		return
	}

	isDuplicate := false
	duplicateOf := ""
	if existing, err := db.FindDocumentByHashAndUser(contentHash, user.Email); err == nil && existing != nil {
		isDuplicate = true
		duplicateOf = existing.FileName
	}

	// Derive a filename from the URL path.
	fileName := filepath.Base(parsed.Path)
	if !strings.HasSuffix(strings.ToLower(fileName), ".pdf") {
		fileName += ".pdf"
	}

	// Page count and first page come from the ingestion worker, which runs
	// the parsers. When it cannot be reached the import still goes ahead:
	// the worker counts the pages, and the metadata stays as supplied.
	inspected, inspectErr := pdfinspect.Inspect(c.Request.Context(), tmpPath, rag.InferencePages, pdfinspect.WithLastPage(), pdfinspect.ForAccount(user.Email))
	if inspectErr != nil {
		logging.Ctx(dlCtx).Warnf("[import-from-url] inspect PDF: %v", inspectErr)
	}

	// Use caller-supplied metadata or infer it from the leading pages, which
	// also say what kind of work this is. Without a read here the worker
	// makes one.
	description := body.Description
	authors := body.Authors
	var inferred rag.InferredMetadata
	var inferErr error
	var hasText, inferredHere bool
	if description == "" && inspectErr == nil && inspected.TextErr() == nil {
		// Charged to the importer, like /extract-metadata: their allowance
		// bounds the call, and a refusal leaves the inference to the worker.
		usageCtx := aiusage.WithAttribution(c.Request.Context(), user.Email, "ingestion_metadata", token)
		inferCtx, inferCancel := context.WithTimeout(
			tracing.WithContentConsent(usageCtx, db.TraceContentConsent(user.Email), user.Email),
			120*time.Second)
		defer inferCancel()
		in := rag.WorkInputFromInspection(inspected.Text, inspected.Info, inspected.LastPage, inspected.PageCount)
		inferred, inferErr = rag.InferWork(inferCtx, in)
		hasText, inferredHere = in.HasText(), true
		if inferErr != nil {
			logging.Ctx(dlCtx).Warnf("[import-from-url] metadata inference: %v", inferErr)
		} else {
			description = inferred.Description
			if authors == "" {
				authors = inferred.Authors
			}
		}
	}

	pageCount := inspected.PageCount
	newDocID := uuid.New().String()
	blobName := ""
	if blob.Enabled() {
		blobName = blob.BlobName(newDocID)
		if err := blob.UploadFromFile(blobName, tmpPath); err != nil {
			logging.Ctx(dlCtx).Warnf("[import-from-url] blob upload failed for doc %s: %v; falling back to file_path", newDocID, err)
			blobName = ""
		}
	}

	// The collection travels as a *name*, not an ID, which puts the ingest on
	// the same path an owned-collection web upload takes: the worker's
	// EnsureCollection creates or reuses a collection of that name owned by
	// this user and syncs collection_id to it. A name that happens to match a
	// collection shared with the reader therefore files the paper on their own
	// shelf rather than into someone else's — imported PDFs stay in the
	// library that fetched them, as an extension save does.
	meta := rag.Metadata{
		DocID:       newDocID,
		FileName:    fileName,
		Description: description,
		Authors:     authors,
		// The caller's year goes into the title search as a tiebreaker, and
		// stands until a DBLP record replaces it.
		PublicationYear: strings.TrimSpace(body.Year),
		UserName:        user.Name,
		UserID:          user.Email,
		PageCount:       pageCount,
		IsResearchPaper: true,
		Collection:      strings.TrimSpace(body.Collection),
		ContentHash:     contentHash,
		BlobName:        blobName,
		AutoCollection:  body.CollectionMode == "auto" && strings.TrimSpace(body.Collection) == "",
		AutoRoute:       "url",
		// Kept so the licence sweep reads the licence of this very copy.
		SourceURL:          body.URL,
		StorageReservation: reservation,
	}
	// A link is most often to a paper, and stays one unless its pages say
	// otherwise: a report or a standard is not looked up in DBLP.
	if inferredHere {
		meta.AdoptInference(inferred, inferErr, hasText)
		if inferErr == nil && meta.Version == "" {
			meta.Version = inferred.Version
		}
	}

	jobID, err := rag.SubmitJob(tmpPath, meta)
	if err != nil {
		releaseReservation()
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgImportFailed})
		return
	}
	logging.Ctx(dlCtx).Infof("[import-from-url] enqueued job %s for %q (doc_id=%s, user=%s, collection=%q)",
		jobID, fileName, newDocID, logsafe.User(user.Email), meta.Collection)
	c.JSON(http.StatusAccepted, gin.H{
		"job_id":       jobID,
		"doc_id":       newDocID,
		"is_duplicate": isDuplicate,
		"duplicate_of": duplicateOf,
		// Echoed so the caller can say where the paper landed rather than
		// leaving the reader to go and look.
		"collection": meta.Collection,
	})
}

// ── Document metadata + tags ──────────────────────────────────

// normalizeWebFields checks and normalises the fields a web page's citation is
// built from, in place, and returns what is wrong with them ("" when nothing
// is). A publication date also sets the year, which is what the library sorts
// and filters by; an empty one clears it.
func normalizeWebFields(body map[string]string) string {
	if v, ok := body["source_url"]; ok {
		u, msg := normalizeWebURL(v)
		if msg != "" {
			return msg
		}
		body["source_url"] = u
	}
	if v, ok := body["access_date"]; ok {
		v = strings.TrimSpace(v)
		d := bibgen.NormalizeAccessDate(v)
		if v != "" && d == "" {
			return "the access date must be a full date, e.g. 2024-03-15"
		}
		body["access_date"] = d
	}
	if v, ok := body["pub_date"]; ok {
		v = strings.TrimSpace(v)
		d := bibgen.ParseDate(v)
		if v != "" && d.Year == 0 {
			return "the publication date needs at least a year, e.g. 2024 or 2024-03-15"
		}
		body["pub_date"] = d.ISO()
		body["pub_year"] = ""
		if d.Year > 0 {
			body["pub_year"] = strconv.Itoa(d.Year)
		}
	}
	return ""
}

// normalizeWebURL accepts a web address as typed ("example.org/page" gets an
// https:// in front) and returns it, or a message saying why it cannot be one.
// Only http and https are kept: anything else would be a link a citation
// cannot print and a reader should not be sent to. An empty one clears it.
func normalizeWebURL(raw string) (string, string) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", ""
	}
	if len(v) > 2048 {
		return "", "that address is too long"
	}
	if !strings.Contains(v, "://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.ContainsAny(v, " \t\n") {
		return "", "enter a web address starting with http:// or https://"
	}
	return u.String(), ""
}

func updateDocumentMetadataHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	doc, err := db.GetDocument(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	if doc.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your document"})
		return
	}

	// The body is a flat map of column → value, plus the one structured field:
	// "creators", the document's full creator list. Both are optional and a
	// request may carry either or both.
	var raw map[string]json.RawMessage
	if err := c.ShouldBindJSON(&raw); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}

	var creators []db.Creator
	sendCreators := false
	if v, ok := raw["creators"]; ok {
		if err := json.Unmarshal(v, &creators); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid creators list"})
			return
		}
		if !db.CreatorsFit(creators) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "the creators list is too long"})
			return
		}
		for _, cr := range creators {
			if cr.Role != "" && !db.ValidCreatorRole(cr.Role) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "unknown creator role " + cr.Role})
				return
			}
		}
		delete(raw, "creators")
		sendCreators = true
	}

	// Facts the owner looked at and kept as they are: their values stay, and
	// they are recorded as the owner's, so no later source replaces them.
	var confirmed []string
	if v, ok := raw["confirm_fields"]; ok {
		if err := json.Unmarshal(v, &confirmed); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "confirm_fields must be a list of field names"})
			return
		}
		for _, f := range confirmed {
			if !db.IsTrackedField(f) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "unknown field " + f})
				return
			}
		}
		delete(raw, "confirm_fields")
	}

	// The citation facts no column holds, as an object of CSL variables.
	var workFields map[string]string
	if v, ok := raw["work_fields"]; ok {
		var in map[string]string
		if err := json.Unmarshal(v, &in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "work_fields must be an object of strings"})
			return
		}
		norm, bad := db.NormalizeWorkFields(in)
		if bad != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "work field " + bad + " is unknown or too long"})
			return
		}
		workFields = norm
		delete(raw, "work_fields")
	}

	body := map[string]string{}
	for k, v := range raw {
		var sv string
		if err := json.Unmarshal(v, &sv); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "field " + k + " must be a string"})
			return
		}
		body[k] = sv
	}
	if k := db.TooLongDocumentField(body); k != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "field " + k + " is too long"})
		return
	}

	// Editing the collection through the metadata form files the paper the
	// same way the move dialog does: the row carries the collection's
	// canonical path rather than the string that was typed, and
	// collection_id — which is what collection-scoped retrieval filters on —
	// is set alongside it, or cleared when the field was emptied. Resolved
	// before the write below so the two go in together.
	collectionEdited := false
	collectionID := ""
	if requested, ok := body["collection"]; ok {
		collectionEdited = true
		var path string
		collectionID, path = resolveCollectionTarget(user.Email, requested)
		body["collection"] = path
	}

	// A hand-set cite key must be safe to write into a .bib file. An empty one
	// clears the key, and the next export assigns a fresh one.
	if v, ok := body["citation_key"]; ok {
		v = strings.TrimSpace(v)
		if v != "" && !bibgen.ValidCitationKey(v) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "a citation key may only contain letters, digits and _ : . + / - (up to 100 characters)"})
			return
		}
		body["citation_key"] = v
	}

	if msg := normalizeWebFields(body); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}

	// The kind of work, set by hand. It is applied on its own (it is not a
	// column UpdateDocumentFields writes) together with what it settles:
	// whether the paper indexes are asked about the entry.
	itemTypeEdited := false
	itemType := ""
	if v, ok := body["item_type"]; ok {
		itemType = strings.TrimSpace(v)
		if itemType != "" && !db.KnownItemType(itemType) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unknown kind of work " + itemType})
			return
		}
		itemTypeEdited = true
		delete(body, "item_type")
	}

	if err := db.UpdateDocumentFields(id, body); err != nil {
		if db.IsUniqueViolation(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "another paper in your library already uses that citation key"})
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update metadata"})
		return
	}

	if itemTypeEdited {
		if err := db.SetDocumentItemType(id, itemType); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: SetDocumentItemType error: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update the kind of work"})
			return
		}
		if paper, settled := researchPaperFor(itemType); settled && paper != doc.IsResearchPaper {
			if err := db.SetDocumentIsResearchPaper(id, paper); err != nil {
				logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: SetDocumentIsResearchPaper error: %v", err)
			}
		}
	}
	if workFields != nil {
		if err := db.UpdateDocumentWorkFields(id, workFields); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: UpdateDocumentWorkFields error: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update the citation fields"})
			return
		}
	}

	if collectionEdited {
		if err := db.SyncDocumentCollectionID(id, collectionID); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: SyncDocumentCollectionID error: %v", err)
		}
		if err := db.EnqueuePayloadUpdate(id, "collection_id", collectionID); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: EnqueuePayloadUpdate collection_id error: %v", err)
		}
	}

	// Creators come last, because writing them rewrites documents.authors from
	// the rows — so a request that sends both a creator list and an authors
	// string ends with the two agreeing rather than with the string winning.
	//
	// Everything written here is marked source='user': it is a person's own
	// claim about the names, and no later DBLP or Crossref pass overwrites it.
	// Editing the authors string on its own is still an edit to the names, and
	// the package doc's promise is that one shows up everywhere immediately. If
	// the stored creators were left alone they would outrank the new string in
	// every export, and the edit would appear to do nothing.
	if !sendCreators {
		if v, ok := body["authors"]; ok {
			derived := bibgen.CreatorsFromAuthorString(v, db.CreatorSourceUser)
			// The display string is left exactly as it was typed: it is what
			// the rows were parsed out of, and re-rendering it from the parse
			// would hand the user back a reworded version of their own edit.
			if err := db.ReplaceCreatorsKeepingDisplay(id, derived); err != nil {
				logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: ReplaceCreatorsKeepingDisplay error: %v", err)
			}
		}
	}

	if sendCreators {
		for i := range creators {
			creators[i].Source = db.CreatorSourceUser
		}
		if err := db.ReplaceCreators(id, creators); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: ReplaceCreators error: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update creators"})
			return
		}
		body["authors"] = db.AuthorsDisplay(creators)
	}

	// What the owner set, or confirmed, is theirs from now on.
	userFields := append([]string{}, confirmed...)
	for k := range body {
		userFields = append(userFields, k)
	}
	for k := range workFields {
		userFields = append(userFields, k)
	}
	if err := db.MarkFieldSources(id, userFields, db.FieldSourceUser); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: MarkFieldSources error: %v", err)
	}

	// A DOI the owner replaced or cleared takes what was fetched for it along:
	// otherwise the old record's journal, volume and publisher stay in every
	// citation. What this edit set, and what the owner set before, stays.
	if newDOI, ok := body["doi"]; ok && rag.DOIChanged(doc.DOI, newDOI) {
		keep := map[string]bool{}
		for _, k := range userFields {
			keep[k] = true
		}
		if err := rag.ForgetOldDOI(c.Request.Context(), doc, newDOI, keep); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: drop data of the old DOI: %v", err)
		}
	}

	// Sync relevant fields to the Qdrant payload via the async queue so a
	// rename/edit returns immediately instead of blocking on a Qdrant
	// cold-start (same model as document delete).
	enqueued := false
	for _, key := range []string{"description", "authors", "collection"} {
		if v, ok := body[key]; ok {
			if err := db.EnqueuePayloadUpdate(id, key, v); err != nil {
				logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: EnqueuePayloadUpdate %s error: %v", key, err)
			} else {
				enqueued = true
			}
		}
	}
	if enqueued {
		workerwake.Notify()
	}

	resp := gin.H{"status": "ok"}
	if sendCreators {
		stored, err := db.ListCreators(id)
		if err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user updateDocumentMetadata: ListCreators error: %v", err)
		}
		resp["creators"] = stored
		resp["authors"] = body["authors"]
	}
	c.JSON(http.StatusOK, resp)
}

func updateReadingProgressHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	doc, err := db.GetDocument(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	if doc.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your document"})
		return
	}

	var body struct {
		Pages int `json:"pages"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	if doc.PageCount > 0 && body.Pages > doc.PageCount {
		body.Pages = doc.PageCount
	}

	if err := db.UpdateReadingProgress(id, user.Email, body.Pages); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user updateReadingProgress: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update reading progress"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// markDocumentOpenedHandler records that the owner has opened a paper, which
// is what clears the library's "New" marker.
//
// It is a fire-and-forget write from the client's point of view: the marker is
// dropped from the row as soon as the paper is opened, and this call is what
// makes that survive a reload and hold on the reader's other devices. Repeat
// calls are harmless — only the first open is stored.
func markDocumentOpenedHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	if err := db.MarkDocumentOpened(id, user.Email); err != nil {
		if err == sql.ErrNoRows {
			// Papers in a collection shared *with* the reader are not marked:
			// opened_at belongs to the library that owns the row, and the
			// library list does not offer the marker on them either.
			c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("user markDocumentOpened: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to mark document opened"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func setReadLaterHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	var body struct {
		ReadLater bool `json:"read_later"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}

	if err := db.SetReadLater(id, user.Email, body.ReadLater); err != nil {
		if err == sql.ErrNoRows {
			// Not the user's own document — it may be a shared-collection paper.
			// Toggle the user's own shared read-later flag if they may read it
			// (the shared document lookup: any of its collections counts, and
			// a trashed paper does not).
			if !checkDocAccessReadable(user.Email, id) {
				c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
				return
			}
			if serr := db.SetSharedReadLater(user.Email, id, body.ReadLater); serr != nil {
				logging.Ctx(c.Request.Context()).Errorf("user setReadLater (shared): error: %v", serr)
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update read-later"})
				return
			}
			c.JSON(http.StatusOK, gin.H{"status": "ok", "read_later": body.ReadLater})
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("user setReadLater: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update read-later"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "read_later": body.ReadLater})
}

func listTagsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	tags, err := db.ListTagsByUserID(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user listTags: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list tags"})
		return
	}
	if tags == nil {
		tags = []db.Tag{}
	}
	c.JSON(http.StatusOK, tags)
}

func createTagHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name is required"})
		return
	}
	tag, err := db.GetOrCreateTag(user.Email, strings.TrimSpace(body.Name), body.Color)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user createTag: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create tag"})
		return
	}
	c.JSON(http.StatusOK, tag)
}

func deleteTagHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	tagID := c.Param("tagId")
	if err := db.DeleteTag(user.Email, tagID); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user deleteTag: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete tag"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func setDocumentTagsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	doc, err := db.GetDocument(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	if doc.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your document"})
		return
	}

	var body struct {
		TagIDs []string `json:"tag_ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}

	// Verify all tags belong to this user.
	if len(body.TagIDs) > 0 {
		count, err := db.CountTagOwnedByUser(user.Email, body.TagIDs)
		if err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user setDocumentTags: CountTagOwnedByUser error: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to verify tags"})
			return
		}
		if count != len(body.TagIDs) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "one or more tags do not belong to you"})
			return
		}
	}

	if err := db.SetDocumentTags(id, body.TagIDs); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user setDocumentTags: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to set tags"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func getDocumentTagsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	if access := checkDocAccess(user.Email, id); access == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	tags, err := db.ListTagsForDocument(user.Email, id)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user getDocumentTags: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list tags"})
		return
	}
	if tags == nil {
		tags = []db.Tag{}
	}
	c.JSON(http.StatusOK, tags)
}

// userStatsHandler returns aggregated library statistics for the current user.
func userStatsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	stats, err := db.GetUserLibraryStats(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[user-stats] error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load stats"})
		return
	}
	c.JSON(http.StatusOK, stats)
}

// getTourDismissedHandler returns whether the current user has permanently dismissed the welcome tour.
func getTourDismissedHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	dismissed, err := db.GetTourDismissed(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[tour-dismissed] get error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load preference"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"dismissed": dismissed})
}

// setTourDismissedHandler persistently marks the welcome tour as dismissed for the current user.
func setTourDismissedHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if err := db.SetTourDismissed(user.Email); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[tour-dismissed] set error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save preference"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"dismissed": true})
}

// clearTourDismissedHandler puts the welcome tour back for the current user
// (Settings' "Replay the welcome tour").
func clearTourDismissedHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if err := db.ClearTourDismissed(user.Email); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[tour-dismissed] clear error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save preference"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"dismissed": false})
}

// getUIPrefsHandler returns the account's appearance and reading preferences.
func getUIPrefsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	raw, err := db.GetUIPrefs(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[ui-prefs] get error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load preferences"})
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

// putUIPrefsHandler stores the account's appearance and reading preferences.
//
// The body is passed through as-is once it is confirmed to be a JSON object of
// a sane size. The server has no opinion about which controls the settings page
// has: whatever the client can render, it can store.
func putUIPrefsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, db.MaxUIPrefsBytes+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "could not read request body"})
		return
	}
	if len(raw) > db.MaxUIPrefsBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "preferences are too large"})
		return
	}
	// Reject anything that is not a JSON object, so a malformed write cannot
	// make every later read fail to parse.
	var probe map[string]any
	if err := json.Unmarshal(raw, &probe); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "preferences must be a JSON object"})
		return
	}
	if err := db.SetUIPrefs(user.Email, raw); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[ui-prefs] set error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save preferences"})
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

// getTraceContentConsentHandler returns whether the account has agreed to have
// its LLM content exported to the observability service, and whether this
// server traces at all ("tracing"), so the settings page can leave the switch
// out where it would do nothing.
func getTraceContentConsentHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	consent, err := db.GetTraceContentConsent(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[trace-consent] get error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load preference"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"consent": consent, "tracing": tracing.Configured()})
}

// putTraceContentConsentHandler records the account's tracing consent.
//
// The field is a pointer so that a body which forgets it is rejected rather
// than read as a withdrawal. More importantly, no request can grant consent
// by omission.
func putTraceContentConsentHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Consent *bool `json:"consent"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Consent == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "consent must be true or false"})
		return
	}
	if err := db.SetTraceContentConsent(user.Email, *body.Consent); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[trace-consent] set error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save preference"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"consent": *body.Consent})
}

// getCollapsedCollectionsHandler returns the collections the reader has folded
// up in the library's collection tree.
func getCollapsedCollectionsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	collapsed, err := db.GetCollapsedCollections(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[collections] get collapsed error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load the collection tree state"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"collapsed": collapsed})
}

// putCollapsedCollectionsHandler saves the folded-up collections. The client
// sends the whole set, and it is capped so a runaway client cannot grow the
// row without bound.
func putCollapsedCollectionsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Collapsed []string `json:"collapsed"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	const maxCollapsed = 500
	if len(body.Collapsed) > maxCollapsed {
		body.Collapsed = body.Collapsed[:maxCollapsed]
	}
	if err := db.SetCollapsedCollections(user.Email, body.Collapsed); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[collections] set collapsed error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the collection tree state"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// getAchievementsHandler returns the current user's achievement state.
func getAchievementsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	data, err := db.GetAchievements(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[achievements] get error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load achievements"})
		return
	}
	c.JSON(http.StatusOK, data)
}

// putAchievementsHandler saves the current user's achievement state.
func putAchievementsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var data db.AchievementsData
	if err := c.ShouldBindJSON(&data); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	if err := db.SetAchievements(user.Email, &data); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[achievements] set error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save achievements"})
		return
	}
	c.JSON(http.StatusOK, data)
}

// deleteAccountHandler permanently deletes the authenticated user's account
// and all associated data.  Qdrant vector embeddings are removed first, then
// all database rows are deleted via db.DeleteUserAccount.  The response is
// 200 OK on success; the caller is responsible for clearing the auth session.
//
// The body may carry what the person typed to confirm ({"confirm": "…"}),
// which must name this account (confirmsAccount) or nothing is deleted.
// Clients from before it was sent have no body and are not held to it.
func deleteAccountHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Confirm *string `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && !errors.Is(err, io.EOF) {
		_ = c.Error(err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "That request could not be read. Reload the page and try again."})
		return
	}
	if body.Confirm != nil {
		ok, err := confirmsAccount(user, *body.Confirm)
		if err != nil {
			_ = c.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Couldn't check that just now. Nothing was deleted. Please try again."})
			return
		}
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "What you typed doesn't match this account. Nothing was deleted.",
				"code":  "confirmation_mismatch",
			})
			return
		}
	}
	if err := DeleteAccount(user.Email); err != nil {
		_ = c.Error(err)
		secevent.Record(c, secevent.Event{Type: secevent.AccountClosed, Outcome: secevent.Failure, Subject: user.Email, Reason: "self_service"})
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Your account couldn't be deleted just now. Please try again."})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.AccountClosed, Subject: user.Email, Reason: "self_service"})
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

// confirmsAccount reports whether typed names user's own account: its email
// address, the name it is signed in as, or its account key (a login, for the
// accounts keyed by one). Case and spacing don't matter: this guards against
// a slip, and the session is what proves whose account it is.
func confirmsAccount(user *middleware.UserClaims, typed string) (bool, error) {
	fold := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	typed = fold(typed)
	if typed == "" {
		return false, nil
	}
	if typed == fold(user.Email) || typed == fold(user.Name) {
		return true, nil
	}
	acct, err := db.GetAccountEmail(user.Email)
	if errors.Is(err, db.ErrUserNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return typed == fold(acct.Email), nil
}

// DeleteAccount removes userID and everything it owns. Search-index and blob
// cleanup is queued for the ingestion worker; the database rows go in one
// transaction. Shared with the admin console. The returned error's message is
// safe to show.
func DeleteAccount(userID string) error {
	// Retrieve all documents so we can delete their Qdrant embeddings.
	docs, err := db.ListDocumentsByUserID(userID)
	if err != nil {
		logging.Errorf("deleteAccount: list documents error for %s: %v", logsafe.User(userID), err)
		return errors.New("failed to retrieve account data")
	}

	// Defer Qdrant + blob cleanup to the ingestion-worker so account deletion
	// does not block on per-document network round-trips.
	for _, doc := range docs {
		if err := db.EnqueueDocumentCleanup(doc.ID, doc.PDFBlobName); err != nil {
			logging.Errorf("deleteAccount: enqueue cleanup for %s: %v", doc.ID, err)
		}
	}
	// The trash goes too, and it is not in the list above — every library query
	// filters it out. DeleteUserAccount's DELETE takes the rows either way, so
	// without this pass their chunks and blobs would be left with nothing
	// pointing at them.
	trashed, err := db.ListTrashForPurge(userID)
	if err != nil {
		logging.Errorf("deleteAccount: list trash error for %s: %v", logsafe.User(userID), err)
	}
	for _, doc := range trashed {
		if err := db.EnqueueDocumentCleanup(doc.ID, doc.PDFBlobName); err != nil {
			logging.Errorf("deleteAccount: enqueue cleanup for trashed %s: %v", doc.ID, err)
		}
	}
	if len(docs)+len(trashed) > 0 {
		workerwake.Notify()
	}

	// Remove all database records belonging to this user.
	if err := db.DeleteUserAccount(userID); err != nil {
		logging.Errorf("deleteAccount: delete user data error for %s: %v", logsafe.User(userID), err)
		return errors.New("failed to delete account")
	}

	middleware.ForgetAdmin(userID)
	logging.Infof("deleteAccount: account %s deleted successfully", logsafe.User(userID))
	return nil
}

// authorPaper is one row of an author's publication list, in the shape both
// sources are served in: Crossref's fields, plus the citation count when the
// row came from OpenAlex.
type authorPaper struct {
	DOI          string   `json:"doi"`
	Title        string   `json:"title"`
	Authors      []string `json:"authors"`
	Year         int      `json:"year"`
	Venue        string   `json:"venue"`
	Type         string   `json:"type"`
	CitedByCount *int     `json:"cited_by_count,omitempty"`
}

// Seams for tests: the upstream lookups behind papersByAuthorHandler.
var (
	resolveAuthorOnPaper = openalex.DefaultClient.ResolveAuthor
	worksByAuthorID      = openalex.DefaultClient.WorksByAuthor
	crossrefByAuthorName = crossref.DefaultClient.SearchByAuthor
)

// papersByAuthorHandler lists other works by an author.
//
// A name alone does not say who is meant: Crossref's author query returns
// everyone who shares it, which for a common name is tens of thousands of
// works by hundreds of people. So the caller says which paper the name was
// read off (doi), the name is resolved to that paper's own author on OpenAlex,
// and the list is that one person's works. The response then carries
// "identity", and its author_id can be sent back with later pages to skip the
// resolution.
//
// Without a paper — a name typed into the lookup box — or when the paper or
// the name cannot be placed, it falls back to the name search on Crossref,
// narrowed to exact-name matches, and says so by leaving "identity" out.
func papersByAuthorHandler(c *gin.Context) {
	ctx := c.Request.Context()
	user := middleware.GetUser(c)
	disableCrossref, disableOpenAlex := false, false
	if user != nil {
		if _, _, cr, oa, err := db.GetIntegrationPrefs(user.Email); err == nil {
			disableCrossref, disableOpenAlex = cr, oa
		}
	}

	author := strings.TrimSpace(c.Query("author"))
	if author == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "author is required"})
		return
	}
	if len(author) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "author too long"})
		return
	}

	offset := 0
	if s := c.Query("offset"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid offset"})
			return
		}
		offset = n
	}

	const rows = 20

	// ── The author of a particular paper ────────────────────────────────
	doi := strings.TrimSpace(c.Query("doi"))
	authorID := strings.TrimSpace(c.Query("author_id"))
	if authorID != "" && !openalex.ValidAuthorID(authorID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid author_id"})
		return
	}
	if !disableOpenAlex && (authorID != "" || doi != "") {
		var identity *openalex.Author
		if authorID != "" {
			identity = &openalex.Author{ID: authorID, Name: author}
		} else if found, err := resolveAuthorOnPaper(ctx, doi, author); err != nil {
			logging.Ctx(ctx).Warnf("papersByAuthor: resolve author on paper: %v", err)
		} else {
			identity = found
		}
		if identity != nil {
			// OpenAlex pages by number up to a fixed depth; stay inside it.
			if offset > 10000-rows {
				offset = 10000 - rows
			}
			works, total, err := worksByAuthorID(ctx, identity.ID, offset, rows)
			switch {
			case err == nil:
				items := make([]authorPaper, 0, len(works))
				for _, w := range works {
					cited := w.CitedByCount
					authors := w.Authors
					if authors == nil {
						authors = []string{}
					}
					items = append(items, authorPaper{
						DOI: w.DOI, Title: w.Title, Authors: authors, Year: w.Year,
						Venue: w.Venue, Type: w.Type, CitedByCount: &cited,
					})
				}
				c.JSON(http.StatusOK, gin.H{
					"author":   author,
					"identity": identity,
					"total":    total,
					"offset":   offset,
					"rows":     rows,
					"items":    items,
				})
				return
			case authorID != "":
				// A later page of an identified author must not quietly turn
				// into a page of everyone with the same name.
				logging.Ctx(ctx).Errorf("papersByAuthor: works by author: %v", err)
				c.JSON(http.StatusBadGateway, gin.H{"error": "upstream lookup failed"})
				return
			default:
				logging.Ctx(ctx).Warnf("papersByAuthor: works by author: %v", err)
			}
		}
	}

	// ── Everyone with this name ─────────────────────────────────────────
	if disableCrossref {
		c.JSON(http.StatusForbidden, gin.H{"error": "Crossref integration is disabled in your profile settings"})
		return
	}
	// Crossref deep paging beyond a few hundred items via offset is
	// discouraged; cap to keep us inside polite limits.
	if offset > 200 {
		offset = 200
	}
	found, total, err := crossrefByAuthorName(ctx, author, offset, rows)
	if err != nil {
		logging.Ctx(ctx).Errorf("papersByAuthor: %v", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "upstream lookup failed"})
		return
	}

	// Crossref's query.author is a fuzzy, relevance-ranked match, so it returns
	// works by similarly-named authors too. Keep only works that list this
	// author exactly. total stays the upstream value so pagination ("load more")
	// keeps walking the full result set until exact matches run out.
	target := normalizeAuthorName(author)
	items := make([]authorPaper, 0, len(found))
	for _, w := range found {
		for _, a := range w.Authors {
			if normalizeAuthorName(a) == target {
				authors := w.Authors
				if authors == nil {
					authors = []string{}
				}
				items = append(items, authorPaper{DOI: w.DOI, Title: w.Title, Authors: authors, Year: w.Year, Venue: w.Venue, Type: w.Type})
				break
			}
		}
	}

	// The rows are returned without OpenAlex enrichment. The richer metadata
	// (abstract, topics, OA link) is fetched lazily, only when the user opens a
	// specific paper — see paperEnrichmentHandler.
	c.JSON(http.StatusOK, gin.H{
		"author": author,
		"total":  total,
		"offset": offset,
		"rows":   rows,
		"items":  items,
	})
}

// paperEnrichment is the OpenAlex metadata surfaced for a single paper that the
// user opens in discovery: abstract, global citation count, research topics and
// an open-access full-text URL. Fields are absent/zero when OpenAlex has no
// record for the DOI.
type paperEnrichment struct {
	DOI          string   `json:"doi"`
	Title        string   `json:"title"`
	OAAuthors    string   `json:"oa_authors"`
	OAYear       string   `json:"oa_year"`
	OAVenue      string   `json:"oa_venue"`
	Abstract     string   `json:"abstract"`
	CitedByCount int      `json:"cited_by_count"`
	Topics       []string `json:"topics"`
	OAURL        string   `json:"oa_url"`
}

// paperEnrichmentHandler lazily fetches OpenAlex metadata for one DOI. Discovery
// calls it only when the user opens a paper, so we contact OpenAlex on demand
// rather than enriching every author-search result up front. Returns an empty
// (but successful) payload when the user has opted out of OpenAlex.
func paperEnrichmentHandler(c *gin.Context) {
	doi := strings.TrimSpace(c.Query("doi"))
	if doi == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "doi is required"})
		return
	}
	if len(doi) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "doi too long"})
		return
	}

	resp := paperEnrichment{DOI: doi, Topics: []string{}}

	user := middleware.GetUser(c)
	if user != nil {
		if _, _, _, disableOA, err := db.GetIntegrationPrefs(user.Email); err == nil && disableOA {
			// OpenAlex opted out: report no enrichment without contacting it.
			c.JSON(http.StatusOK, resp)
			return
		}
	}

	if cached, ok := paperEnrichments.get(doi); ok {
		cached.DOI = doi
		c.JSON(http.StatusOK, cached)
		return
	}

	enriched, err := openalex.DefaultClient.EnrichByDOIs(c.Request.Context(), []string{doi})
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("paperEnrichment: openalex enrich %q: %v", doi, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "metadata lookup failed"})
		return
	}

	// EnrichByDOIs keys by the normalized DOI; with a single input there is at
	// most one entry, so take whatever came back.
	for _, w := range enriched {
		resp.Title = w.Title
		resp.OAAuthors = w.Authors
		resp.OAYear = w.PubYear
		resp.OAVenue = w.Venue
		resp.Abstract = w.Abstract
		resp.CitedByCount = w.CitedByCount
		if len(w.Topics) > 0 {
			resp.Topics = w.Topics
		}
		resp.OAURL = w.OAURL
		break
	}
	paperEnrichments.put(doi, resp)
	c.JSON(http.StatusOK, resp)
}

// normalizeAuthorName lowercases a name and strips punctuation and redundant
// whitespace so that cosmetic formatting differences (initials with or without
// periods, "Jean-Paul" vs "Jean Paul") don't defeat an exact-name comparison.
func normalizeAuthorName(s string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			b.WriteRune(r)
			prevSpace = false
		case unicode.IsSpace(r):
			if !prevSpace && b.Len() > 0 {
				b.WriteByte(' ')
				prevSpace = true
			}
		default:
			// drop punctuation (periods in initials, commas, hyphens, etc.)
		}
	}
	return strings.TrimSpace(b.String())
}

// dismissDuplicateFlagHandler clears the advisory "possible duplicate" flag the
// ingestion pipeline set on a document. Owner-only: the flag is about how this
// user's own library relates to itself.
func dismissDuplicateFlagHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")

	doc, err := db.GetDocument(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	if doc.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your document"})
		return
	}
	if err := db.ClearPossibleDuplicate(id, user.Email); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("dismissDuplicateFlag: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to dismiss the duplicate flag"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// searchAnnotations is the per-annotation search behind ?annotations=1. Tests set it.
var searchAnnotations = db.SearchAnnotations

// searchLibraryHandler runs a full-text search across the caller's documents,
// notes, highlights and tag names.
//
// The library's own filter box does a fast substring match over the metadata
// it already holds; this endpoint is what answers "the paper with that phrase
// in it".
func searchLibraryHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	query := strings.TrimSpace(c.Query("q"))
	if query == "" {
		c.JSON(http.StatusOK, gin.H{"hits": []db.SearchHit{}, "query": ""})
		return
	}
	if len(query) > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "search query is too long"})
		return
	}

	limit := 50
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			// Clamped here: the db layer resets an over-large limit to its
			// default, which would shrink the add-ins' "Show more" list.
			limit = min(n, 200)
		}
	}

	// Extension keys reach this route only with citations:read, which
	// promises bibliographic metadata: never a note, highlight or tag.
	search := db.SearchLibrary
	if middleware.GetExtensionAuth(c) != nil {
		search = db.SearchLibraryMetadata
	}
	hits, err := search(user.Email, query, limit)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("searchLibrary: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "search failed"})
		return
	}
	resp := gin.H{"hits": hits, "query": query}
	// The library's own search box also lists the matching notes and
	// highlights one by one. Asked for explicitly, and never for an
	// extension key, which may not read them.
	if c.Query("annotations") == "1" && middleware.GetExtensionAuth(c) == nil {
		annotations, err := searchAnnotations(user.Email, query, 20)
		if err != nil {
			// The papers still answer the query; the annotation rows are
			// left out rather than failing the whole search.
			logging.Ctx(c.Request.Context()).Errorf("searchLibrary: annotations: %v", err)
			annotations = []db.AnnotationHit{}
		}
		resp["annotations"] = annotations
	}
	c.JSON(http.StatusOK, resp)
}

// documentsVersionHandler returns a cheap fingerprint of the caller's document
// list, so the library can poll for collaborators' uploads without
// re-downloading the whole library on every tick.
func documentsVersionHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	version, err := db.GetLibraryVersion(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("documentsVersion: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read library version"})
		return
	}
	c.JSON(http.StatusOK, version)
}

// lastSearchWarm is when this replica last asked Qdrant to wake, in Unix
// nanoseconds. Shared by every caller: one nudge per window is all a cold
// app needs, however many readers are about to search.
var lastSearchWarm atomic.Int64

// searchWarmInterval bounds how often warmSearchHandler forwards a nudge.
const searchWarmInterval = 15 * time.Second

// warmSearchHandler starts Qdrant waking before a question is asked. The
// client calls it when a signed-in session opens and when the reader focuses
// the search box, so a scale-to-zero Qdrant spends its start-up while the
// question is being typed rather than after it is sent. Best effort and
// asynchronous; it always answers 204 at once.
func warmSearchHandler(c *gin.Context) {
	now := time.Now().UnixNano()
	last := lastSearchWarm.Load()
	if now-last >= int64(searchWarmInterval) && lastSearchWarm.CompareAndSwap(last, now) {
		workerwake.WarmQdrant()
	}
	c.Status(http.StatusNoContent)
}

// firstPagesOf is the first n pages of pdftotext output (pages end with a
// form feed).
func firstPagesOf(text string, n int) string {
	parts := strings.SplitN(text, "\f", n+1)
	if len(parts) > n {
		parts = parts[:n]
	}
	return strings.Join(parts, "\f")
}

// reindexDocumentHandler queues the embedding of one of the reader's own
// documents that was stored without it because their AI credits could not
// cover it. 429 ai_credits_exhausted when they still cannot; 409 when the
// document is not waiting for credits (already indexed or queued).
func reindexDocumentHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	n, err := rag.QueueCreditsReindex(c.Request.Context(), user.Email, c.Param("id"))
	if errors.Is(err, rag.ErrReindexNeedsCredits) {
		c.JSON(http.StatusTooManyRequests, middleware.AICreditsRefusalBody(err))
		return
	}
	if errors.Is(err, aiusage.ErrAICreditsUnavailable) {
		c.JSON(http.StatusServiceUnavailable, middleware.AICreditsUnavailableBody())
		return
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("reindex %s: %v", c.Param("id"), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to queue indexing"})
		return
	}
	if n == 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "this document is not waiting to be indexed"})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"queued": n})
}
