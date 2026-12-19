package zotero

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/dedup"
	"github.com/Jumpst3r/amberglow/backend/fairshare"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/notehtml"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/safearchive"
	"github.com/Jumpst3r/amberglow/backend/websnapshot"
)

// JobType is the jobs.type value used for Zotero import jobs. It must
// match the constant the API tier writes when enqueueing.
const JobType = "zotero-import"

const (
	pollInterval        = 2 * time.Second
	maintenanceInterval = 30 * time.Second
	staleClaimTimeout   = 30 * time.Minute
	// dispatchConcurrency caps the number of items dispatched in parallel.
	// Each worker hashes-while-copying, optionally uploads to blob, and
	// calls rag.SubmitJob — all I/O bound. The rag pipeline itself has its
	// own concurrency, so we just need enough fan-out here to keep blob
	// upload pipelined.
	dispatchConcurrency = 6
)

// errorLogCap caps how many per-item errors we persist in the job's
// extras to keep the JSONB blob from growing unboundedly on huge
// libraries with many failures.
const errorLogCap = 50

// running ensures StartWorker is idempotent — calling it twice from a
// misconfigured cmd binary should not double-poll.
var running sync.Once

// StartWorker spins up the zotero-import polling loop and a small
// maintenance goroutine that returns stale claims to the queue. Safe to
// call multiple times; only the first call has any effect.
func StartWorker() {
	running.Do(func() {
		logging.Infof("[zotero-worker] starting")
		for slot := range importSlots {
			logging.GoForever("zotero.pollLoop", func() { pollLoop(slot) })
		}
		logging.GoForever("zotero.maintenanceLoop", func() { maintenanceLoop() })
	})
}

// importSlots is how many imports one worker process runs at once. An account
// has one import running at a time (db.ClaimZoteroImportBatch), so a long one
// holds one slot and other accounts' imports run in the rest.
const importSlots = 2

// snapshotGate bounds the web snapshot conversions running at once in this
// process, across its imports, and shares them between accounts: one
// import's thousand snapshots do not hold up another's few. It is the
// dispatch fan-out of one import, as many as ran before imports ran side by
// side.
var snapshotGate = fairshare.NewGate(dispatchConcurrency)

func pollLoop(slot int) {
	host, _ := os.Hostname()
	if host == "" {
		host = "worker"
	}
	pid := strconv.Itoa(os.Getpid())
	claimID := host + "-" + pid + "-zotero-" + strconv.Itoa(slot)

	for {
		items, err := db.ClaimZoteroImportBatch(1, claimID)
		if err != nil {
			logging.Errorf("[zotero-worker] claim: %v", err)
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
		expireHeldImports()
		if n, err := db.ReclaimStaleZoteroImport(staleClaimTimeout); err != nil {
			logging.Errorf("[zotero-worker] reclaim stale: %v", err)
		} else if n > 0 {
			logging.Infof("[zotero-worker] reclaimed %d stale claim(s)", n)
		}
	}
}

// heldImportMaxAge is how long a previewed import waits for its owner before
// it is given up and its upload removed.
const heldImportMaxAge = 72 * time.Hour

func expireHeldImports() {
	ids, err := db.ListExpiredHeldZoteroImports(heldImportMaxAge)
	if err != nil {
		logging.Errorf("[zotero-worker] list expired previews: %v", err)
		return
	}
	for _, id := range ids {
		if row, err := db.GetJobByID(id); err == nil && row != nil {
			job := jobs.R.GetByID(id)
			if job == nil {
				job = jobs.R.Restore(*row)
			}
			if !jobs.IsTerminalStatus(row.Status) {
				jobs.R.FailJob(job, "the import was not confirmed within 3 days; upload it again to import")
			}
		}
		// Unheld, the row is claimed once more, sees the failed job and
		// removes itself and the staged upload.
		if err := db.UnholdZoteroImport(id); err != nil {
			logging.Errorf("[zotero-worker] release expired preview %s: %v", id, err)
		}
	}
}

// Preview is what an import would do, shown to its owner before it starts.
type Preview struct {
	Total       int `json:"total"`
	Duplicates  int `json:"duplicates"`
	WithPDF     int `json:"with_pdf"`
	WithoutPDF  int `json:"without_pdf"`
	Notes       int `json:"notes"`
	Collections int `json:"collections"`
	Tags        int `json:"tags"`
	// MissingFiles counts attachments (PDFs, snapshots) the export names but
	// carries no file for.
	MissingFiles int `json:"missing_files"`
	// Snapshots counts the web pages, within WithPDF, whose PDF will be made
	// from the snapshot Zotero saved.
	Snapshots int `json:"snapshots"`
}

// buildPreview counts an export's items the way the import would treat them.
// "Without PDF" counts what has no file in the export; some of those may
// still get an open-access copy when the import runs.
func buildPreview(items []Item, rootDir, userID string, keepCollections bool) Preview {
	p := Preview{Total: len(items)}
	collections := map[string]bool{}
	tags := map[string]bool{}
	var mu sync.Mutex
	in := make(chan Item)
	var wg sync.WaitGroup
	for w := 0; w < dispatchConcurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range in {
				authors := make([]string, 0, len(it.Creators))
				for _, c := range it.Creators {
					authors = append(authors, strings.TrimSpace(c.Given+" "+c.Family))
				}
				dup, _, _ := dedup.IsDuplicate(dedup.Candidate{DOI: it.DOI, Title: it.Title, Authors: authors}, userID)
				hasPDF := rootDir != "" && resolvePDF(rootDir, it.AttachmentPaths) != ""
				snapshot := !hasPDF && rootDir != "" && takesSnapshot(it) && resolveSnapshot(rootDir, it.Snapshots) != nil
				missing := 0
				if rootDir != "" {
					missing = len(missingFiles(rootDir, it))
				}
				mu.Lock()
				switch {
				case dup:
					p.Duplicates++
				case hasPDF:
					p.WithPDF++
				case snapshot:
					p.WithPDF++
					p.Snapshots++
				default:
					p.WithoutPDF++
				}
				if !dup {
					p.MissingFiles += missing
					p.Notes += len(it.Notes)
					if keepCollections {
						for _, c := range it.Collections {
							collections[c] = true
						}
					}
					for _, t := range it.Tags {
						tags[strings.ToLower(t)] = true
					}
				}
				mu.Unlock()
			}
		}()
	}
	for _, it := range items {
		in <- it
	}
	close(in)
	wg.Wait()
	p.Collections = len(collections)
	p.Tags = len(tags)
	return p
}

