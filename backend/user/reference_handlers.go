package user

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/pdfinspect"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// RegisterReferenceRoutes wires the routes for papers that live in the library
// without a PDF: adding one from its DOI, and attaching the PDF later.
func RegisterReferenceRoutes(r *gin.RouterGroup) {
	r.POST("/add-reference",
		middleware.RateLimiter(middleware.LookupLimit()),
		addReferenceHandler)
	r.POST("/add-web-page",
		middleware.RateLimiter(middleware.WriteLimit()),
		addWebPageHandler)
	r.POST("/documents/:id/attach-pdf",
		middleware.MaxBody(maxUploadBytes+middleware.MultipartOverhead),
		middleware.RateLimiter(middleware.IngestLimit()),
		middleware.ConcurrencyLimiter("ingest.parse", 2),
		attachPDFHandler)
	r.POST("/documents/:id/published-version", middleware.RateLimiter(middleware.WriteLimit()), acceptPublishedVersionHandler)
	r.DELETE("/documents/:id/published-version", dismissPublishedVersionHandler)
}

// ownedLiveDocument loads a document the caller owns, answering 404 for
// anything else.
func ownedLiveDocument(c *gin.Context) *db.Document {
	u := middleware.GetUser(c)
	doc, err := db.GetDocument(c.Param("id"))
	if err != nil || doc == nil || doc.DeletedAt != nil || doc.UserID != u.Email {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return nil
	}
	return doc
}

