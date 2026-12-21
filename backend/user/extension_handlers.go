package user

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/secevent"
	"github.com/Jumpst3r/amberglow/backend/staging"
)

// isWebURL reports whether u is an http(s) URL, the only kind worth keeping as
// a document's source.
func isWebURL(u string) bool {
	low := strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://")
}

// ── extension token CRUD ────────────────────────────────────────────────

func listExtensionTokensHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	tokens, err := db.ListExtensionTokens(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user listExtensionTokens: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list tokens"})
		return
	}
	if tokens == nil {
		tokens = []db.ExtensionToken{}
	}
	c.JSON(http.StatusOK, tokens)
}

// defaultExtensionTokenDays is how long a new key lives unless the caller asks
// for less. Long enough that a reader is not re-pairing their browser every
// month, short enough that a key lifted off a machine years ago is dead.
const (
	defaultExtensionTokenDays = 90
	maxExtensionTokenDays     = 365
)

func createExtensionTokenHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	var body struct {
		Name          string `json:"name"`
		ExpiresInDays int    `json:"expires_in_days"`
		// Purpose picks the scope set. Only "citations" (the Word add-in,
		// whose sign-in dialog creates the key) is issued: the browser
		// extension signs in through OAuth (package mcpauth) and no longer
		// takes a pasted setup key. Keys issued for it before keep working
		// until they expire or are revoked. The caller names a purpose,
		// never scopes, so no key can be asked into holding another job.
		Purpose string `json:"purpose"`
	}
	_ = c.ShouldBindJSON(&body)
	if body.Purpose != "citations" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "the browser extension signs in from its Options page; setup keys are no longer issued",
			"code":  "setup_keys_retired",
		})
		return
	}
	scopes := middleware.CitationAddinScopes
	defaultName := "Microsoft Word"
	if body.Name == "" {
		body.Name = defaultName
	}
	days := body.ExpiresInDays
	if days <= 0 {
		days = defaultExtensionTokenDays
	}
	if days > maxExtensionTokenDays {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "expires_in_days must be between 1 and 365",
		})
		return
	}
	expiresAt := time.Now().Add(time.Duration(days) * 24 * time.Hour)

	// Pin the key to the owner's current session generation, so
	// POST /api/auth/revoke-tokens invalidates it along with every JWT even if
	// the row somehow outlives the delete that handler also performs.
	tokenVersion, err := db.GetTokenVersion(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user createExtensionToken: token version for %q: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create token"})
		return
	}
	if !middleware.SameGeneration(c, user, tokenVersion) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "session has been revoked", "code": "session_revoked"})
		return
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate token"})
		return
	}
	token := middleware.ExtensionTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	id := uuid.New().String()

	if err := db.InsertExtensionToken(id, user.Email, middleware.HashExtensionToken(token), body.Name, scopes, expiresAt, tokenVersion); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user createExtensionToken: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create token"})
		return
	}

	secevent.Record(c, secevent.Event{
		Type:    secevent.ExtensionKeyCreated,
		Subject: user.Email,
		Target:  id,
		Detail:  map[string]any{"purpose": body.Purpose, "scopes": scopes, "expires_in_days": days},
	})
	c.JSON(http.StatusOK, gin.H{
		"id":         id,
		"name":       body.Name,
		"token":      token, // shown once
		"scopes":     scopes,
		"expires_at": expiresAt,
	})
}

func deleteExtensionTokenHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := c.Param("id")
	if err := db.DeleteExtensionToken(id, user.Email); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "token not found"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.ExtensionKeyRevoked, Subject: user.Email, Target: id})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ── extension import (one-shot multipart upload) ────────────────────────