// processImport runs the full Zotero import pipeline for one queue
// item. It always cleans up its work-queue row and the staged upload
// (blob + local file) before returning, regardless of success/failure.
func processImport(item db.ZoteroImportQueueItem) {
	// Always delete the queue row and remove the staged upload,
	// regardless of which branch we exit through.
	// Except when the import pauses for its owner to confirm the preview:
	// then the row (held) and the upload wait for the answer.
	held := false
	defer func() {
		if held {
			return
		}
		if err := db.DeleteZoteroImportItem(item.JobID); err != nil {
			logging.Errorf("[zotero-worker] delete queue row %s: %v", item.JobID, err)
		}
	}()
	defer func() {
		if !held {
			cleanupUpload(item)
		}
	}()
	defer recoverImport(item.JobID)

	row, err := db.GetJobByID(item.JobID)
	if err != nil || row == nil {
		logging.Errorf("[zotero-worker] job %s not found: %v", item.JobID, err)
		return
	}
	if row.Type != JobType {
		logging.Warnf("[zotero-worker] job %s has wrong type %q, skipping", item.JobID, row.Type)
		return
	}
	if jobs.IsTerminalStatus(row.Status) || row.Status == "abandoned" {
		// Cancelled while it waited in the queue.
		logging.Infof("[zotero-worker] job %s already %s, skipping", item.JobID, row.Status)
		return
	}
	job := jobs.R.GetByID(item.JobID)
	if job == nil {
		// The job was registered by the API process; load its row into the
		// local registry so SetExtra etc. work.
		job = jobs.R.Restore(*row)
	}
	if item.StaleClaims >= db.MaxImportStaleClaims {
		// It took its worker down (or hung it) every time it was tried.
		logging.Errorf("[zotero-worker] job %s: claim went stale %d times; giving up", item.JobID, item.StaleClaims)
		var notCancelled atomic.Bool
		failJob(job, &notCancelled, jobs.Public("this import stopped partway several times, so it was cancelled; try exporting fewer items at a time", nil))
		return
	}

	// Reset progress in case this is a re-claim after a crashed worker;
	// every counter is recomputed from scratch as we re-walk the items (the
	// duplicate check skips anything an earlier run already added).
	job.SetStatus("running")
	job.SetExtraLocal("stage", "loading")
	resetCounters(job)
	job.PersistExtra()

	// Keep the claim fresh for as long as this import runs, and notice a
	// cancel from the library (which marks the job row failed, possibly from
	// another process) so the remaining items are not imported regardless.
	var cancelled atomic.Bool
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	logging.Go("zotero.watchImport", func() { watchImport(item.JobID, &cancelled, stopWatch) })

	// Materialise the upload locally. The PDF attachments inside a zip
	// are accessed by relative path, so the file must live on disk
	// rather than streaming from blob.
	uploadPath, cleanupTemp, err := stageUploadLocally(item, row.Extra)
	if cleanupTemp != nil {
		defer cleanupTemp()
	}
	if err != nil {
		logging.Errorf("[zotero-worker] stage upload for job %s: %v", item.JobID, err)
		failJob(job, &cancelled, fmt.Errorf("failed to load upload: %w", err))
		return
	}

	ext := strFromExtra(row.Extra, "ext")
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(uploadPath))
	}

	// For .zip uploads we extract into a sibling directory and parse
	// the .rdf from there; resolved attachment paths live alongside. A bare
	// .rdf has no files next to it, so its items are imported as references
	// (with an open-access PDF where one can be fetched).
	rdfPath := uploadPath
	rootDir := ""
	if ext == ".zip" {
		job.SetExtra("stage", "unzipping")
		extractDir := filepath.Join(filepath.Dir(uploadPath), "extracted-"+item.JobID)
		if err := safearchive.Extract(uploadPath, extractDir, zoteroArchiveLimits); err != nil {
			logging.Errorf("[zotero-worker] unzip job %s: %v", item.JobID, err)
			failJob(job, &cancelled, jobs.Public("couldn’t open this .zip file; export it from Zotero again and upload that", err))
			return
		}
		defer os.RemoveAll(extractDir)
		found, err := findRDFFile(extractDir)
		if err != nil {
			logging.Errorf("[zotero-worker] find rdf job %s: %v", item.JobID, err)
			failJob(job, &cancelled, err)
			return
		}
		rdfPath = found
		rootDir = filepath.Dir(rdfPath)
	}

	job.SetExtra("stage", "parsing")
	rdfFile, err := os.Open(rdfPath)
	if err != nil {
		failJob(job, &cancelled, jobs.Public("couldn’t read the Zotero export file", err))
		return
	}
	items, err := Parse(rdfFile)
	rdfFile.Close()
	if err != nil {
		logging.Errorf("[zotero-worker] parse rdf job %s: %v", item.JobID, err)
		if errors.Is(err, ErrRDFTooLarge) {
			failJob(job, &cancelled, jobs.Public("this Zotero export is too large to import in one go; export a few collections at a time and upload each", nil))
			return
		}
		failJob(job, &cancelled, jobs.Public("this file is not a Zotero RDF export (export with the “Zotero RDF” format)", nil))
		return
	}
	if len(items) == 0 {
		failJob(job, &cancelled, jobs.Public("the export contains no items", nil))
		return
	}
	// One import is held to a number of entries, so a huge export cannot
	// fill the database; checked before the preview, which is the first
	// thing that works through them.
	if err := db.CheckImportEntries(row.UserID, len(items)); err != nil {
		failJob(job, &cancelled, jobs.Public(err.Error(), nil))
		return
	}
	logging.Infof("[zotero-worker] job %s parsed %d items from %s", item.JobID, len(items), rdfPath)

	// With review on, stop here and show the owner what the import would do
	// before it adds anything. The upload is parsed again once they confirm:
	// re-reading it is cheaper than keeping an extracted library on disk
	// for however long they take to answer.
	if boolFromExtra(row.Extra, "review", false) && !boolFromExtra(row.Extra, "confirmed", false) {
		job.SetExtra("stage", "previewing")
		preview := buildPreview(items, rootDir, row.UserID, boolFromExtra(row.Extra, "keep_collections", true) && strFromExtra(row.Extra, "collection_id") == "")
		if cancelled.Load() {
			return
		}
		job.SetExtraLocal("preview", preview)
		job.SetExtraLocal("total_items", len(items))
		job.SetExtraLocal("stage", "awaiting_confirm")
		job.Pause("awaiting_confirm")
		if err := db.HoldZoteroImport(item.JobID); err != nil {
			logging.Errorf("[zotero-worker] hold job %s: %v", item.JobID, err)
			failJob(job, &cancelled, jobs.Public("could not pause the import for review", nil))
			return
		}
		held = true
		logging.Infof("[zotero-worker] job %s awaiting confirmation: %+v", item.JobID, preview)
		return
	}
	job.SetExtraLocal("confirmed", true)

	// An archive from this app's own account export carries amberglow.json,
	// which holds the highlights an RDF file has no place for.
	sidecar, err := LoadSidecar(rootDir)
	if err != nil {
		logging.Warnf("[zotero-worker] job %s: ignoring unreadable %s: %v", item.JobID, SidecarFile, err)
		sidecar = nil
	}

	run := &importRun{
		sidecar:         sidecar,
		jobID:           item.JobID,
		userID:          row.UserID,
		userName:        strFromExtra(row.Extra, "user_name"),
		rootDir:         rootDir,
		collectionName:  strFromExtra(row.Extra, "collection"),
		collectionID:    strFromExtra(row.Extra, "collection_id"),
		autoFetch:       boolFromExtra(row.Extra, "auto_fetch", true),
		keepCollections: boolFromExtra(row.Extra, "keep_collections", true),
		importNotes:     boolFromExtra(row.Extra, "import_notes", true),
		// One budget for the whole import: papers are dispatched much
		// faster than they are ingested, so the limit has to be applied
		// against what this import has already committed as well as
		// against what is recorded.
		budget:        db.NewStorageBudget(row.UserID),
		collectionIDs: map[string]string{},
		tagIDs:        map[string]string{},
	}

	var (
		counterMu sync.Mutex
		c         counters
		processed int
	)

	job.SetExtra("stage", "importing")
	job.SetExtra("total_items", len(items))
	job.SetProgress(0, len(items), "")

	// Carries job_id/job_type/user_ref onto every record logged with it —
	// including the db layer's — so one filter on job_id shows the whole run.
	jobCtx := job.Context(context.Background())
	logCtx := logging.Ctx(jobCtx)

	in := make(chan Item)
	var wg sync.WaitGroup
	for w := 0; w < dispatchConcurrency; w++ {
		wg.Add(1)
		go func() {
			defer logging.Recover(jobCtx, "zotero.processImport")
			defer wg.Done()
			for it := range in {
				if cancelled.Load() {
					continue
				}
				res := run.importItem(jobCtx, it)

				counterMu.Lock()
				c.add(it, res)
				if res.err != nil {
					logCtx.Errorf("[zotero-worker] job %s item %q: %v", item.JobID, it.Title, res.err)
				}
				processed++
				if !cancelled.Load() {
					job.SetProgress(processed, len(items), "")
					persistCounters(job, len(items), c)
				}
				counterMu.Unlock()
			}
		}()
	}
	for _, it := range items {
		if cancelled.Load() {
			break
		}
		in <- it
	}
	close(in)
	wg.Wait()

	done := logCtx.Infof
	if c.errorCount > 0 {
		done = logCtx.Warnf
	}
	done("[zotero-worker] job %s done: with_pdf=%d (fetched=%d) references=%d duplicates=%d errors=%d cancelled=%t",
		item.JobID, c.withPDF, c.fetched, c.references, c.duplicates, c.errorCount, cancelled.Load())
	if cancelled.Load() {
		// The cancel already marked the row failed; completing it now would
		// report a stopped import as a finished one.
		return
	}
	job.SetProgress(len(items), len(items), "")
	job.SetExtra("stage", "completed")
	job.Complete("completed")
}

