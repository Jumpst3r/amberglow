package refimport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
	"github.com/Jumpst3r/amberglow/backend/parserexec"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/safearchive"
)

const (
	pollInterval        = 2 * time.Second
	maintenanceInterval = 30 * time.Second
	staleClaimTimeout   = 30 * time.Minute
)

var running sync.Once

// StartWorker starts the import loops; calling it again is a no-op.
func StartWorker() {
	running.Do(func() {
		logging.Infof("[refimport-worker] starting")
		for slot := range importSlots {
			logging.GoForever("refimport.pollLoop", func() { pollLoop(slot) })
		}
		logging.GoForever("refimport.maintenanceLoop", func() { maintenanceLoop() })
	})
}

// importSlots is how many imports one worker process runs at once. An account
// has one import running at a time (db.ClaimRefImportBatch), so a long one
// holds one slot and other accounts' imports run in the rest.
const importSlots = 2

func pollLoop(slot int) {
	host, _ := os.Hostname()
	if host == "" {
		host = "worker"
	}
	pid := strconv.Itoa(os.Getpid())
	claimID := host + "-" + pid + "-refimport-" + strconv.Itoa(slot)

	for {
		items, err := db.ClaimRefImportBatch(1, claimID)
		if err != nil {
			logging.Errorf("[refimport-worker] claim: %v", err)
			time.Sleep(pollInterval)
			continue
		}
		if len(items) == 0 {
			time.Sleep(pollInterval)
			continue
		}
		processImport(items[0])
	}
}

func maintenanceLoop() {
	for {
		time.Sleep(maintenanceInterval)
		if n, err := db.ReclaimStaleRefImport(staleClaimTimeout); err != nil {
			logging.Errorf("[refimport-worker] reclaim stale: %v", err)
		} else if n > 0 {
			logging.Infof("[refimport-worker] reclaimed %d stale claim(s)", n)
		}
	}
}

// processImport drives one refimport job through its full lifecycle:
// parse → match → (pause for user resolution) → import. The worker keeps
// the queue row in place across the awaiting_review pause so a second
// claim picks the same job up again after the user posts resolutions.
func processImport(item db.RefImportQueueItem) {
	defer recoverImport(item.JobID)
	row, err := db.GetJobByID(item.JobID)
	if err != nil || row == nil {
		logging.Errorf("[refimport-worker] job %s not found: %v", item.JobID, err)
		_ = db.DeleteRefImportItem(item.JobID)
		return
	}
	if row.Type != JobType {
		logging.Infof("[refimport-worker] job %s wrong type %q", item.JobID, row.Type)
		_ = db.DeleteRefImportItem(item.JobID)
		return
	}
	if jobs.IsTerminalStatus(row.Status) || row.Status == "abandoned" {
		// Cancelled, possibly while held for review: nothing more to do but
		// clear its queue row and staged files.
		_ = db.DeleteRefImportItem(item.JobID)
		cleanupUpload(item)
		return
	}
	job := jobs.R.GetByID(item.JobID)
	if job == nil {
		job = jobs.R.Restore(*row)
	}
	if item.StaleClaims >= db.MaxImportStaleClaims {
		// It took its worker down (or hung it) every time it was tried.
		logging.Errorf("[refimport-worker] job %s: claim went stale %d times; giving up", item.JobID, item.StaleClaims)
		failAndCleanup(item, job, jobs.Public("this import stopped partway several times, so it was cancelled; try importing fewer references at a time", nil))
		return
	}

	stage := strFromExtra(row.Extra, "stage")
	switch stage {
	case "awaiting_review":
		// Returning from a pause — confirm the user has finished resolving
		// before doing any more work.
		if holdForReview(item.JobID) {
			// Not ready yet: held until the next resolution arrives.
			return
		}
		if cancelled(item.JobID) {
			_ = db.DeleteRefImportItem(item.JobID)
			cleanupUpload(item)
			return
		}
		runImporting(item, row, job, countersFromExtra(row.Extra))
		return
	default:
		runParseAndMatch(item, row, job)
	}
}