// extensionImportHandler accepts a PDF + optional metadata in a single request
// and runs the equivalent of extract-metadata + confirm-upload. It serves the
// browser extension, which fetches the PDF with the reader's own session
// (cookies, paywall access); this handler only receives the bytes and ingests
// them.
func extensionImportHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	file, err := c.FormFile("file")
	if err != nil {
		if middleware.BodyTooLarge(err) {
			middleware.RespondBodyTooLarge(c)
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "file is required"})
		return
	}
	if file.Size > maxUploadBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file exceeds maximum allowed size (200 MB)"})
		return
	}
	// kind=web_page: the file is the HTML of the page the reader is on,
	// captured by the extension, to be kept as a web page. The worker turns
	// it into a PDF without loading anything it references.
	webPage := c.PostForm("kind") == "web_page"
	if webPage && file.Size > maxWebPageBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": "this page is too large to save (40 MB)"})
		return
	}
	if !enforceStorageQuota(c, user.Email, file.Size, 1) {
		return
	}

	collectionName := c.PostForm("collection")
	collectionID := c.PostForm("collection_id")
	// collection_mode=auto asks the import worker to pick one of the
	// reader's collections (autofile), for saves made without the popup's
	// picker: the toolbar quick-save and the link context menu.
	autoCollection := c.PostForm("collection_mode") == "auto" && collectionName == "" && collectionID == ""
	// acknowledge_shared=1 is sent only after the popup has warned that the
	// destination is someone else's shared collection.
	acknowledgeShared := c.PostForm("acknowledge_shared") == "1"
	sourceURL := c.PostForm("source_url")
	if !isWebURL(sourceURL) {
		// file:// and other local/non-web URLs must not become citation URLs.
		sourceURL = ""
	}
	readLater := c.PostForm("read_later") == "1" || c.PostForm("read_later") == "true"
	description := c.PostForm("description")
	authors := c.PostForm("authors")
	year := c.PostForm("year")
	var page webPageFields
	attachTo := ""
	if webPage {
		if sourceURL == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "a web page needs its address"})
			return
		}
		page = readWebPageFields(c)
		if description == "" {
			description = rag.TitleFromURL(sourceURL)
		}
		if page.pubDate != "" {
			year = page.pubDate[:4]
		}
		// The same address is the same page: no second copy of it. A web
		// page already in the library without a copy (added by its address)
		// gets this one attached instead.
		if found, _ := db.FindDocumentBySourceURLAndUser(sourceURL, user.Email); found != nil {
			existing, err := db.GetDocument(found.ID)
			if err == nil && existing != nil && existing.IsWebPage() && existing.HasPDF != nil && !*existing.HasPDF {
				attachTo = existing.ID
			} else {
				c.JSON(http.StatusOK, gin.H{"duplicate": true, "duplicate_of": found.FileName, "doc_id": found.ID})
				return
			}
		}
	}

	src, err := file.Open()
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to open uploaded file"})
		return
	}
	defer src.Close()

	uploadDir := filepath.Join(os.TempDir(), "techno-rag-uploads")
	if err := staging.EnsureDir(uploadDir); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to prepare upload directory"})
		return
	}
	tmpPath := filepath.Join(uploadDir, uuid.New().String()+".pdf")
	if webPage {
		tmpPath = filepath.Join(uploadDir, uuid.New().String()+".html")
	}
	out, err := os.Create(tmpPath)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save PDF"})
		return
	}
	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, hasher), io.LimitReader(src, maxUploadBytes)); err != nil {
		out.Close()
		os.Remove(tmpPath)
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read upload"})
		return
	}
	if err := out.Close(); err != nil {
		os.Remove(tmpPath)
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save PDF"})
		return
	}
	contentHash := hex.EncodeToString(hasher.Sum(nil))

	if existing, _ := db.FindDocumentByHashAndUser(contentHash, user.Email); existing != nil {
		os.Remove(tmpPath)
		c.JSON(http.StatusOK, gin.H{
			"duplicate":    true,
			"duplicate_of": existing.FileName,
			"doc_id":       existing.ID,
		})
		return
	}

	// Resolve the collection. Guardrail: importing licensed content into a
	// shared collection (even one we have write access to) can redistribute
	// publisher-restricted PDFs to other users, so the extension may file
	// into a collection the user does not own only when the request says the
	// popup warned them first (acknowledge_shared) and they hold write
	// access. Without the acknowledgement the answer is 409, not 403: the
	// extension reads 403 as an expired connection.
	sharedCollectionID := ""
	if collectionID != "" {
		col, err := db.GetCollectionByID(collectionID)
		if err != nil || col == nil {
			os.Remove(tmpPath)
			c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
			return
		}
		if col.OwnerID != user.Email {
			ok, accessErr := db.UserHasCollectionAccess(user.Email, col.ID, "write")
			if accessErr != nil || !ok {
				os.Remove(tmpPath)
				c.JSON(http.StatusConflict, gin.H{"error": "you don't have write access to this shared collection"})
				return
			}
			if !acknowledgeShared {
				os.Remove(tmpPath)
				c.JSON(http.StatusConflict, gin.H{
					"error":         "this is a shared collection: its members will be able to open this PDF. Confirm in the popup to save it there.",
					"shared":        true,
					"collection_id": col.ID,
				})
				return
			}
			sharedCollectionID = col.ID
		}
	}
	if collectionID != "" && sharedCollectionID == "" {
		col, _ := db.GetCollectionByID(collectionID)
		// Carry the collection's full *path* into the pipeline, not its ID or
		// Name: the denormalized `collection` field the library filters on must
		// be set, and the worker resolves collection text as a full path, so a
		// nested collection's leaf Name ("Privacy") would file the paper into a
		// top-level collection instead of "Research/Privacy". This is the same
		// route as an owned-collection web upload: collection_id is synced and
		// no shared-collection activity is logged.
		collectionPath, err := db.CollectionPath(col.ID)
		if err != nil || collectionPath == "" {
			os.Remove(tmpPath)
			logging.Ctx(c.Request.Context()).Errorf("[extension import] resolve collection path %s: %v", col.ID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to resolve collection"})
			return
		}
		collectionName = collectionPath
	}

	// The worker counts the pages when it picks the job up: this process
	// does not run PDF parsers.
	pageCount := 0

	newDocID := uuid.New().String()
	newDocs := 1
	if attachTo != "" {
		newDocID = attachTo
		newDocs = 0
	}
	// The room is set aside until the job takes it over, so a burst of saves
	// cannot all pass the check above before any of them is recorded.
	reservation, releaseReservation, ok := reserveIngest(c, user.Email, file.Size, newDocs)
	if !ok {
		os.Remove(tmpPath)
		return
	}
	blobName := ""
	if blob.Enabled() {
		blobName = blob.BlobName(newDocID)
		if err := blob.UploadFromFile(blobName, tmpPath); err != nil {
			logging.Ctx(c.Request.Context()).Warnf("[extension import] blob upload failed: %v; falling back to local file", err)
			blobName = ""
		}
	}

	fileName := file.Filename
	if webPage {
		fileName = webPageFileName(description)
	}
	meta := rag.Metadata{
		DocID:           newDocID,
		FileName:        fileName,
		UserName:        user.Name,
		UserID:          user.Email,
		PageCount:       pageCount,
		Description:     description,
		Authors:         authors,
		PublicationYear: year,
		IsResearchPaper: !webPage,
		Collection:      collectionName,
		ContentHash:     contentHash,
		BlobName:        blobName,
		ReadLater:       readLater,
		SourceURL:       sourceURL,
		ImportedVia:     "extension",
		AutoCollection:  autoCollection,
		AutoRoute:       "extension",

		StorageReservation: reservation,
	}
	if attachTo != "" {
		// The row exists: its title, dates and filing stay as the reader set
		// them, and it gains the copy.
		meta.AttachExisting = true
		meta.Collection, meta.CollectionID, meta.AutoCollection = "", "", false
	}
	if webPage {
		meta.WebCapture = true
		meta.ItemType = db.ItemTypeWebpage
		meta.AccessDate = time.Now().UTC().Format("2006-01-02")
		meta.PubDate = page.pubDate
		meta.Venue = page.site
	}
	if sharedCollectionID != "" {
		// The same shape as a web upload into a shared collection: the id
		// alone, so the owner's path is not mirrored into the uploader's own
		// library, and the worker logs the collection's activity.
		meta.Collection = ""
		meta.CollectionID = sharedCollectionID
	}

	// Title/author inference runs inside the worker pipeline (before DBLP /
	// OpenCitations lookups) so the slow LLM call stays off the response path
	// while still populating fields the enrichment steps depend on.
	jobID, err := rag.SubmitJob(tmpPath, meta)
	if err != nil {
		releaseReservation()
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create processing job"})
		return
	}
	// The source URL is reduced to scheme+host plus a correlation reference:
	// the extension imports exactly the paywalled, session-scoped pages whose
	// query strings carry tokens. The doc id is the handle for following this
	// import through the rest of the pipeline.
	logging.Ctx(c.Request.Context()).Infof("[extension import] enqueued job %s (doc_id=%s, user=%s, source=%s)",
		jobID, newDocID, logsafe.User(user.Email), logsafe.URL(sourceURL))

	c.JSON(http.StatusAccepted, gin.H{
		"job_id":    jobID,
		"doc_id":    newDocID,
		"duplicate": false,
	})
}