// watchImport refreshes the queue claim and polls the job row for a cancel
// until stop is closed.
func watchImport(jobID string, cancelled *atomic.Bool, stop <-chan struct{}) {
	t := time.NewTicker(cancelCheckInterval)
	defer t.Stop()
	lastTouch := time.Now()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		if row, err := db.GetJobByID(jobID); err == nil && row != nil && jobs.IsTerminalStatus(row.Status) {
			cancelled.Store(true)
		}
		if time.Since(lastTouch) > claimTouchInterval {
			if err := db.TouchZoteroImportClaim(jobID); err != nil {
				logging.Errorf("[zotero-worker] refresh claim %s: %v", jobID, err)
			}
			lastTouch = time.Now()
		}
	}
}

const (
	cancelCheckInterval = 2 * time.Second
	claimTouchInterval  = time.Minute
)

// failJob fails the import unless a cancel already ended it.
func failJob(job *jobs.Job, cancelled *atomic.Bool, err error) {
	if cancelled.Load() {
		return
	}
	job.SetExtraLocal("stage", "failed")
	job.Fail(err)
}

// counters is the running tally an import reports to the library.
type counters struct {
	withPDF    int // papers queued for ingestion with a PDF
	fetched    int // of those, PDFs fetched from an open-access source
	snapshots  int // of those, PDFs made from a saved web page
	references int // papers added without a PDF
	duplicates int
	errorCount int
	errors     []string
	// missingFiles counts attachments the export named without their file;
	// missing lists the first of them as "Item: attachment".
	missingFiles int
	missing      []string
}