// acceptPublishedVersionHandler switches a preprint to the published version
// the background pass found for it, keeping its cite key.
func acceptPublishedVersionHandler(c *gin.Context) {
	doc := ownedLiveDocument(c)
	if doc == nil {
		return
	}
	err := rag.UpgradeToPublishedVersion(c.Request.Context(), doc.ID, doc.UserID)
	switch {
	case errors.Is(err, rag.ErrNoPublishedVersion):
		c.JSON(http.StatusNotFound, gin.H{"error": "No published version is on record for this paper."})
	case err != nil:
		logging.Ctx(c.Request.Context()).Errorf("[published-version] upgrade %s: %v", doc.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Couldn't switch to the published version."})
	default:
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	}
}

// dismissPublishedVersionHandler drops the suggestion and keeps it from being
// made again.
func dismissPublishedVersionHandler(c *gin.Context) {
	doc := ownedLiveDocument(c)
	if doc == nil {
		return
	}
	if err := db.DismissPublishedVersion(doc.ID); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[published-version] dismiss %s: %v", doc.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to dismiss"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// addReferenceHandler adds a paper from its DOI with no PDF. The import field
// sends here when the DOI has no open-access copy to fetch, which for ACM and
// IEEE papers is most of the time.
func addReferenceHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	var body struct {
		DOI        string `json:"doi" binding:"required"`
		Collection string `json:"collection"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a DOI is required"})
		return
	}
	// Before the lookups: a library with no room is told so at once.
	if !enforceStorageQuota(c, u.Email, 0, 1) {
		return
	}
	docID, err := rag.AddReferenceByDOI(c.Request.Context(), u.Email, u.Name, body.DOI, body.Collection)
	var dup *rag.DuplicateReferenceError
	var limitErr *db.StorageLimitError
	switch {
	case errors.As(err, &limitErr):
		writeStorageLimitResponse(c, limitErr)
	case errors.As(err, &dup):
		c.JSON(http.StatusConflict, gin.H{
			"error":        "That paper is already in your library.",
			"is_duplicate": true,
			"duplicate_of": dup.DocumentID,
		})
	case errors.Is(err, rag.ErrReferenceNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "No record found for that DOI. Check it, or add the PDF instead."})
	case err != nil:
		logging.Ctx(c.Request.Context()).Errorf("[add-reference] user=%s doi=%q: %v", logsafe.User(u.Email), body.DOI, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Couldn't add that reference."})
	default:
		c.JSON(http.StatusCreated, gin.H{"doc_id": docID, "collection": strings.TrimSpace(body.Collection)})
	}
}

// addWebPageHandler adds a web page from its address, without fetching it
// (see rag.AddWebPage).
func addWebPageHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	var body struct {
		URL        string `json:"url" binding:"required"`
		Title      string `json:"title"`
		Collection string `json:"collection"`
		// "auto" with no collection files the page as an import would.
		CollectionMode string `json:"collection_mode"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a web address is required"})
		return
	}
	pageURL, msg := normalizeWebURL(body.URL)
	if msg == "" && pageURL == "" {
		msg = "a web address is required"
	}
	if msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}
	if len(body.Title) > 1000 {
		body.Title = strings.ToValidUTF8(body.Title[:1000], "")
	}
	if !enforceStorageQuota(c, u.Email, 0, 1) {
		return
	}
	docID, err := rag.AddWebPage(c.Request.Context(), u.Email, u.Name, pageURL, body.Title, body.Collection)
	var dup *rag.DuplicateWebPageError
	var limitErr *db.StorageLimitError
	switch {
	case errors.As(err, &limitErr):
		writeStorageLimitResponse(c, limitErr)
	case errors.As(err, &dup):
		c.JSON(http.StatusConflict, gin.H{
			"error":        "That page is already in your library.",
			"is_duplicate": true,
			"duplicate_of": dup.DocumentID,
		})
	case err != nil:
		logging.Ctx(c.Request.Context()).Errorf("[add-web-page] user=%s: %v", logsafe.User(u.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Couldn't add that page."})
	default:
		auto := body.CollectionMode == "auto" && strings.TrimSpace(body.Collection) == ""
		if auto {
			rag.AutofileWebPage(u.Email, docID, body.Title, pageURL)
		}
		c.JSON(http.StatusCreated, gin.H{"doc_id": docID, "collection": strings.TrimSpace(body.Collection), "auto_collection": auto})
	}
}

// attachPDFHandler ingests an uploaded PDF into an existing document that has
// none. The paper keeps its id, so its cite key, edited metadata, tags, notes,
// collections and Overleaf entries are exactly what they were; it gains a
// reader, search, chat and a summary.
//
// Owner only, as the browser extension is: attaching a file to a paper in a
// shared collection hands that file to everyone in it, and that is the
// owner's call to make.
func attachPDFHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	docID := c.Param("id")

	doc, err := db.GetDocument(docID)
	if err != nil || doc == nil || doc.DeletedAt != nil || doc.UserID != u.Email {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	if doc.HasPDF != nil && *doc.HasPDF {
		c.JSON(http.StatusConflict, gin.H{"error": "This paper already has a PDF."})
		return
	}
	if !blob.Enabled() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "PDF storage is not configured on this instance."})
		return
	}

	file, err := c.FormFile("file")
	if err != nil {
		if middleware.BodyTooLarge(err) {
			middleware.RespondBodyTooLarge(c)
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "file is required"})
		return
	}
	if !strings.EqualFold(filepath.Ext(file.Filename), ".pdf") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "only PDF files are accepted"})
		return
	}
	if file.Size > maxUploadBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file exceeds maximum allowed size (200 MB)"})
		return
	}
	// The paper exists: only the PDF's bytes are new. Set aside until the
	// job takes them over.
	reservation, releaseReservation, ok := reserveIngest(c, u.Email, file.Size, 0)
	if !ok {
		return
	}
	// The job owns tmpPath and the reservation once it is submitted; every
	// earlier exit removes and releases them.
	submitted := false
	defer func() {
		if !submitted {
			releaseReservation()
		}
	}()

	uploadDir := filepath.Join(os.TempDir(), "techno-rag-uploads")
	if err := staging.EnsureDir(uploadDir); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to prepare upload directory"})
		return
	}
	tmpPath := filepath.Join(uploadDir, uuid.New().String()+".pdf")
	contentHash, err := saveAndHash(file, tmpPath)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[attach-pdf] save upload for %s: %v", docID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save file"})
		return
	}
	defer func() {
		if !submitted {
			os.Remove(tmpPath)
		}
	}()

	// The ingestion worker runs the parsers; this process never does.
	inspected, err := pdfinspect.Inspect(c.Request.Context(), tmpPath, 2, pdfinspect.ForAccount(u.Email))
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[attach-pdf] inspect upload for %s: %v", docID, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "the PDF could not be checked right now; please try again shortly"})
		return
	}
	if inspected.TextErr() != nil || !rag.TextIsExtractable(inspected.Text) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "This PDF has no extractable text (it may be a scan). OCR is not supported."})
		return
	}
	if existing, err := db.FindDocumentByHashAndUser(contentHash, u.Email); err == nil && existing != nil && existing.ID != docID {
		c.JSON(http.StatusConflict, gin.H{
			"error":        "That PDF is already in your library as another paper.",
			"is_duplicate": true,
			"duplicate_of": existing.ID,
		})
		return
	}

	blobName := blob.BlobName(docID)
	if err := blob.UploadFromFile(blobName, tmpPath); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[attach-pdf] blob upload for %s: %v", docID, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "failed to store the PDF"})
		return
	}

	collectionID, err := db.DocumentPrimaryCollectionID(docID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[attach-pdf] read collection of %s: %v", docID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the paper's collection"})
		return
	}
	meta := rag.Metadata{
		DocID:           docID,
		FileName:        filepath.Base(file.Filename),
		Description:     doc.Description,
		Authors:         doc.Authors,
		UserName:        u.Name,
		UserID:          doc.UserID,
		PageCount:       inspected.PageCount,
		IsResearchPaper: doc.IsResearchPaper,
		Collection:      doc.Collection,
		CollectionID:    collectionID,
		ContentHash:     contentHash,
		BlobName:        blobName,
		AttachExisting:  true,

		StorageReservation: reservation,
	}
	jobID, err := rag.SubmitJob(tmpPath, meta)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create processing job"})
		return
	}
	submitted = true
	logging.Ctx(c.Request.Context()).Infof("[attach-pdf] enqueued job %s attaching %q to doc %s (user=%s)", jobID, logsafe.Ref(meta.FileName), docID, logsafe.User(u.Email))
	c.JSON(http.StatusAccepted, gin.H{"job_id": jobID, "doc_id": docID})
}

// saveAndHash writes an uploaded file to dst and returns its SHA-256, in one
// pass over the bytes.
func saveAndHash(fh *multipart.FileHeader, dst string) (string, error) {
	src, err := fh.Open()
	if err != nil {
		return "", err
	}
	defer src.Close()
	out, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(src, maxUploadBytes+1)); err != nil {
		out.Close()
		os.Remove(dst)
		return "", err
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
