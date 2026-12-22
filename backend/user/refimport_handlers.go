package user

import (
	"encoding/json"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

// RefImportJobType mirrors refimport.JobType. Duplicated as a string so the
// api binary does not need to import the worker package.
const RefImportJobType = "refimport"

// maxRefImportBytes caps the .bib/.ris upload. Citation files are tiny
// (KB to a few MB); anything bigger is almost certainly an accidental
// upload of something else. A CSL-JSON export is a few times
// larger than the same library as BibTeX and still well under this.
const maxRefImportBytes = 64 << 20 // 64 MB

// maxRefImportPDFsBytes caps the optional companion PDFs zip. A library
// of a few hundred PDFs comfortably fits within this limit; we punt on
// anything larger to the existing Zotero flow. Sized to stay under the
// worker's extraction budget for the same reason as maxZoteroImportBytes.
const maxRefImportPDFsBytes = 768 << 20 // 768 MB

// importRefsHandler accepts a BibTeX or RIS file (and optionally a zip of
// referenced PDFs), stages them, and queues a refimport job. The actual
// parsing, dedup, and import run in the worker.
func importRefsHandler(c *gin.Context) {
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
	if file.Size > maxRefImportBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": "This reference file is over the 64 MB limit. Split it and import the parts."})
		return
	}
	ext := strings.ToLower(filepath.Ext(file.Filename))
	if ext != ".bib" && ext != ".bibtex" && ext != ".ris" && ext != ".json" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "That isn't a reference file. Choose a .bib, .ris or CSL-JSON (.json) file."})
		return
	}

	collectionName := c.PostForm("collection")
	collectionID := c.PostForm("collection_id")
	if collectionID != "" {
		ok, err := db.UserHasCollectionAccess(user.Email, collectionID, "write")
		if err != nil || !ok {
			c.JSON(http.StatusForbidden, gin.H{"error": msgNoWriteAccess})
			return
		}
		col, err := db.GetCollectionByID(collectionID)
		if err != nil || col == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": msgCollectionGone})
			return
		}
		collectionID = col.ID
		collectionName = ""
	}
	autoFetch, _ := strconv.ParseBool(c.PostForm("auto_fetch"))

	// Stage the bib/ris file.
	importToken := uuid.New().String()
	uploadDir := filepath.Join(os.TempDir(), "techno-rag-refimport")
	if err := staging.EnsureDir(uploadDir); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgImportFailed})
		return
	}
	// The optional companion PDFs zip is checked before anything is staged,
	// so a refusal leaves nothing behind.
	pdfFile, err := c.FormFile("pdfs")
	if err != nil {
		pdfFile = nil
	}
	if pdfFile != nil {
		if pdfFile.Size > maxRefImportPDFsBytes {
			c.JSON(http.StatusBadRequest, gin.H{"error": "The .zip of PDFs is over the 768 MB limit. Split it and import the parts."})
			return
		}
		if strings.ToLower(filepath.Ext(pdfFile.Filename)) != ".zip" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "The PDFs have to come as one .zip file."})
			return
		}
		// Only the PDFs count against storage: the reference file itself is
		// parsed into rows, and a paper it names but has no PDF for is a
		// metadata-only document that stores nothing. As with the Zotero
		// export, the worker re-checks per paper once the zip is open.
		if !enforceStorageQuota(c, user.Email, pdfFile.Size, 1) {
			return
		}
	}

	// Whatever is staged belongs to the queued import, which deletes it when
	// done. Until the import is queued, any way out deletes it here: nothing
	// else would ever find it.
	queued := false
	var stagedBlobs, stagedFiles []string
	defer func() {
		if queued {
			return
		}
		for _, b := range stagedBlobs {
			if err := blob.DeletePDF(b); err != nil {
				logging.Ctx(c.Request.Context()).Warnf("import-refs: removing staged blob %s: %v", b, err)
			}
		}
		for _, p := range stagedFiles {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				logging.Ctx(c.Request.Context()).Warnf("import-refs: removing staged file: %v", err)
			}
		}
	}()

	stagedPath := filepath.Join(uploadDir, importToken+ext)
	stagedFiles = append(stagedFiles, stagedPath)
	if err := saveUpload(file, stagedPath, maxRefImportBytes); err != nil {
		// The underlying error names host paths and filesystem state, which
		// belongs in the log and not in a response body.
		logging.Ctx(c.Request.Context()).Errorf("import-refs: staging %s failed: %v", importToken, err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": msgUploadFailed,
			"code":  "upload_staging_failed",
		})
		return
	}

	blobName := ""
	filePathForWorker := stagedPath
	if blob.Enabled() {
		blobName = "refimport-" + importToken + ext
		stagedBlobs = append(stagedBlobs, blobName)
		if uploadErr := blob.UploadFromFile(blobName, stagedPath); uploadErr != nil {
			logging.Ctx(c.Request.Context()).Warnf("import-refs: blob upload failed for %q: %v; falling back to local file", file.Filename, uploadErr)
			blobName = ""
		} else {
			os.Remove(stagedPath)
			filePathForWorker = ""
		}
	}

	// Optional: companion PDFs zip, checked above.
	pdfsBlob := ""
	pdfsPathForWorker := ""
	if pdfFile != nil {
		pdfsStaged := filepath.Join(uploadDir, importToken+"-pdfs.zip")
		stagedFiles = append(stagedFiles, pdfsStaged)
		if err := saveUpload(pdfFile, pdfsStaged, maxRefImportPDFsBytes); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("import-refs: staging pdfs zip %s failed: %v", importToken, err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": msgUploadFailed,
				"code":  "upload_staging_failed",
			})
			return
		}
		pdfsPathForWorker = pdfsStaged
		if blob.Enabled() {
			pdfsBlob = "refimport-pdfs-" + importToken + ".zip"
			stagedBlobs = append(stagedBlobs, pdfsBlob)
			if upErr := blob.UploadFromFile(pdfsBlob, pdfsStaged); upErr != nil {
				logging.Ctx(c.Request.Context()).Errorf("import-refs: pdfs blob upload failed: %v", upErr)
				pdfsBlob = ""
			} else {
				os.Remove(pdfsStaged)
				pdfsPathForWorker = ""
			}
		}
	}

	job := jobs.R.StartMulti(RefImportJobType, user.Email, map[string]any{
		"file_name":     file.Filename,
		"ext":           ext,
		"collection":    collectionName,
		"collection_id": collectionID,
		"user_name":     user.Name,
		"blob_name":     blobName,
		"file_path":     filePathForWorker,
		"auto_fetch":    autoFetch,
		"stage":         "queued",
		"total_items":   0,
		"imported":      0,
		"skipped":       0,
		"replaced":      0,
		"merged":        0,
		"failed":        0,
		"errors":        []string{},
	})
	if job == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgImportFailed})
		return
	}

	if err := db.EnqueueRefImport(job.ID(), blobName, filePathForWorker, pdfsBlob, pdfsPathForWorker); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("import-refs: enqueue work item: %v", err)
		job.Fail(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgImportFailed})
		return
	}
	queued = true
	workerwake.Notify()

	logging.Ctx(c.Request.Context()).Infof("import-refs: queued job %s for %q (user=%s, blob=%t, pdfs=%t)",
		job.ID(), file.Filename, logsafe.User(user.Email), blobName != "", pdfsBlob != "" || pdfsPathForWorker != "")
	c.JSON(http.StatusAccepted, gin.H{"job_id": job.ID()})
}