func (c *counters) add(it Item, r itemResult) {
	switch r.outcome {
	case outcomePDF:
		c.withPDF++
		if r.fetched {
			c.fetched++
		}
		if r.snapshot {
			c.snapshots++
		}
	case outcomeReference:
		c.references++
	case outcomeDuplicate:
		c.duplicates++
	}
	if r.outcome != outcomeDuplicate {
		for _, name := range r.missing {
			c.missingFiles++
			if len(c.missing) < errorLogCap {
				c.missing = append(c.missing, fmt.Sprintf("%s: %s", itemLabel(it), name))
			}
		}
	}
	if r.err != nil {
		c.errorCount++
		if len(c.errors) < errorLogCap {
			c.errors = append(c.errors, fmt.Sprintf("%s: %v", itemLabel(it), r.err))
		}
	}
}

func itemLabel(it Item) string {
	if it.Title == "" {
		return "Untitled item"
	}
	return it.Title
}

func resetCounters(job *jobs.Job) {
	for _, k := range []string{"imported", "with_pdf", "fetched_pdf", "snapshot_pdf", "references", "skipped_duplicates", "error_count", "missing_files"} {
		job.SetExtraLocal(k, 0)
	}
	job.SetExtraLocal("errors", []string{})
	job.SetExtraLocal("missing", []string{})
}

// zoteroArchiveLimits bound what one export may unpack into. The ceiling is
// the default 1.5 GiB, which is what the worker's /tmp is sized for; the entry
// count is raised because a large library legitimately carries one attachment
// directory per item.
var zoteroArchiveLimits = func() safearchive.Limits {
	l := safearchive.DefaultLimits
	l.MaxEntries = 200_000
	return l
}()

type outcome int

const (
	outcomeFailed outcome = iota
	outcomePDF
	outcomeReference
	outcomeDuplicate
)

// itemResult is what became of one Zotero item. err may be set alongside a
// success outcome: a paper added without the PDF it came with says why.
type itemResult struct {
	outcome  outcome
	fetched  bool
	snapshot bool // the PDF was made from a saved web page
	err      error
	// missing names the item's attachments the export carried no file for.
	missing []string
}

// importRun is the state one import shares across its dispatch goroutines.
type importRun struct {
	jobID           string
	userID          string
	userName        string
	rootDir         string // "" for a bare .rdf, which carries no files
	collectionName  string // owned target collection path, "" for the library
	collectionID    string // shared target collection, set instead of the name
	autoFetch       bool
	keepCollections bool
	importNotes     bool
	budget          *db.StorageBudget
	// sidecar is the account export's amberglow.json, nil for an ordinary
	// Zotero export.
	sidecar *Sidecar

	// Collection paths and tag names resolved so far. Items are dispatched
	// in parallel, and two of them creating the same collection at once
	// would make two collections of one name.
	mu            sync.Mutex
	collectionIDs map[string]string
	tagIDs        map[string]string
}

// importItem puts one Zotero item in the library. Every item becomes a
// document row carrying its Zotero metadata straight away, so it cites and
// exports at once; one with a PDF (attached in the export, or an open-access
// copy fetched for it) then has the PDF ingested into that same row through
// the regular attach pipeline, whose progress shows in the importing tray.
// convertSnapshot converts a web snapshot to PDF once this import's account
// has its turn at snapshotGate.
func (r *importRun) convertSnapshot(ctx context.Context, path string, hdr websnapshot.Header) (string, func(), error) {
	release, err := snapshotGate.Acquire(ctx, r.userID)
	if err != nil {
		return "", func() {}, err
	}
	defer release()
	return websnapshot.Convert(ctx, path, hdr)
}