// runParseAndMatch handles the first half of the lifecycle: stage upload,
// parse, run dedup, persist refimport_entries. Pauses on awaiting_review
// when any entry has matches; otherwise continues straight to importing.
func runParseAndMatch(item db.RefImportQueueItem, row *db.JobRow, job *jobs.Job) {
	job.SetStatus("running")
	job.SetExtra("stage", "loading")

	uploadPath, cleanupTemp, err := stageUploadLocally(item, row.Extra)
	if cleanupTemp != nil {
		defer cleanupTemp()
	}
	if err != nil {
		failAndCleanup(item, job, fmt.Errorf("load upload: %w", err))
		return
	}

	pdfsRoot, cleanupPDFs, err := stagePDFsArchive(item, row.Extra)
	if cleanupPDFs != nil {
		defer cleanupPDFs()
	}
	if err != nil {
		logging.Warnf("[refimport-worker] pdfs archive (job %s): %v — continuing without local PDFs", item.JobID, err)
		pdfsRoot = ""
	}

	raw, err := os.ReadFile(uploadPath)
	if err != nil {
		failAndCleanup(item, job, fmt.Errorf("read upload: %w", err))
		return
	}

	job.SetExtra("stage", "parsing")
	ext := strings.ToLower(strFromExtra(row.Extra, "ext"))
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(uploadPath))
	}

	var entries []RefEntry
	switch ext {
	case ".bib", ".bibtex":
		entries = ParseBibtex(string(raw))
	case ".ris":
		entries = ParseRIS(string(raw))
	case ".json":
		parsed, err := ParseCSLJSON(string(raw))
		if err != nil {
			failAndCleanup(item, job, jobs.Public("this .json file is not a CSL-JSON export", nil))
			return
		}
		entries = parsed
	default:
		failAndCleanup(item, job, jobs.Public(fmt.Sprintf("unsupported file type %q", ext), nil))
		return
	}
	if len(entries) == 0 {
		failAndCleanup(item, job, jobs.Public("no entries could be read from this file", nil))
		return
	}
	// Checked before a row is written for any of them: one import is held to
	// a number of entries, so a huge file cannot fill the database.
	if err := db.CheckImportEntries(row.UserID, len(entries)); err != nil {
		failAndCleanup(item, job, jobs.Public(err.Error(), nil))
		return
	}

	job.SetExtra("total_items", len(entries))
	job.SetExtra("stage", "matching")

	conflicts := 0
	for i, e := range entries {
		// If we have a local PDF candidate, compute its hash so the
		// content-hash dedup signal can fire.
		contentHash := ""
		if e.AttachmentPath != "" && pdfsRoot != "" {
			if p := resolveAttachment(pdfsRoot, e.AttachmentPath); p != "" {
				if h, err := hashFileSHA256(p); err == nil {
					contentHash = h
				}
			}
		}
		matches, err := FindDuplicates(e, contentHash, row.UserID)
		if err != nil {
			logging.Errorf("[refimport-worker] dedup entry %d (job %s): %v", i, item.JobID, err)
		}
		parsedJSON, _ := json.Marshal(e)
		entryID, err := db.InsertRefImportEntry(item.JobID, i, parsedJSON)
		if err != nil {
			logging.Errorf("[refimport-worker] insert entry %d (job %s): %v", i, item.JobID, err)
			continue
		}
		if len(matches) > 0 {
			matchesJSON, _ := json.Marshal(matches)
			if err := db.SetRefImportEntryMatches(entryID, matchesJSON); err != nil {
				logging.Errorf("[refimport-worker] set matches %s: %v", entryID, err)
			}
			conflicts++
		}
		job.SetProgress(i+1, len(entries), "")
	}

	if conflicts > 0 {
		// The owner is asked about the duplicates at once, and the entries
		// that are new to the library are added while they decide: holding
		// those back until every duplicate is settled would leave nothing
		// in the library for as long as the review sits unanswered.
		job.SetExtra("stage", "awaiting_review")
		job.SetExtra("conflict_count", conflicts)
		job.PersistExtra()
		logging.Infof("[refimport-worker] job %s: %d conflict(s) need review; importing the new entries meanwhile", item.JobID, conflicts)

		c := &importCounters{}
		if rows, err := db.ListRefImportEntriesByJob(item.JobID); err != nil {
			logging.Errorf("[refimport-worker] list entries %s: %v", item.JobID, err)
		} else {
			run := newImportRun(item, row, job, pdfsRoot)
			run.importEntries(rows, func(e db.RefImportEntry) bool { return len(e.Matches) == 0 }, c, false)
		}

		if !holdForReview(item.JobID) {
			// Answered (or cancelled) while the new entries went in: carry
			// on with this claim rather than wait for the next one.
			if cancelled(item.JobID) {
				_ = db.DeleteRefImportItem(item.JobID)
				cleanupUpload(item)
				return
			}
			runImporting(item, row, job, c)
			return
		}
		logging.Infof("[refimport-worker] job %s paused: %d conflict(s) need review", item.JobID, conflicts)
		return
	}

	// No conflicts — proceed straight to importing.
	runImporting(item, row, job, &importCounters{})
}

// holdForReview parks a job whose duplicates are still unanswered, and
// reports whether it did (or otherwise left the job for a later poll). It
// does not when every duplicate has been answered or the job was cancelled
// since. An answer can land while the hold is being written (the resolve
// handler unholds before the hold is in), so it looks once more afterwards
// and lifts the hold itself: the job is never left parked with nothing left
// to wait for.
func holdForReview(jobID string) bool {
	settled, err := reviewSettled(jobID)
	if err != nil {
		logging.Errorf("[refimport-worker] count unresolved %s: %v", jobID, err)
		// Tried again on the next poll.
		_ = db.ReleaseRefImportClaim(jobID)
		return true
	}
	if settled {
		return false
	}
	if err := db.HoldRefImport(jobID); err != nil {
		logging.Errorf("[refimport-worker] hold %s: %v", jobID, err)
	}
	if settled, err := reviewSettled(jobID); err != nil || settled {
		// The claim is already released: the next poll picks it up again.
		if err := db.UnholdRefImport(jobID); err != nil {
			logging.Errorf("[refimport-worker] unhold %s: %v", jobID, err)
		}
	}
	return true
}

// reviewSettled reports whether nothing is left for the owner to answer:
// every duplicate has a resolution, or the job was cancelled.
func reviewSettled(jobID string) (bool, error) {
	if cancelled(jobID) {
		return true, nil
	}
	n, err := db.CountUnresolvedRefImportEntries(jobID)
	return n == 0, err
}

// cancelled reports whether the job has been stopped by its owner.
func cancelled(jobID string) bool {
	row, err := db.GetJobByID(jobID)
	return err == nil && row != nil && (jobs.IsTerminalStatus(row.Status) || row.Status == "abandoned")
}

