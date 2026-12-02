package user

import (
	"github.com/Jumpst3r/amberglow/backend/staging"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobevents"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

// ZoteroImportJobType is the jobs.type value the ingestion-worker watches
// for. Kept here (not in the zotero package) so the api binary doesn't
// pull the worker package into its dependency graph.
const ZoteroImportJobType = "zotero-import"

// maxZoteroImportBytes caps the size of a Zotero export upload. Exports
// containing many full-text PDFs can be large, so the limit is set well
// above the per-PDF cap; gin spills above MaxMultipartMemory to disk so
// the API tier never holds the whole archive in memory.
//
// The ceiling is the compressed archive, but what constrains it is the
// unpacked size: the worker extracts into $TMPDIR, which is a 2g tmpfs on the
// self-hosted deployment, and safearchive.DefaultLimits caps one extraction at
// 1.5 GiB (TR-005). 768 MB of PDFs — already-compressed bytes, so the zip is
// close to its unpacked size — leaves room under that budget. Raising this
// means raising both the extraction budget and the tmpfs with it.
const maxZoteroImportBytes = 768 << 20 // 768 MB

// importZoteroHandler is intentionally thin: it stages the uploaded
// archive in blob (or on shared local disk in dev) and enqueues a job
// for the ingestion-worker to actually unzip / parse / dispatch the
// per-PDF jobs. The heavy CPU+IO work runs in the worker container so
// the API tier stays responsive even for multi-GB exports.
//
// This route takes the whole archive in one request, so in production it
// only works up to the edge proxy's request size (100 MB on Cloudflare's
// lower plans). The web app sends exports in pieces instead, through the
// chunked routes in zotero_upload.go, which end in the same startZoteroImport.
func importZoteroHandler(c *gin.Context) {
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
	if file.Size > maxZoteroImportBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": zoteroTooLargeMessage})
		return
	}
	ext, ok := zoteroExportExt(file.Filename)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "expected a .zip or .rdf Zotero export"})
		return
	}
	// The archive is a floor, not a ceiling, on what the import will store —
	// the PDFs inside it come out larger than the zip. It is still worth
	// refusing here: an export that does not even fit compressed will not fit
	// unpacked, and catching it now saves an import that would stop partway.
	// The worker re-checks the limit per paper as it dispatches them.
	if !enforceStorageQuota(c, user.Email, file.Size) {
		return
	}

	opts, ok := parseZoteroImportOptions(c, user.Email, file.Filename, ext)
	if !ok {
		return
	}

	// Stream the upload through to disk so we never hold the full
	// archive in memory. The worker reads from blob (preferred) or the
	// durable file path; either way the upload stays out of the API
	// process's RSS after this handler returns.
	src, err := file.Open()
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to open uploaded file"})
		return
	}
	defer src.Close()

	importToken := uuid.New().String()
	stagedPath, err := zoteroStagedPath(importToken, ext)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to prepare staging directory"})
		return
	}
	out, err := os.Create(stagedPath)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create staging file"})
		return
	}
	if _, err := io.Copy(out, io.LimitReader(src, maxZoteroImportBytes)); err != nil {
		out.Close()
		os.Remove(stagedPath)
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save upload"})
		return
	}
	if err := out.Close(); err != nil {
		os.Remove(stagedPath)
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save upload"})
		return
	}

	// Hand the upload to blob storage when configured; otherwise leave
	// it on the shared upload disk and pass the path to the worker.
	blobName := ""
	filePathForWorker := stagedPath
	if blob.Enabled() {
		blobName = zoteroBlobName(importToken, ext)
		if uploadErr := blob.UploadFromFile(blobName, stagedPath); uploadErr != nil {
			logging.Ctx(c.Request.Context()).Warnf("import-zotero: blob upload failed for %q: %v; falling back to local file", file.Filename, uploadErr)
			blobName = ""
		} else {
			// Once the bytes are in blob the local copy is no longer
			// needed — the worker reads from blob.
			os.Remove(stagedPath)
			filePathForWorker = ""
		}
	}

	startZoteroImport(c, user.Email, user.Name, opts, blobName, filePathForWorker)
}

// zoteroTooLargeMessage is the refusal for an export over maxZoteroImportBytes.
const zoteroTooLargeMessage = "file exceeds maximum allowed size (768 MB). Export a few sub-collections at a time instead."