func (r *importRun) importItem(ctx context.Context, it Item) itemResult {
	if strings.TrimSpace(it.Title) == "" {
		return itemResult{outcome: outcomeFailed, err: errors.New("no title")}
	}

	// The duplicate check on the work itself comes first, so a paper already
	// in the library costs no download.
	authors := make([]string, 0, len(it.Creators))
	for _, p := range it.Creators {
		authors = append(authors, strings.TrimSpace(p.Given+" "+p.Family))
	}
	if dup, _, err := dedup.IsDuplicate(dedup.Candidate{DOI: it.DOI, Title: it.Title, Authors: authors}, r.userID); err != nil {
		logging.Errorf("[zotero-worker] dedup error for %q: %v", it.Title, err)
	} else if dup {
		return itemResult{outcome: outcomeDuplicate}
	}

	pdfPath, sourceURL, fetched := "", "", false
	var missing []string
	if r.rootDir != "" {
		pdfPath = resolvePDF(r.rootDir, it.AttachmentPaths)
		missing = missingFiles(r.rootDir, it)
	}
	if pdfPath == "" && r.autoFetch {
		// The hosts' budgets are shared between accounts, so this import
		// takes turns with everyone else's rather than the whole budget.
		if p, u := oafetch.Fetch(oafetch.ForRequester(ctx, r.userID), it.DOI, it.ArxivID, true); p != "" {
			defer os.Remove(p)
			pdfPath, sourceURL, fetched = p, u, true
		}
	}
	// A web page with no PDF is read from the snapshot Zotero saved of it.
	// Nothing is fetched: the converter has no network (package websnapshot).
	converted := false
	var snapNote error
	if pdfPath == "" && r.rootDir != "" && takesSnapshot(it) {
		if snap := resolveSnapshot(r.rootDir, it.Snapshots); snap != nil {
			p, done, err := r.convertSnapshot(ctx, snap.path, websnapshot.Header{Title: it.Title, URL: it.URL, Saved: snap.saved})
			if err != nil {
				snapNote = fmt.Errorf("added without its web snapshot: %w", err)
			} else {
				defer done()
				pdfPath, converted = p, true
			}
		}
	}

	// Stage the PDF where the ingestion worker reads it, hashing as it is
	// copied, and check the exact bytes against the library too.
	var (
		stagedPath, contentHash string
		size                    int64
		pdfNote                 error
	)
	if pdfPath != "" {
		docName := uuid.New().String()
		uploadDir := filepath.Join(os.TempDir(), "techno-rag-uploads")
		if err := staging.EnsureDir(uploadDir); err != nil {
			return itemResult{outcome: outcomeFailed, err: fmt.Errorf("prepare upload dir: %w", err), missing: missing}
		}
		stagedPath = filepath.Join(uploadDir, docName+".pdf")
		h, err := copyAndHash(pdfPath, stagedPath)
		if err != nil {
			return itemResult{outcome: outcomeFailed, err: fmt.Errorf("stage pdf: %w", err), missing: missing}
		}
		contentHash = h
		if existing, err := db.FindDocumentByHashAndUser(contentHash, r.userID); err == nil && existing != nil {
			os.Remove(stagedPath)
			return itemResult{outcome: outcomeDuplicate}
		}
		if fi, err := os.Stat(stagedPath); err == nil {
			size = fi.Size()
		}
		// Only papers that will actually be stored are charged for. One that
		// does not fit is still worth having as a reference.
		if err := r.budget.Reserve(size); err != nil {
			os.Remove(stagedPath)
			stagedPath = ""
			pdfNote = errors.New("added without its PDF: storage limit reached")
		}
	}

	// Every item is a document row: it needs room under the document cap
	// and for its record, PDF or not.
	if err := r.budget.ReserveDocument(); err != nil {
		if stagedPath != "" {
			os.Remove(stagedPath)
		}
		return itemResult{outcome: outcomeFailed, err: fmt.Errorf("not added: %w", err), missing: missing}
	}
	docID, primaryID, primaryPath, err := r.insertReference(it, sourceURL)
	if err != nil {
		if stagedPath != "" {
			os.Remove(stagedPath)
		}
		return itemResult{outcome: outcomeFailed, err: err, missing: missing}
	}
	// The row went in hidden (ImportStateWriting) and is whole now. A paper
	// with a PDF on its way shows at once, marked as such; one without is
	// shown once its enrichment below has filled it in.
	settle := func(state string) {
		if err := db.SetDocumentImportState(docID, state); err != nil {
			logging.Errorf("[zotero-worker] settle import state of %s: %v", docID, err)
		}
	}

	if stagedPath == "" {
		// No PDF: enrich the row the way a DOI-only reference is (DBLP match,
		// citations, creators). Done inline, so the import is the throttle on
		// the upstream sources rather than a burst of background goroutines.
		// A web page is in none of those indexes; its title would only find
		// some paper that shares it.
		if !db.IsWebItemType(it.ItemType) {
			rag.EnrichReference(docID, r.userID)
		}
		settle("")
		if pdfNote == nil {
			pdfNote = snapNote
		}
		return itemResult{outcome: outcomeReference, err: pdfNote, missing: missing}
	}
	// Before the job is submitted, so a quick ingest's attach (which clears
	// the mark) cannot land first and be overwritten.
	settle(db.ImportStatePDFPending)
	if converted {
		if err := db.SetDocumentPDFOrigin(docID, db.PDFOriginWebSnapshot); err != nil {
			logging.Errorf("[zotero-worker] mark snapshot origin on %s: %v", docID, err)
		}
	}

	blobName := ""
	if blob.Enabled() {
		blobName = blob.BlobName(docID)
		if err := blob.UploadFromFile(blobName, stagedPath); err != nil {
			logging.Warnf("[zotero-worker] blob upload doc %s: %v; falling back to file_path", docID, err)
			blobName = ""
		}
	}
	meta := rag.Metadata{
		DocID:           docID,
		FileName:        pickFileName(it, pdfPath, fetched || converted),
		Description:     it.Title,
		Authors:         it.Authors,
		UserName:        r.userName,
		UserID:          r.userID,
		IsResearchPaper: looksLikeResearchPaper(it),
		Collection:      primaryPath,
		CollectionID:    primaryID,
		ContentHash:     contentHash,
		BlobName:        blobName,
		SourceURL:       sourceURL,
		ImportedVia:     "zotero",
		AttachExisting:  true,
		// A standalone PDF's title is its file name; read the real one off
		// the first page. A saved web page's title is the page's own.
		InferTitle: it.Standalone && !converted,
	}
	if _, err := rag.SubmitJob(stagedPath, meta); err != nil {
		os.Remove(stagedPath)
		settle("")
		if !db.IsWebItemType(it.ItemType) {
			rag.EnrichReference(docID, r.userID)
		}
		return itemResult{outcome: outcomeReference, err: fmt.Errorf("added without its PDF: %w", err), missing: missing}
	}
	return itemResult{outcome: outcomePDF, fetched: fetched, snapshot: converted, missing: missing}
}