// importCounters is the running tally of an import, persisted on the job
// after every entry so the tray can show it while the import runs.
type importCounters struct {
	imported, skipped, replaced, merged, failed int
	// withPDF and references split the papers added (imported or replaced)
	// by whether a PDF went with them; fetchedPDF of withPDF were fetched
	// as open-access copies.
	withPDF, fetchedPDF, references int
	errors                          []string
}

// countersFromExtra picks up the tally a paused import persisted before it
// stopped for review.
func countersFromExtra(extra map[string]any) *importCounters {
	return &importCounters{
		imported:   intFromExtra(extra, "imported"),
		skipped:    intFromExtra(extra, "skipped"),
		replaced:   intFromExtra(extra, "replaced"),
		merged:     intFromExtra(extra, "merged"),
		failed:     intFromExtra(extra, "failed"),
		withPDF:    intFromExtra(extra, "with_pdf"),
		fetchedPDF: intFromExtra(extra, "fetched_pdf"),
		references: intFromExtra(extra, "references"),
		errors:     stringsFromExtra(extra, "errors"),
	}
}

// added counts a paper put in the library, by whether its PDF came with it.
func (c *importCounters) added(pdf pdfOutcome) {
	switch pdf {
	case pdfFetched:
		c.withPDF++
		c.fetchedPDF++
	case pdfAttached:
		c.withPDF++
	default:
		c.references++
	}
}

func (c *importCounters) addError(s string) {
	if len(c.errors) < 50 {
		c.errors = append(c.errors, s)
	}
}

// importRun is what walking the entries of one import needs.
type importRun struct {
	item           db.RefImportQueueItem
	job            *jobs.Job
	pdfsRoot       string
	userID         string
	userName       string
	collectionName string
	collectionID   string
	autoFetch      bool
	// One budget for the whole import: entries are handed to the ingestion
	// pipeline faster than they come out of it, so the storage limit has to
	// be applied against what this import has already committed as well as
	// against what is recorded against the account.
	budget *db.StorageBudget
	// Every log line about this import carries job_id, job_type and
	// user_ref, so one filter on job_id shows the whole run.
	logCtx logging.Logger
}

func newImportRun(item db.RefImportQueueItem, row *db.JobRow, job *jobs.Job, pdfsRoot string) *importRun {
	return &importRun{
		item:           item,
		job:            job,
		pdfsRoot:       pdfsRoot,
		userID:         row.UserID,
		userName:       strFromExtra(row.Extra, "user_name"),
		collectionName: strFromExtra(row.Extra, "collection"),
		collectionID:   strFromExtra(row.Extra, "collection_id"),
		autoFetch:      boolFromExtra(row.Extra, "auto_fetch"),
		budget:         db.NewStorageBudget(row.UserID),
		logCtx:         logging.Ctx(job.Context(context.Background())),
	}
}

// runImporting walks every entry, applies the user's resolution, and
// dispatches imports through the rag pipeline. Always runs on a freshly
// re-claimed job so we hold the lock for the whole import phase. Entries
// already handled (the new ones, added while the duplicates were reviewed)
// are passed over; c carries their tally.
func runImporting(item db.RefImportQueueItem, row *db.JobRow, job *jobs.Job, c *importCounters) {
	defer func() {
		if err := db.DeleteRefImportItem(item.JobID); err != nil {
			logging.Errorf("[refimport-worker] delete queue row %s: %v", item.JobID, err)
		}
		cleanupUpload(item)
	}()

	pdfsRoot, cleanupPDFs, err := stagePDFsArchive(item, row.Extra)
	if cleanupPDFs != nil {
		defer cleanupPDFs()
	}
	if err != nil {
		logging.Warnf("[refimport-worker] pdfs archive (job %s): %v — continuing without local PDFs", item.JobID, err)
		pdfsRoot = ""
	}

	job.SetExtra("stage", "importing")

	rows, err := db.ListRefImportEntriesByJob(item.JobID)
	if err != nil {
		failAndCleanup(item, job, fmt.Errorf("list entries: %w", err))
		return
	}

	run := newImportRun(item, row, job, pdfsRoot)
	if !run.importEntries(rows, func(db.RefImportEntry) bool { return true }, c, true) {
		run.logCtx.Infof("[refimport-worker] job %s cancelled after imported=%d replaced=%d merged=%d",
			item.JobID, c.imported, c.replaced, c.merged)
		return
	}

	job.SetExtra("stage", "completed")
	job.PersistExtra()
	job.Complete("completed")
	done := run.logCtx.Infof
	if c.failed > 0 {
		done = run.logCtx.Warnf
	}
	done("[refimport-worker] job %s done: total=%d imported=%d skipped=%d replaced=%d merged=%d failed=%d with_pdf=%d references=%d",
		item.JobID, len(rows), c.imported, c.skipped, c.replaced, c.merged, c.failed, c.withPDF, c.references)
}