// zoteroExportExt returns the lower-cased extension of an accepted export
// file name (.zip or .rdf).
func zoteroExportExt(name string) (string, bool) {
	ext := strings.ToLower(filepath.Ext(name))
	return ext, ext == ".zip" || ext == ".rdf"
}

// zoteroStagedPath is where an export waits on local disk for the worker.
func zoteroStagedPath(token, ext string) (string, error) {
	uploadDir := filepath.Join(os.TempDir(), "techno-rag-zotero-imports")
	if err := staging.EnsureDir(uploadDir); err != nil {
		return "", err
	}
	return filepath.Join(uploadDir, token+ext), nil
}

// zoteroBlobName is the blob an export waits in for the worker.
func zoteroBlobName(token, ext string) string {
	return "zotero-import-" + token + ext
}

// zoteroImportOptions are the import settings sent with an export.
type zoteroImportOptions struct {
	fileName        string
	ext             string
	collectionName  string
	collectionID    string
	autoFetch       bool
	keepCollections bool
	importNotes     bool
	review          bool
}

// parseZoteroImportOptions reads the import settings from the request's form
// and checks the target collection. On failure it has already answered.
func parseZoteroImportOptions(c *gin.Context, userID, fileName, ext string) (zoteroImportOptions, bool) {
	opts := zoteroImportOptions{
		fileName: fileName,
		ext:      ext,
		// Both default on; the dialog sends "false" to turn one off.
		autoFetch:       c.PostForm("auto_fetch") != "false",
		keepCollections: c.PostForm("keep_collections") != "false",
		importNotes:     c.PostForm("import_notes") != "false",
		// Review pauses the import after parsing so its owner can see what it
		// would add. Off unless asked for, so API clients keep the old flow.
		review:         c.PostForm("review") == "true",
		collectionName: c.PostForm("collection"),
	}
	if collectionID := c.PostForm("collection_id"); collectionID != "" {
		ok, err := db.UserHasCollectionAccess(userID, collectionID, "write")
		if err != nil || !ok {
			c.JSON(http.StatusForbidden, gin.H{"error": "no write access to this collection"})
			return opts, false
		}
		col, err := db.GetCollectionByID(collectionID)
		if err != nil || col == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
			return opts, false
		}
		opts.collectionID = col.ID
		opts.collectionName = ""
	}
	return opts, true
}

// startZoteroImport creates and queues the import job for an export already
// staged in blob (blobName) or on local disk (filePath), and answers 202 with
// the job id. On failure it removes the staged export and answers the error.
func startZoteroImport(c *gin.Context, userID, userName string, opts zoteroImportOptions, blobName, filePath string) {
	cleanup := func() {
		if blobName != "" {
			_ = blob.DeletePDF(blobName)
		}
		if filePath != "" {
			_ = os.Remove(filePath)
		}
	}

	// Check for stale running jobs that might block this import due to the
	// unique constraint idx_jobs_one_running_per_user_type. If a job has been
	// running for >30 minutes without updates, it's likely abandoned and we
	// can safely mark it as failed so a new import can proceed.
	abandoned, err := db.MarkStaleZoteroJobsAsAbandoned(userID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("import-zotero: check stale jobs for %s: %v", logsafe.User(userID), err)
		// Don't fail the import over a cleanup issue; the constraint error
		// will be caught when we try to create the job below.
	}
	// A bare UPDATE emits nothing, and an open stream no longer polls.
	for _, id := range abandoned {
		jobevents.Publish(jobevents.Event{UserID: userID, JobID: id, Type: ZoteroImportJobType, Status: "abandoned"})
	}

	job := jobs.R.StartMulti(ZoteroImportJobType, userID, map[string]any{
		"file_name":          opts.fileName,
		"ext":                opts.ext,
		"collection":         opts.collectionName,
		"collection_id":      opts.collectionID,
		"user_name":          userName,
		"blob_name":          blobName,
		"file_path":          filePath,
		"auto_fetch":         opts.autoFetch,
		"keep_collections":   opts.keepCollections,
		"import_notes":       opts.importNotes,
		"review":             opts.review,
		"stage":              "queued",
		"total_items":        0,
		"imported":           0,
		"with_pdf":           0,
		"fetched_pdf":        0,
		"references":         0,
		"skipped_duplicates": 0,
		"error_count":        0,
		"errors":             []string{},
	})
	if job == nil {
		// Best-effort cleanup of the staged upload.
		cleanup()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create import job—a previous import may still be running. Try again in a moment or check the job status"})
		return
	}
	if err := db.EnqueueZoteroImport(job.ID(), blobName, filePath); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("import-zotero: enqueue work item: %v", err)
		// Mark the job failed so it does not show up as stuck-running in the
		// UI, and clean up the staged upload that nothing will read now.
		job.Fail(err)
		cleanup()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to queue import"})
		return
	}
	workerwake.Notify()

	logging.Ctx(c.Request.Context()).Infof("import-zotero: queued job %s for %q (user=%s, blob=%t)",
		job.ID(), opts.fileName, logsafe.User(userID), blobName != "")
	c.JSON(http.StatusAccepted, gin.H{"job_id": job.ID()})
}