// insertReference creates the document row for an item, with everything the
// export says about it, filed and tagged. Returns the row's id and its
// primary collection (id and path).
func (r *importRun) insertReference(it Item, sourceURL string) (docID, primaryID, primaryPath string, err error) {
	colIDs, primaryPath := r.collectionsFor(it)
	if len(colIDs) > 0 {
		primaryID = colIDs[0]
	}
	doc := &db.Document{
		FileName:        sanitizeFileName(it.Title) + ".bib",
		Description:     it.Title,
		Authors:         it.Authors,
		UserName:        r.userName,
		UserID:          r.userID,
		IsResearchPaper: looksLikeResearchPaper(it),
		Collection:      primaryPath,
		SourceURL:       firstNonEmpty(sourceURL, it.URL),
		ImportedVia:     "zotero",
		// Out of the library list until every field below is written.
		ImportState: db.ImportStateWriting,
	}
	if err := db.InsertDocument(doc); err != nil {
		return "", "", "", fmt.Errorf("add to library: %w", err)
	}
	docID = doc.ID

	// A standalone PDF has no Zotero type of its own; a standalone snapshot
	// is a web page.
	if t := strings.TrimSpace(it.ItemType); t != "" && (!it.Standalone || len(it.Snapshots) > 0) {
		if err := db.SetDocumentItemType(docID, t); err != nil {
			logging.Errorf("[zotero-worker] set item type on %s: %v", docID, err)
		}
	}

	if len(colIDs) > 0 {
		if err := db.SetDocumentCollections(docID, colIDs, primaryID); err != nil {
			logging.Errorf("[zotero-worker] file doc %s: %v", docID, err)
		}
	}
	if it.DOI != "" {
		if err := db.SetDocumentDOI(docID, it.DOI); err != nil {
			logging.Errorf("[zotero-worker] set DOI on %s: %v", docID, err)
		}
	}
	fields := map[string]string{}
	for k, v := range map[string]string{
		"pub_year": it.Year, "venue": it.Venue, "publisher": it.Publisher,
		"volume": it.Volume, "number": it.Number, "pages": it.Pages,
		"pub_date": it.Date, "access_date": it.AccessDate,
	} {
		if v != "" {
			fields[k] = v
		}
	}
	if len(fields) > 0 {
		if err := db.UpdateDocumentFields(docID, fields); err != nil {
			logging.Errorf("[zotero-worker] set metadata on %s: %v", docID, err)
		}
	}
	if wf := workFieldsOf(it); len(wf) > 0 {
		if err := db.UpdateDocumentWorkFields(docID, wf); err != nil {
			logging.Errorf("[zotero-worker] set work fields on %s: %v", docID, err)
		}
	}
	if it.Abstract != "" {
		if err := db.SetDocumentAbstract(docID, it.Abstract); err != nil {
			logging.Errorf("[zotero-worker] set abstract on %s: %v", docID, err)
		}
	}
	if len(it.Creators) > 0 {
		creators := make([]db.Creator, 0, len(it.Creators))
		for i, p := range it.Creators {
			creators = append(creators, zoteroCreator(i, p))
		}
		if _, err := db.ReplaceCreatorsFromSource(docID, creators, db.CreatorSourceParsed); err != nil {
			logging.Errorf("[zotero-worker] store creators on %s: %v", docID, err)
		}
	}
	if ids := r.tagIDsFor(it.Tags); len(ids) > 0 {
		if err := db.SetDocumentTags(docID, ids); err != nil {
			logging.Errorf("[zotero-worker] tag doc %s: %v", docID, err)
		}
	}
	// The citation key the reader's LaTeX already uses, so \cite{…} keeps
	// resolving after the move. One already taken by another paper here is
	// left for the exporter to assign a fresh key.
	if k := strings.TrimSpace(it.CitationKey); k != "" && bibgen.ValidCitationKey(k) {
		if _, err := db.ClaimCitationKey(docID, r.userID, k); err != nil && !errors.Is(err, db.ErrCitationKeyTaken) {
			logging.Errorf("[zotero-worker] citation key on %s: %v", docID, err)
		}
	}
	if r.importNotes && len(it.Notes) > 0 {
		var parts []string
		for _, n := range it.Notes {
			// The highlights come back as highlights below; their
			// read-only copy as a note is for Zotero.
			if r.sidecar != nil && IsHighlightsNote(n) {
				continue
			}
			if clean := notehtml.Sanitize(n); clean != "" {
				parts = append(parts, clean)
			}
		}
		notes := strings.Join(parts, "<hr>")
		switch {
		case len(parts) == 0:
		case int64(len(notes)) > db.MaxNoteBytes:
			// Held to the cap a note typed here has.
			logging.Warnf("[zotero-worker] notes on %s left out: %d bytes, over the %d-byte cap", docID, len(notes), db.MaxNoteBytes)
		case r.budget.ReserveData(int64(len(notes))) != nil:
			logging.Warnf("[zotero-worker] notes on %s left out: no storage left", docID)
		default:
			// No editor state yet: the notes pane builds it from this HTML
			// the first time the paper's notes are opened.
			if err := db.UpsertDocumentNotes(docID, r.userID, []byte{}, notes); err != nil {
				logging.Errorf("[zotero-worker] notes on %s: %v", docID, err)
			}
		}
	}
	r.restoreHighlights(it, docID)
	return docID, primaryID, primaryPath, nil
}