// importEntries handles each entry still pending that want selects, applying
// the owner's resolution to those that matched a paper in the library, and
// persists the tally after each one. showProgress moves the job's progress
// bar; the entries added while a review is open leave it alone. It stops, and
// returns false, when the owner cancels the import: the papers already added
// stay.
func (r *importRun) importEntries(rows []db.RefImportEntry, want func(db.RefImportEntry) bool, c *importCounters, showProgress bool) bool {
	// entryFailed records one entry that could not be imported. The job's
	// own errors list is capped at 50 for the UI and the entry row is only in
	// the database, so this log line is the one complete record of every
	// failure and why.
	entryFailed := func(e db.RefImportEntry, resolution, title string, err error) {
		c.failed++
		if title != "" {
			c.addError(fmt.Sprintf("%s: %v", title, err))
		} else {
			c.addError(fmt.Sprintf("entry %d: %v", e.EntryIndex, err))
		}
		r.logCtx.Errorf("[refimport-worker] job %s entry %d (%s) %q failed: %v",
			r.item.JobID, e.EntryIndex, resolution, title, err)
		if dbErr := db.MarkRefImportEntryDone(e.ID, "failed", "", err.Error()); dbErr != nil {
			r.logCtx.Errorf("[refimport-worker] job %s entry %d: record failure: %v", r.item.JobID, e.EntryIndex, dbErr)
		}
	}

	for i, e := range rows {
		if e.Status != "" && e.Status != "pending" {
			// Handled already, before the review was answered.
			if showProgress {
				r.job.SetProgress(i+1, len(rows), "")
			}
			continue
		}
		if !want(e) {
			continue
		}
		if cancelled(r.item.JobID) {
			return false
		}
		r.importOne(e, c, entryFailed)
		if showProgress {
			r.job.SetProgress(i+1, len(rows), "")
		}
		persistCounters(r.job, len(rows), c)
	}
	return true
}

func (r *importRun) importOne(e db.RefImportEntry, c *importCounters, entryFailed func(db.RefImportEntry, string, string, error)) {
	var entry RefEntry
	if err := json.Unmarshal(e.Parsed, &entry); err != nil {
		entryFailed(e, "parse", "", fmt.Errorf("parse: %w", err))
		return
	}

	resolution := ""
	if e.Resolution.Valid {
		resolution = e.Resolution.String
	}
	// "skip" is also the implicit choice when the user never resolved
	// the entry but it had no matches; new entries always run "import".
	if len(e.Matches) == 0 {
		resolution = "import"
	}

	switch resolution {
	case "skip":
		c.skipped++
		_ = db.MarkRefImportEntryDone(e.ID, "skipped", "", "")
	case "replace":
		docID, pdf, err := addEntry(entry, r.pdfsRoot, r.autoFetch, r.userID, r.userName, r.collectionName, r.collectionID, r.budget)
		if err != nil {
			entryFailed(e, resolution, entry.Title, err)
			return
		}
		// Delete the existing matched documents only after the new one
		// is queued, so a failed import leaves them where they were.
		deleteMatchedDocs(e.Matches, r.userID)
		c.replaced++
		c.added(pdf)
		_ = db.MarkRefImportEntryDone(e.ID, "imported", docID, "")
	case "merge":
		if err := mergeIntoExisting(entry, e); err != nil {
			entryFailed(e, resolution, entry.Title, err)
			return
		}
		c.merged++
		_ = db.MarkRefImportEntryDone(e.ID, "imported", "", "")
	case "keep_both", "import":
		docID, pdf, err := addEntry(entry, r.pdfsRoot, r.autoFetch, r.userID, r.userName, r.collectionName, r.collectionID, r.budget)
		if err != nil {
			entryFailed(e, resolution, entry.Title, err)
			return
		}
		c.imported++
		c.added(pdf)
		_ = db.MarkRefImportEntryDone(e.ID, "imported", docID, "")
	default:
		// Treat unresolved-but-with-matches entries as skip for safety.
		c.skipped++
		_ = db.MarkRefImportEntryDone(e.ID, "skipped", "", "no resolution")
	}
}

// addEntry adds one entry to the library; tests replace it to follow the
// order entries are added in without running the ingestion pipeline.
var addEntry = importEntry

// pdfOutcome says whether an added paper came with its PDF.
type pdfOutcome int

const (
	// pdfNone: added as a reference, with no PDF.
	pdfNone pdfOutcome = iota
	// pdfAttached: the PDF came with the import.
	pdfAttached
	// pdfFetched: an open-access copy was fetched for it.
	pdfFetched
)