// refImportStatusHandler returns the current state of a refimport job.
// During the awaiting_review stage it inlines the parsed entries (and
// their duplicate matches) so the UI can render the resolution wizard
// without a second round-trip.
func refImportStatusHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	jobID := c.Param("jobId")
	if jobID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msgImportGone})
		return
	}
	row, err := db.GetJobByID(jobID)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgImportUnread})
		return
	}
	if row == nil || row.Type != RefImportJobType {
		c.JSON(http.StatusNotFound, gin.H{"error": msgImportGone})
		return
	}
	if row.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": msgImportGone})
		return
	}

	extra := row.Extra
	if extra == nil {
		extra = map[string]any{}
	}
	resp := gin.H{
		"job_id":      row.ID,
		"status":      row.Status,
		"error":       row.ErrorMessage,
		"file_name":   extra["file_name"],
		"stage":       extra["stage"],
		"total_items": extra["total_items"],
		"imported":    extra["imported"],
		"skipped":     extra["skipped"],
		"replaced":    extra["replaced"],
		"merged":      extra["merged"],
		"failed":      extra["failed"],
		"errors":      extra["errors"],
	}

	stage, _ := extra["stage"].(string)
	if stage == "awaiting_review" || stage == "matching" {
		entries, err := db.ListRefImportEntriesByJob(jobID)
		if err == nil {
			resp["entries"] = serializeEntries(entries)
		}
	}

	c.JSON(http.StatusOK, resp)
}