// restoreHighlights recreates the item's highlights from the sidecar on its
// new document. A highlight is anchored by its text, page and surrounding
// words rather than by coordinates, so it finds its place again in the same
// PDF once that is ingested.
func (r *importRun) restoreHighlights(it Item, docID string) {
	if r.sidecar == nil {
		return
	}
	var size int64
	for _, h := range r.sidecar.Highlights[it.ID] {
		size += int64(len(h.SelectedText) + len(h.Note) + len(h.ContextBefore) + len(h.ContextAfter))
	}
	if err := r.budget.ReserveData(size); err != nil {
		logging.Warnf("[zotero-worker] highlights on %s left out: %v", docID, err)
		return
	}
	for _, h := range r.sidecar.Highlights[it.ID] {
		row := &db.Highlight{
			UserID:        r.userID,
			UserName:      r.userName,
			DocumentID:    docID,
			SelectedText:  h.SelectedText,
			Color:         h.Color,
			Style:         h.Style,
			Note:          h.Note,
			PageNumber:    h.PageNumber,
			ContextBefore: h.ContextBefore,
			ContextAfter:  h.ContextAfter,
		}
		if err := db.CreateHighlight(row); err != nil {
			logging.Errorf("[zotero-worker] highlight on %s: %v", docID, err)
		}
	}
}