// importEntry stages a PDF (from the upload, or via auto-fetch) and hands
// it off to the existing rag pipeline. Returns the new document ID and
// whether its PDF went with it.
// When no PDF can be obtained we still create a metadata-only document
// row so the user sees the entry in their library; the standard pipeline
// is skipped because there is nothing to chunk.
func importEntry(e RefEntry, pdfsRoot string, autoFetch bool, userID, userName, collectionName, collectionID string, budget *db.StorageBudget) (string, pdfOutcome, error) {
	// The import can outlive the importer's write access to the collection
	// it was started in (a review can wait indefinitely): what it adds after
	// that stays in their own library, unfiled.
	if collectionID != "" && !db.MayFileInto(userID, collectionID) {
		collectionID, collectionName = "", ""
	}
	pdfPath := ""
	outcome := pdfNone
	if e.AttachmentPath != "" && pdfsRoot != "" {
		pdfPath = resolveAttachment(pdfsRoot, e.AttachmentPath)
		if pdfPath != "" {
			outcome = pdfAttached
		}
	}
	if pdfPath == "" && autoFetch {
		if p := tryFetchPDF(e, userID); p != "" {
			pdfPath = p
			outcome = pdfFetched
			defer os.Remove(pdfPath)
		}
	}

	// Every entry is a document row: it needs room under the document cap
	// and for its record, whether or not a PDF follows.
	if err := budget.ReserveDocument(); err != nil {
		return "", pdfNone, err
	}
	// The row goes in first, with everything the file says about the paper,
	// so it cites and exports at once, and the PDF is then ingested into this
	// same row. Written after the PDF job was submitted, the metadata could
	// arrive before the pipeline created the row and update nothing.
	docID, colID, colPath, err := insertMetadataOnlyDoc(e, userID, userName, collectionName, collectionID)
	if err != nil {
		return "", pdfNone, err
	}
	// The row went in hidden (ImportStateWriting) and is whole now. A paper
	// with a PDF on its way shows at once, marked as such; one without is
	// shown once its enrichment has filled it in.
	settle := func(state string) {
		if err := db.SetDocumentImportState(docID, state); err != nil {
			logging.Errorf("[refimport-worker] settle import state of %s: %v", docID, err)
		}
	}
	if pdfPath == "" {
		rag.EnrichReference(docID, userID)
		settle("")
		return docID, pdfNone, nil
	}
	// Before the job is submitted, so a quick ingest's attach (which clears
	// the mark) cannot land first and be overwritten.
	settle(db.ImportStatePDFPending)
	if err := dispatchWithPDF(docID, e, pdfPath, userID, userName, colPath, colID, budget); err != nil {
		// The paper stays as a reference; the PDF can be attached later.
		logging.Warnf("[refimport-worker] doc %s kept without its PDF: %v", docID, err)
		settle("")
		rag.EnrichReference(docID, userID)
		return docID, pdfNone, nil
	}
	return docID, outcome, nil
}

func dispatchWithPDF(docID string, e RefEntry, pdfPath, userID, userName, collectionPath, collectionID string, budget *db.StorageBudget) error {
	contentHash, err := hashFileSHA256(pdfPath)
	if err != nil {
		return fmt.Errorf("hash: %w", err)
	}
	if existing, err := db.FindDocumentByHashAndUser(contentHash, userID); err == nil && existing != nil && existing.ID != docID {
		return fmt.Errorf("that PDF is already in the library as another paper")
	}
	// Charged before the PDF is staged and uploaded — a paper that will not
	// fit is not worth copying twice to find that out.
	if fi, statErr := os.Stat(pdfPath); statErr == nil {
		if err := budget.Reserve(fi.Size()); err != nil {
			return err
		}
	}
	uploadDir := filepath.Join(os.TempDir(), "techno-rag-uploads")
	if err := staging.EnsureDir(uploadDir); err != nil {
		return fmt.Errorf("prepare upload dir: %w", err)
	}
	stagedPath := filepath.Join(uploadDir, uuid.New().String()+".pdf")
	if err := copyFile(pdfPath, stagedPath); err != nil {
		return fmt.Errorf("stage pdf: %w", err)
	}

	blobName := ""
	if blob.Enabled() {
		blobName = blob.BlobName(docID)
		if err := blob.UploadFromFile(blobName, stagedPath); err != nil {
			logging.Warnf("[refimport-worker] blob upload doc %s: %v; falling back to file_path", docID, err)
			blobName = ""
		}
	}

	meta := rag.Metadata{
		DocID:           docID,
		FileName:        pickFileName(e, pdfPath),
		Description:     e.Title,
		Authors:         e.AuthorsString(),
		UserName:        userName,
		UserID:          userID,
		PageCount:       countPDFPagesQuick(stagedPath),
		IsResearchPaper: looksLikeResearchPaper(e),
		Collection:      collectionPath,
		CollectionID:    collectionID,
		ContentHash:     contentHash,
		BlobName:        blobName,
		ImportedVia:     "refimport",
		AttachExisting:  true,
	}
	if _, err := rag.SubmitJob(stagedPath, meta); err != nil {
		os.Remove(stagedPath)
		return fmt.Errorf("submit job: %w", err)
	}
	return nil
}

func insertMetadataOnlyDoc(e RefEntry, userID, userName, collectionName, collectionID string) (docID, colID, colPath string, err error) {
	docID = uuid.New().String()
	doc := &db.Document{
		ID:              docID,
		FileName:        sanitizeFileName(firstNonEmpty(e.Title, "untitled")) + ".bib",
		Description:     e.Title,
		Authors:         e.AuthorsString(),
		UserName:        userName,
		UserID:          userID,
		IsResearchPaper: looksLikeResearchPaper(e),
		Collection:      collectionName,
		SourceURL:       e.URL,
		ImportedVia:     "refimport",
		// Out of the library list until every field below is written.
		ImportState: db.ImportStateWriting,
	}
	if err := db.InsertDocument(doc); err != nil {
		return "", "", "", err
	}
	colPath = collectionName
	// A reference with no PDF still belongs to the collection it was imported
	// into: every collection-scoped read (the library, the counts, a share)
	// works from collection_id, so a row with only the name is a paper filed
	// nowhere.
	if collectionID == "" && collectionName != "" {
		if id, err := db.EnsureCollection(userID, collectionName); err == nil {
			collectionID = id
		}
	}
	if collectionID != "" {
		_ = db.SyncDocumentCollectionID(docID, collectionID)
		// Store the collection's full path, which is what the library filters
		// on: the name that came in may be a leaf, and a paper labelled with a
		// leaf falls out of every view above it.
		if path, err := db.CollectionPath(collectionID); err == nil && path != "" {
			colPath = path
			if path != collectionName {
				_ = db.UpdateDocumentFields(docID, map[string]string{"collection": path})
			}
		}
	}
	applyEntryMetadata(docID, e)
	// Keywords become tags, as they would have been in the tool they came from.
	var tagIDs []string
	for _, name := range e.Tags {
		if t, err := db.GetOrCreateTag(userID, name, ""); err == nil && t != nil {
			tagIDs = append(tagIDs, t.ID)
		}
	}
	if len(tagIDs) > 0 {
		if err := db.SetDocumentTags(docID, tagIDs); err != nil {
			logging.Errorf("[refimport-worker] tag doc %s: %v", docID, err)
		}
	}
	// Keep the entry's own cite key, so the reader's LaTeX keeps resolving.
	// One another paper here already holds is left for the exporter.
	if k := strings.TrimSpace(e.CitationKey); k != "" && bibgen.ValidCitationKey(k) {
		if _, err := db.ClaimCitationKey(docID, userID, k); err != nil && !errors.Is(err, db.ErrCitationKeyTaken) {
			logging.Errorf("[refimport-worker] citation key on %s: %v", docID, err)
		}
	}
	return docID, collectionID, colPath, nil
}