// zoteroImportListHandler returns active (queued/running) Zotero import
// jobs for the current user. The library itself now reads these from
// /api/user/jobs, which carries the same progress; this stays for API
// clients.
func zoteroImportListHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	rows, err := db.ListJobsByUserAndType(user.Email, ZoteroImportJobType, 20)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		if row.Status != "running" && row.Status != "queued" {
			continue
		}
		extra := row.Extra
		if extra == nil {
			extra = map[string]any{}
		}
		out = append(out, gin.H{
			"job_id":             row.ID,
			"status":             row.Status,
			"file_name":          extra["file_name"],
			"stage":              extra["stage"],
			"total_items":        extra["total_items"],
			"imported":           extra["imported"],
			"with_pdf":           extra["with_pdf"],
			"fetched_pdf":        extra["fetched_pdf"],
			"references":         extra["references"],
			"skipped_duplicates": extra["skipped_duplicates"],
			"error_count":        extra["error_count"],
			"started_at":         row.StartedAt,
		})
	}
	c.JSON(http.StatusOK, out)
}

// zoteroImportStatusHandler returns the current status of a Zotero import
// job (queued / running / completed / failed) along with progress
// counters so the UI can poll until it finishes.
func zoteroImportStatusHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	jobID := c.Param("jobId")
	if jobID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "job id is required"})
		return
	}

	row, err := db.GetJobByID(jobID)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	if row == nil || row.Type != ZoteroImportJobType {
		c.JSON(http.StatusNotFound, gin.H{"error": "job not found"})
		return
	}
	if row.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your job"})
		return
	}

	extra := row.Extra
	if extra == nil {
		extra = map[string]any{}
	}
	c.JSON(http.StatusOK, gin.H{
		"job_id":             row.ID,
		"status":             row.Status,
		"error":              row.ErrorMessage,
		"file_name":          extra["file_name"],
		"stage":              extra["stage"],
		"total_items":        extra["total_items"],
		"imported":           extra["imported"],
		"with_pdf":           extra["with_pdf"],
		"fetched_pdf":        extra["fetched_pdf"],
		"snapshot_pdf":       extra["snapshot_pdf"],
		"references":         extra["references"],
		"skipped_duplicates": extra["skipped_duplicates"],
		"error_count":        extra["error_count"],
		"errors":             extra["errors"],
		"missing_files":      extra["missing_files"],
		"missing":            extra["missing"],
	})
}

// zoteroImportConfirmHandler starts an import that paused on its preview.
func zoteroImportConfirmHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	jobID := c.Param("jobId")
	row, err := db.GetJobByID(jobID)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	if row == nil || row.Type != ZoteroImportJobType {
		c.JSON(http.StatusNotFound, gin.H{"error": "job not found"})
		return
	}
	if row.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your job"})
		return
	}
	if stage, _ := row.Extra["stage"].(string); row.Status != "paused" || stage != "awaiting_confirm" {
		c.JSON(http.StatusConflict, gin.H{"error": "this import is not waiting to be confirmed"})
		return
	}
	job := jobs.R.GetByID(jobID)
	if job == nil {
		job = jobs.R.Restore(*row)
	}
	job.SetExtraLocal("confirmed", true)
	job.SetExtraLocal("stage", "queued")
	job.PersistExtra()
	// "queued", not "running": only one running import per account is
	// allowed, and the worker flips it when it starts.
	job.SetStatus("queued")
	if err := db.UnholdZoteroImport(jobID); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to resume the import"})
		return
	}
	workerwake.Notify()
	c.JSON(http.StatusOK, gin.H{"status": "queued"})
}