// maxWebPageBytes is the largest page capture accepted: what the snapshot
// converter reads at most (websnapshot.DefaultLimits.MaxHTMLBytes).
const maxWebPageBytes = 40 << 20

// webPageFields are what the extension read off a page's own tags for its
// citation, normalised.
type webPageFields struct {
	site    string
	pubDate string // ISO, as precise as the page says
}

func readWebPageFields(c *gin.Context) webPageFields {
	site := strings.TrimSpace(c.PostForm("site"))
	if len(site) > 300 {
		site = strings.ToValidUTF8(site[:300], "")
	}
	return webPageFields{site: site, pubDate: bibgen.NormalizeDate(c.PostForm("published"))}
}

// webPageFileName is the file name a captured page's PDF goes by: its title.
func webPageFileName(title string) string {
	name := strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		if r < 0x20 {
			return '_'
		}
		return r
	}, strings.TrimSpace(title))
	if r := []rune(name); len(r) > 120 {
		name = string(r[:120])
	}
	if name == "" {
		name = "web page"
	}
	return name + ".pdf"
}

// documentBySourceURLHandler lets the extension avoid transferring a large
// PDF when that exact source URL is already in the user's library.
func documentBySourceURLHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	sourceURL := c.Query("url")
	if sourceURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "url is required"})
		return
	}
	doc, err := db.FindDocumentBySourceURLAndUser(sourceURL, user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user source-url precheck: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to check document"})
		return
	}
	if doc == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"doc_id": doc.ID, "file_name": doc.FileName})
}