// applyEntryMetadata writes the bibliographic fields parsed from the .bib
// or .ris into the documents row. Reuses UpdateDocumentFields so we only
// touch columns we actually have values for.
func applyEntryMetadata(docID string, e RefEntry) {
	fields := map[string]string{}
	if e.Title != "" {
		fields["description"] = e.Title
	}
	if a := e.AuthorsString(); a != "" {
		fields["authors"] = a
	}
	if e.Year != "" {
		fields["pub_year"] = e.Year
	}
	if e.Venue != "" {
		fields["venue"] = e.Venue
	}
	if e.DOI != "" {
		fields["doi"] = strings.ToLower(e.DOI)
	}
	if e.Abstract != "" {
		fields["abstract"] = e.Abstract
	}
	if e.Publisher != "" {
		fields["publisher"] = e.Publisher
	}
	if e.Volume != "" {
		fields["volume"] = e.Volume
	}
	if e.Number != "" {
		fields["number"] = e.Number
	}
	if e.Pages != "" {
		fields["pages"] = e.Pages
	}
	if e.ItemType != "" {
		if err := db.SetDocumentItemType(docID, e.ItemType); err != nil {
			logging.Errorf("[refimport-worker] set item type doc %s: %v", docID, err)
		}
		if db.IsWebItemType(e.ItemType) {
			if v := bibgen.NormalizeAccessDate(e.AccessDate); v != "" {
				fields["access_date"] = v
			}
		}
	}
	if len(fields) == 0 {
		return
	}
	if err := db.UpdateDocumentFields(docID, fields); err != nil {
		logging.Errorf("[refimport-worker] apply metadata doc %s: %v", docID, err)
	}
	if e.RawBibtex != "" {
		// Reuse the existing helper so the venue_type / bibtex_url / raw
		// blob round-trip stays consistent with DBLP-fetched entries.
		meta := db.BibtexMeta{
			Title:     e.Title,
			VenueType: e.VenueType,
			Venue:     e.Venue,
			PubYear:   e.Year,
			Pages:     e.Pages,
			Volume:    e.Volume,
			Number:    e.Number,
			Publisher: e.Publisher,
			DOI:       strings.ToLower(e.DOI),
		}
		if err := db.SetDocumentBibtexMeta(docID, meta, e.RawBibtex); err != nil {
			logging.Errorf("[refimport-worker] set bibtex meta doc %s: %v", docID, err)
		}
	}
}

// mergeIntoExisting applies the user's per-field choices to the existing
// document. e.ResolvedFields carries the chosen value for each field; we
// only touch columns that appear in the resolution payload.
func mergeIntoExisting(_ RefEntry, e db.RefImportEntry) error {
	if len(e.Matches) == 0 || len(e.ResolvedFields) == 0 {
		return errors.New("merge requested but no matches or fields provided")
	}
	var matches []DuplicateMatch
	if err := json.Unmarshal(e.Matches, &matches); err != nil {
		return fmt.Errorf("unmarshal matches: %w", err)
	}
	if len(matches) == 0 {
		return errors.New("no match to merge into")
	}
	target := matches[0].DocumentID

	var fields map[string]string
	if err := json.Unmarshal(e.ResolvedFields, &fields); err != nil {
		return fmt.Errorf("unmarshal resolved fields: %w", err)
	}
	if len(fields) == 0 {
		return nil
	}
	return db.UpdateDocumentFields(target, fields)
}

// deleteMatchedDocs retires the documents a "replace" resolution supersedes.
//
// They go to the trash rather than being purged: the user chose to replace a
// paper they already had, and if the replacement turns out to be the worse copy
// (a preprint over the published version, an import with thinner metadata),
// the original is still there, with its highlights and notes, for thirty days.
func deleteMatchedDocs(matchesRaw json.RawMessage, userID string) {
	if len(matchesRaw) == 0 {
		return
	}
	var matches []DuplicateMatch
	if err := json.Unmarshal(matchesRaw, &matches); err != nil {
		return
	}
	for _, m := range matches {
		if err := db.SoftDeleteDocument(m.DocumentID, userID); err != nil {
			logging.Errorf("[refimport-worker] trash matched doc %s: %v", m.DocumentID, err)
		}
	}
}