type resolutionInput struct {
	EntryID string            `json:"entry_id"`
	Action  string            `json:"action"`
	Fields  map[string]string `json:"fields,omitempty"`
}

type resolveBody struct {
	Resolutions []resolutionInput `json:"resolutions"`
}

// refImportResolveHandler records the user's per-entry resolution choices
// and unblocks the worker. The handler validates ownership, persists the
// resolutions, and clears the worker's claim so the next claim cycle
// picks the job up in the awaiting_review branch.
func refImportResolveHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	jobID := c.Param("jobId")
	if jobID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msgImportGone})
		return
	}
	row, err := db.GetJobByID(jobID)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgImportUnread})
		return
	}
	if row == nil || row.Type != RefImportJobType {
		c.JSON(http.StatusNotFound, gin.H{"error": msgImportGone})
		return
	}
	if row.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": msgImportGone})
		return
	}

	var body resolveBody
	if err := c.BindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": msgBadRequest})
		return
	}
	for _, r := range body.Resolutions {
		if !validResolution(r.Action) {
			c.JSON(http.StatusBadRequest, gin.H{"error": msgBadRequest})
			return
		}
		entry, err := db.GetRefImportEntry(r.EntryID)
		if err != nil || entry == nil || entry.JobID != jobID {
			c.JSON(http.StatusNotFound, gin.H{"error": "One of these entries is no longer part of this import. Reload the page and try again."})
			return
		}
		var fieldsJSON json.RawMessage
		if r.Action == "merge" && len(r.Fields) > 0 {
			fieldsJSON, _ = json.Marshal(filterMergeFields(r.Fields))
		}
		if err := db.SetRefImportEntryResolution(r.EntryID, r.Action, fieldsJSON); err != nil {
			_ = c.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Your choices couldn't be saved. Please try again in a moment."})
			return
		}
	}

	// Releasing the claim is idempotent — the worker pause path already
	// did this, but doing it here too makes the resolve handler safe to
	// call even if the worker is still mid-pause-write.
	if err := db.UnholdRefImport(jobID); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("refimport-resolve: release hold %s: %v", jobID, err)
	}
	workerwake.Notify()

	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// ── helpers ────────────────────────────────────────────────────────────

func validResolution(a string) bool {
	switch a {
	case "skip", "replace", "merge", "keep_both":
		return true
	}
	return false
}

// filterMergeFields keeps only fields the underlying UpdateDocumentFields
// helper accepts. Anything else is dropped silently to keep the API
// permissive of UI changes — extra payload fields don't error out.
func filterMergeFields(in map[string]string) map[string]string {
	allowed := map[string]bool{
		"description": true, "authors": true, "version": true,
		"collection": true, "pub_year": true, "venue": true,
		"doi": true, "abstract": true, "publisher": true,
		"volume": true, "number": true, "pages": true,
	}
	out := map[string]string{}
	for k, v := range in {
		if allowed[k] {
			out[k] = v
		}
	}
	return out
}

func serializeEntries(entries []db.RefImportEntry) []gin.H {
	out := make([]gin.H, 0, len(entries))
	for _, e := range entries {
		row := gin.H{
			"id":          e.ID,
			"entry_index": e.EntryIndex,
			"parsed":      json.RawMessage(e.Parsed),
			"status":      e.Status,
		}
		if len(e.Matches) > 0 {
			row["matches"] = json.RawMessage(e.Matches)
		}
		if e.Resolution.Valid {
			row["resolution"] = e.Resolution.String
		}
		if len(e.ResolvedFields) > 0 {
			row["resolved_fields"] = json.RawMessage(e.ResolvedFields)
		}
		if e.DocumentID.Valid {
			row["document_id"] = e.DocumentID.String
		}
		if e.ErrorMessage != "" {
			row["error"] = e.ErrorMessage
		}
		out = append(out, row)
	}
	return out
}

// saveUpload streams the multipart upload to disk with a hard cap so the
// handler never holds a multi-GB body in memory.
func saveUpload(file *multipart.FileHeader, dest string, limit int64) error {
	src, err := file.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(src, limit)); err != nil {
		out.Close()
		os.Remove(dest)
		return err
	}
	return out.Close()
}