// collectionsFor resolves where an item is filed: the collection chosen in
// the import dialog, with the item's Zotero collections recreated beneath it.
// A shared target takes the item as-is — the importer's Zotero tree is not
// theirs to build inside someone else's collection.
func (r *importRun) collectionsFor(it Item) ([]string, string) {
	if r.collectionID != "" {
		// Checked per item: the import can outlive the importer's write
		// access, and what it files after that stays in their own library.
		if !db.MayFileInto(r.userID, r.collectionID) {
			return nil, ""
		}
		path, _ := db.CollectionPath(r.collectionID)
		return []string{r.collectionID}, path
	}
	paths := []string{}
	if r.keepCollections {
		for _, p := range it.Collections {
			if r.collectionName != "" {
				p = r.collectionName + "/" + p
			}
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 && r.collectionName != "" {
		paths = []string{r.collectionName}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	primaryPath := ""
	for _, p := range paths {
		id, ok := r.collectionIDs[p]
		if !ok {
			var err error
			id, err = db.EnsureCollectionPath(r.userID, p)
			if err != nil {
				logging.Errorf("[zotero-worker] collection %q: %v", p, err)
				id = ""
			}
			r.collectionIDs[p] = id
		}
		if id == "" {
			continue
		}
		if primaryPath == "" {
			primaryPath = p
			if full, err := db.CollectionPath(id); err == nil && full != "" {
				primaryPath = full
			}
		}
		ids = append(ids, id)
	}
	return ids, primaryPath
}

func (r *importRun) tagIDsFor(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for _, n := range names {
		key := strings.ToLower(n)
		id, ok := r.tagIDs[key]
		if !ok {
			if t, err := db.GetOrCreateTag(r.userID, n, ""); err == nil && t != nil {
				id = t.ID
			} else {
				logging.Errorf("[zotero-worker] tag %q: %v", n, err)
			}
			r.tagIDs[key] = id
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// missingFiles names the item's attachments the export has no file for: the
// ones it lists without a path, and the ones whose path is not in the archive.
func missingFiles(rootDir string, it Item) []string {
	var out []string
	for _, m := range it.MissingFiles {
		// A paper's snapshot would not be used, so its absence loses nothing.
		if m.Snapshot && !takesSnapshot(it) {
			continue
		}
		out = append(out, m.Title)
	}
	rels := append([]string(nil), it.AttachmentPaths...)
	if takesSnapshot(it) {
		for _, sn := range it.Snapshots {
			rels = append(rels, sn.Path)
		}
	}
	for _, rel := range rels {
		candidate := safeJoin(rootDir, rel)
		if candidate == "" {
			out = append(out, filepath.Base(rel))
			continue
		}
		if _, err := os.Stat(candidate); err != nil {
			out = append(out, filepath.Base(rel))
		}
	}
	return out
}

// snapshotTypes are the Zotero item types whose saved web page is the work
// itself. A paper's snapshot is its publisher's landing page, which would be
// read and quoted as if it were the paper, so papers never take one.
var snapshotTypes = map[string]bool{
	"webpage": true, "blogPost": true, "forumPost": true,
	"magazineArticle": true, "newspaperArticle": true,
}

func takesSnapshot(it Item) bool {
	return snapshotTypes[it.ItemType]
}

type resolvedSnapshot struct {
	path, saved string
}

// resolveSnapshot returns the first of the item's snapshots whose file is in
// the export: a regular file inside the extraction root.
func resolveSnapshot(rootDir string, snaps []Snapshot) *resolvedSnapshot {
	for _, sn := range snaps {
		candidate := safeJoin(rootDir, sn.Path)
		if candidate == "" {
			continue
		}
		if fi, err := os.Lstat(candidate); err == nil && fi.Mode().IsRegular() {
			return &resolvedSnapshot{path: candidate, saved: sn.Saved}
		}
	}
	return nil
}

func resolvePDF(rootDir string, paths []string) string {
	for _, rel := range paths {
		candidate := safeJoin(rootDir, rel)
		if candidate == "" {
			continue
		}
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func persistCounters(job *jobs.Job, total int, c counters) {
	// "imported" duplicates with_pdf for clients written before references
	// were counted separately.
	job.SetExtraLocal("imported", c.withPDF)
	job.SetExtraLocal("with_pdf", c.withPDF)
	job.SetExtraLocal("fetched_pdf", c.fetched)
	job.SetExtraLocal("snapshot_pdf", c.snapshots)
	job.SetExtraLocal("references", c.references)
	job.SetExtraLocal("skipped_duplicates", c.duplicates)
	job.SetExtraLocal("error_count", c.errorCount)
	job.SetExtraLocal("total_items", total)
	job.SetExtraLocal("missing_files", c.missingFiles)
	if c.missing != nil {
		job.SetExtraLocal("missing", c.missing)
	} else {
		job.SetExtraLocal("missing", []string{})
	}
	if c.errors != nil {
		job.SetExtraLocal("errors", c.errors)
	} else {
		job.SetExtraLocal("errors", []string{})
	}
	job.PersistExtra()
}

// stageUploadLocally returns a local path to the upload referenced by
// item. When blob storage holds the bytes we stream them down to a temp
// file and return a cleanup func; in dev mode we simply return the
// existing file_path.
func stageUploadLocally(item db.ZoteroImportQueueItem, extra map[string]any) (string, func(), error) {
	if item.BlobName != "" && blob.Enabled() {
		ext := strFromExtra(extra, "ext")
		if ext == "" {
			ext = filepath.Ext(item.BlobName)
		}
		f, err := staging.CreateTemp("techno-rag-zotero-*" + ext)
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

// cleanupUpload removes the staged input upload (the .zip / .rdf the
// API tier handed us) once we are done with it.
func cleanupUpload(item db.ZoteroImportQueueItem) {
	if item.BlobName != "" {
		if err := blob.DeletePDF(item.BlobName); err != nil {
			logging.Errorf("[zotero-worker] cleanup blob %s: %v", item.BlobName, err)
		}
	}
	if item.FilePath != "" {
		if err := os.Remove(item.FilePath); err != nil && !os.IsNotExist(err) {
			logging.Errorf("[zotero-worker] cleanup file %s: %v", item.FilePath, err)
		}
	}
}

// strFromExtra is a convenience helper kept here so worker code does
// not pull in the rag package's private type-assertion helpers.
func strFromExtra(extra map[string]any, key string) string {
	v, _ := extra[key].(string)
	return v
}

// boolFromExtra reads a flag, falling back to def for jobs queued before the
// flag existed.
func boolFromExtra(extra map[string]any, key string, def bool) bool {
	if v, ok := extra[key].(bool); ok {
		return v
	}
	return def
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// copyAndHash streams src to dst while computing the SHA-256 of the
// bytes. Reading the PDF once instead of twice halves the disk I/O of
// the dispatch step.
func copyAndHash(src, dst string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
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

// safeJoin resolves an attachment path named inside the RDF against the
// extraction root, defending against path traversal via crafted resource
// paths. Returns "" when the path escapes.
func safeJoin(root, rel string) string {
	return safearchive.SafeJoin(root, rel)
}

func findRDFFile(dir string) (string, error) {
	var found string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(path), ".rdf") && found == "" {
			found = path
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", jobs.Public("no Zotero RDF export (.rdf file) found inside the zip", nil)
	}
	return found, nil
}

func pickFileName(item Item, pdfPath string, fetched bool) string {
	base := filepath.Base(pdfPath)
	if !fetched && base != "" && base != "." && !looksLikeOpaqueHash(base) {
		return base
	}
	if item.Title != "" {
		return sanitizeFileName(item.Title) + ".pdf"
	}
	return base
}

func looksLikeOpaqueHash(name string) bool {
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	if len(stem) < 6 || len(stem) > 16 {
		return false
	}
	for _, r := range stem {
		if !((r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')) {
			return false
		}
	}
	return true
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

// zoteroCreator stores one of an item's authors. Zotero keeps a creator typed
// as a single field ("PKI GmbH", "World Health Organization") as a surname
// with no given name; one of several words is such a name, kept whole so no
// citation turns it into "GmbH, PKI". A one-word surname stays a mononym.
func zoteroCreator(pos int, p Person) db.Creator {
	given, family := strings.TrimSpace(p.Given), strings.TrimSpace(p.Family)
	if given == "" && strings.ContainsAny(family, " \t") {
		return db.Creator{Position: pos, Role: db.RoleAuthor, Literal: family, Source: db.CreatorSourceParsed}
	}
	return db.Creator{Position: pos, Role: db.RoleAuthor, Given: given, Family: family, Source: db.CreatorSourceParsed}
}

func looksLikeResearchPaper(item Item) bool {
	// A web page that names its site would otherwise pass for a paper with a
	// venue.
	if db.IsWebItemType(item.ItemType) {
		return false
	}
	// Any other type the library knows says itself whether an index may hold
	// it: a book, standard, dataset or talk is never looked up as a paper. A
	// report may be (an academic technical report is in DBLP).
	if _, known := db.LookupItemType(item.ItemType); known && item.ItemType != "report" {
		return db.IsPaperItemType(item.ItemType)
	}
	switch strings.ToLower(item.ItemType) {
	case "journalarticle", "conferencepaper", "preprint", "thesis", "report":
		return true
	}
	return item.Venue != "" || item.DOI != ""
}

// recoverImport turns a panic during an import into a failed job instead of a
// dead worker loop. The deferred queue-row delete still runs afterwards, so
// the same archive is not claimed and crashed on again.
func recoverImport(jobID string) {
	r := recover()
	if r == nil {
		return
	}
	ctx := logging.WithJob(context.Background(), jobID, JobType)
	logging.LogPanic(ctx, "zotero.processImport", r)
	if job := jobs.R.GetByID(jobID); job != nil {
		jobs.R.FailJob(job, "internal error while importing")
	}
}

// workFieldsOf is what an item is cited by beyond the columns: a book's
// edition, ISBN and place, a report's type, a talk's meeting. Values too
// long to be what they claim are dropped.
func workFieldsOf(it Item) map[string]string {
	in := map[string]string{
		"edition": it.Edition, "ISBN": it.ISBN, "publisher-place": it.Place, "genre": it.Genre,
	}
	if it.ItemType == "presentation" {
		in["event-title"] = it.Venue
	}
	out := map[string]string{}
	for k, v := range in {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		if norm, bad := db.NormalizeWorkFields(map[string]string{k: v}); bad == "" {
			out[k] = norm[k]
		}
	}
	return out
}