// tryFetchPDF downloads an open-access PDF for the entry through the shared
// fetcher the Discover page uses: arXiv when the entry names an arXiv id or
// URL, otherwise Unpaywall by DOI. Returns the path to a temp file on success,
// or "" when there is none to be had. The hosts' budgets are shared between
// accounts, so a long list takes turns with everyone else's downloads.
func tryFetchPDF(e RefEntry, userID string) string {
	id := e.ArxivID
	if id == "" && strings.Contains(e.URL, "arxiv.org") {
		id = arxivIDFromURL(e.URL)
	}
	path, _ := oafetch.Fetch(oafetch.ForRequester(context.Background(), userID), e.DOI, id, true)
	return path
}

func arxivIDFromURL(u string) string {
	u = strings.TrimSpace(u)
	if u == "" {
		return ""
	}
	// Strip prefix variants and any trailing version (`v1`, `v2`, ...).
	for _, p := range []string{"https://arxiv.org/abs/", "http://arxiv.org/abs/", "https://arxiv.org/pdf/", "http://arxiv.org/pdf/"} {
		if strings.HasPrefix(u, p) {
			u = strings.TrimPrefix(u, p)
			break
		}
	}
	u = strings.TrimSuffix(u, ".pdf")
	if i := strings.IndexByte(u, '?'); i >= 0 {
		u = u[:i]
	}
	if i := strings.LastIndexByte(u, 'v'); i > 0 {
		// Trim version suffix when the trailing token is "v" + digits.
		tail := u[i+1:]
		allDigits := tail != ""
		for _, r := range tail {
			if r < '0' || r > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			u = u[:i]
		}
	}
	return u
}

// ── Helpers (mostly mirrors of zotero/worker.go) ─────────────────────────

func failAndCleanup(item db.RefImportQueueItem, job *jobs.Job, err error) {
	job.SetExtra("stage", "failed")
	job.PersistExtra()
	job.Fail(err)
	if dbErr := db.DeleteRefImportItem(item.JobID); dbErr != nil {
		logging.Errorf("[refimport-worker] delete queue row %s: %v", item.JobID, dbErr)
	}
	cleanupUpload(item)
}

func persistCounters(job *jobs.Job, total int, c *importCounters) {
	job.SetExtraLocal("total_items", total)
	job.SetExtraLocal("imported", c.imported)
	job.SetExtraLocal("skipped", c.skipped)
	job.SetExtraLocal("replaced", c.replaced)
	job.SetExtraLocal("merged", c.merged)
	job.SetExtraLocal("failed", c.failed)
	// What the papers added came with: the tray tells those with a PDF from
	// those added as references.
	job.SetExtraLocal("with_pdf", c.withPDF)
	job.SetExtraLocal("fetched_pdf", c.fetchedPDF)
	job.SetExtraLocal("references", c.references)
	if c.errors != nil {
		job.SetExtraLocal("errors", c.errors)
	}
	job.PersistExtra()
}

func stageUploadLocally(item db.RefImportQueueItem, extra map[string]any) (string, func(), error) {
	if item.BlobName != "" && blob.Enabled() {
		ext := strFromExtra(extra, "ext")
		if ext == "" {
			ext = filepath.Ext(item.BlobName)
		}
		f, err := staging.CreateTemp("techno-rag-refimport-*" + ext)
		if err != nil {
			return "", nil, fmt.Errorf("create temp: %w", err)
		}
		copyErr := blob.DownloadToFile(item.BlobName, f, blob.WorkerDownloadTimeout)
		closeErr := f.Close()
		if copyErr != nil {
			os.Remove(f.Name())
			return "", nil, copyErr
		}
		if closeErr != nil {
			os.Remove(f.Name())
			return "", nil, fmt.Errorf("close temp: %w", closeErr)
		}
		path := f.Name()
		return path, func() { os.Remove(path) }, nil
	}
	if item.FilePath == "" {
		return "", nil, errors.New("no upload location recorded")
	}
	return item.FilePath, nil, nil
}

// stagePDFsArchive returns a directory containing any PDFs the user
// uploaded alongside the .bib/.ris file. Returns ("", nil, nil) when no
// archive was attached, in which case the worker imports without local
// PDFs (auto-fetch may still pull them).
func stagePDFsArchive(item db.RefImportQueueItem, _ map[string]any) (string, func(), error) {
	if item.PDFsBlob == "" && item.PDFsPath == "" {
		return "", nil, nil
	}
	zipPath := item.PDFsPath
	cleanups := []func(){}
	if item.PDFsBlob != "" && blob.Enabled() {
		f, err := staging.CreateTemp("techno-rag-refimport-pdfs-*.zip")
		if err != nil {
			return "", nil, err
		}
		copyErr := blob.DownloadToFile(item.PDFsBlob, f, blob.WorkerDownloadTimeout)
		f.Close()
		if copyErr != nil {
			os.Remove(f.Name())
			return "", nil, copyErr
		}
		zipPath = f.Name()
		cleanups = append(cleanups, func() { os.Remove(zipPath) })
	}
	if zipPath == "" {
		return "", nil, nil
	}
	dest := zipPath + ".extracted"
	if err := safearchive.Extract(zipPath, dest, refImportArchiveLimits); err != nil {
		for _, c := range cleanups {
			c()
		}
		return "", nil, err
	}
	cleanups = append(cleanups, func() {
		forgetAttachments(dest)
		os.RemoveAll(dest)
	})
	return dest, func() {
		for _, c := range cleanups {
			c()
		}
	}, nil
}

func cleanupUpload(item db.RefImportQueueItem) {
	if item.BlobName != "" {
		if err := blob.DeletePDF(item.BlobName); err != nil {
			logging.Errorf("[refimport-worker] cleanup blob %s: %v", item.BlobName, err)
		}
	}
	if item.FilePath != "" {
		if err := os.Remove(item.FilePath); err != nil && !os.IsNotExist(err) {
			logging.Errorf("[refimport-worker] cleanup file %s: %v", item.FilePath, err)
		}
	}
	if item.PDFsBlob != "" {
		_ = blob.DeletePDF(item.PDFsBlob)
	}
	if item.PDFsPath != "" {
		_ = os.Remove(item.PDFsPath)
	}
}

func resolveAttachment(root, rel string) string {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return ""
	}
	// Try the path as-given (relative to root) and just the basename.
	candidates := []string{rel, filepath.Base(rel)}
	for _, c := range candidates {
		p := safeJoin(root, c)
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	// Look for a basename match — handles the common case where Mendeley
	// records absolute paths the worker cannot reproduce.
	return attachmentsIn(root).find(root, filepath.Base(rel))
}

// attachmentIndex maps the lower-cased names of the files in a staged PDF
// archive to their paths, the first in walk order for a repeated name. It is
// built once per archive, the first time an entry's attachment is not where
// its path says: walking the archive for every entry instead took time in
// the number of entries times the number of files.
type attachmentIndex struct {
	once   sync.Once
	byName map[string]string
}

var (
	attachmentIndexesMu sync.Mutex
	attachmentIndexes   = map[string]*attachmentIndex{}
)

func attachmentsIn(root string) *attachmentIndex {
	attachmentIndexesMu.Lock()
	defer attachmentIndexesMu.Unlock()
	ix, ok := attachmentIndexes[root]
	if !ok {
		ix = &attachmentIndex{}
		attachmentIndexes[root] = ix
	}
	return ix
}

// forgetAttachments drops root's index once its archive is removed.
func forgetAttachments(root string) {
	attachmentIndexesMu.Lock()
	delete(attachmentIndexes, root)
	attachmentIndexesMu.Unlock()
}

func (ix *attachmentIndex) find(root, name string) string {
	ix.once.Do(func() {
		ix.byName = map[string]string{}
		_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.IsDir() {
				return nil
			}
			key := strings.ToLower(info.Name())
			if _, seen := ix.byName[key]; !seen {
				ix.byName[key] = path
			}
			return nil
		})
	})
	return ix.byName[strings.ToLower(name)]
}

func strFromExtra(extra map[string]any, key string) string {
	v, _ := extra[key].(string)
	return v
}

func boolFromExtra(extra map[string]any, key string) bool {
	v, _ := extra[key].(bool)
	return v
}

// intFromExtra reads a count as the job holds it in memory (int) or as it
// comes back from the job's stored JSON (float64).
func intFromExtra(extra map[string]any, key string) int {
	switch v := extra[key].(type) {
	case int:
		return v
	case float64:
		return int(v)
	}
	return 0
}

func stringsFromExtra(extra map[string]any, key string) []string {
	switch v := extra[key].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func looksLikeResearchPaper(e RefEntry) bool {
	// A typed entry says itself whether an index may hold it. A report may
	// (an academic technical report is in DBLP), so it is judged by its
	// venue like an untyped entry.
	if e.ItemType != "" && e.ItemType != "report" {
		return db.IsPaperItemType(e.ItemType)
	}
	switch strings.ToLower(e.VenueType) {
	case "journal", "conference", "thesis", "report", "preprint":
		return true
	}
	return e.Venue != "" || e.DOI != ""
}

func pickFileName(e RefEntry, pdfPath string) string {
	base := filepath.Base(pdfPath)
	if base != "" && base != "." {
		// Mendeley/Zotero often name PDFs after authors; keep that when
		// present, otherwise fall back to the entry's title.
		return base
	}
	if e.Title != "" {
		return sanitizeFileName(e.Title) + ".pdf"
	}
	return base
}

func sanitizeFileName(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', 0:
			out = append(out, '_')
		default:
			out = append(out, r)
		}
	}
	trimmed := strings.TrimSpace(string(out))
	if len(trimmed) > 180 {
		trimmed = trimmed[:180]
	}
	return trimmed
}

func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// safeJoin resolves a path named inside the citation file against the
// extraction root. Returns "" when the path escapes.
func safeJoin(root, rel string) string {
	return safearchive.SafeJoin(root, rel)
}

// refImportArchiveLimits bound the optional companion-PDF zip. Same total
// budget as the Zotero path; the entry count stays at the default because a
// citation file's companion PDFs are one file per reference.
var refImportArchiveLimits = safearchive.DefaultLimits

func countPDFPagesQuick(path string) int {
	return parserexec.PDFPageCount(context.Background(), path)
}

// recoverImport turns a panic during an import into a failed job instead of a
// dead worker loop, and drops the queue row so the same file is not claimed
// and crashed on again.
func recoverImport(jobID string) {
	r := recover()
	if r == nil {
		return
	}
	ctx := logging.WithJob(context.Background(), jobID, JobType)
	logging.LogPanic(ctx, "refimport.processImport", r)
	if job := jobs.R.GetByID(jobID); job != nil {
		jobs.R.FailJob(job, "internal error while importing")
	}
	if err := db.DeleteRefImportItem(jobID); err != nil {
		logging.Ctx(ctx).Errorf("[refimport-worker] delete queue row %s after panic: %v", jobID, err)
	}
}
