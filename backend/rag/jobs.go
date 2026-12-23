package rag

import (
	"context"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/parserexec"
	"github.com/Jumpst3r/amberglow/backend/secevent"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

const markdownScratchDir = "/data/markdown-scratch"

// maxJobHistory is the maximum number of completed/failed jobs to retain.
const maxJobHistory = 500

// JobType is the job type string for PDF processing jobs.
const JobType = "pdf"

type Stage string

const (
	StageQueued     Stage = "queued"
	StageExtracting Stage = "extracting"
	StageEmbedding  Stage = "embedding"
	StageIndexing   Stage = "indexing"
	StageSaving     Stage = "saving"
	StageDone       Stage = "done"
	StageFailed     Stage = "failed"
)

// pollInterval is how often each worker goroutine polls the work-queue table
// when the queue is empty.
const pollInterval = 500 * time.Millisecond

// staleClaimTimeout is the duration after which an uncompleted claim is
// considered stale (e.g. the worker that claimed it crashed).
const staleClaimTimeout = 10 * time.Minute

// maintenanceInterval is how often the maintenance goroutine runs stale-claim
// reclaim and job-history pruning.
const maintenanceInterval = 30 * time.Second

// defaultWorkerPipelines is the number of ingestion pipelines running
// concurrently in one worker process. Override with WORKER_PIPELINES.
//
// A pipeline spends a second or two parsing the PDF and the rest of its time
// waiting on the network (embedding API, Qdrant, Postgres, storage). The
// parse is bounded separately by parserGate, so this is how many papers can
// wait on the network at once, and it is set above the core count so a batch
// imported together moves through together.
const defaultWorkerPipelines = 8

// parserGate bounds how many PDF parses (pdftotext, qpdf) run at once in this
// process, whatever the pipeline count: parsing is the one CPU-bound and
// memory-heavy step of a job, so this bounds the process's peak working set.
// Sized to the CPUs available (at least 2); override with WORKER_PARSERS.
var (
	parserGate     chan struct{}
	parserGateOnce sync.Once
)

func parserConcurrency() int {
	if v, err := strconv.Atoi(os.Getenv("WORKER_PARSERS")); err == nil && v > 0 {
		return v
	}
	return max(2, runtime.GOMAXPROCS(0))
}

// withParserGate runs fn while holding one parser slot.
func withParserGate(fn func()) {
	parserGateOnce.Do(func() { parserGate = make(chan struct{}, parserConcurrency()) })
	parserGate <- struct{}{}
	defer func() { <-parserGate }()
	fn()
}

// pdfTask holds the data needed to process a single PDF job.
type pdfTask struct {
	job      *jobs.Job
	filePath string
	fileSize int64
	meta     Metadata
	// tempFilePath is the path of a temporary file created by loadPDFForJob when
	// fetching from blob storage. It must be removed after the task completes.
	tempFilePath string
	// timings accumulates the per-phase durations as the task moves through
	// the pipeline; the queue and fetch phases are filled by buildTaskBatch.
	timings db.IngestTimings
}

// OnPDFJobCompleted, if set, is called from the worker goroutine after a PDF
// job finishes (either done or failed).
var OnPDFJobCompleted func(userID string)

// workerID is a stable per-process identifier used as a prefix when claiming
// work-queue rows. Each extract worker appends its own index so claims are
// distinguishable in the database (e.g. "hostname-1234-worker-3").
var workerID string

func init() {
	h, _ := os.Hostname()
	workerID = fmt.Sprintf("%s-%d", h, os.Getpid())
}

// StartWorker launches WORKER_PIPELINES end-to-end ingestion goroutines plus
// the housekeeping maintenanceWorker. Each pipeline is synchronous: it claims
// one job at a time and runs the full pipeline (pdftotext → chunk → embed →
// Qdrant → Postgres → enrichment) before claiming the next. The pipelines
// overlap on their network waits; the parse step is bounded by parserGate and
// embedding requests by the process-wide embedding gate.
func StartWorker() {
	if err := EnsureCollection(); err != nil {
		logging.Errorf("[worker] ensure collection on startup: %v", err)
	}

	n := defaultWorkerPipelines
	if v, err := strconv.Atoi(os.Getenv("WORKER_PIPELINES")); err == nil && v > 0 {
		n = v
	}
	logging.Infof("[worker] starting %d ingestion pipeline(s)", n)
	for i := range n {
		logging.GoForever("rag.extractWorker", func() { extractWorker(i) })
	}
	logging.GoForever("rag.enrichmentWorker", func() { enrichmentWorker() })
	logging.GoForever("rag.figureWorker", func() { figureWorker() })
	logging.GoForever("rag.maintenanceWorker", func() { maintenanceWorker() })
}

// extractWorker runs one ingestion pipeline. It loops forever, claiming one
// work-queue item at a time and processing it end-to-end before claiming the
// next. Multiple pipelines run as multiple extractWorker goroutines (count
// from WORKER_PIPELINES); beyond that, concurrency comes from more worker
// processes.
func extractWorker(id int) {
	prefix := fmt.Sprintf("[pipeline-%d]", id)
	claimID := fmt.Sprintf("%s-pipeline-%d", workerID, id)
	for {
		if !inflight.begin() {
			// Draining for shutdown: claim nothing more, so whatever is still
			// queued stays visible to other workers.
			return
		}
		if !runClaim(prefix, claimID) {
			time.Sleep(pollInterval)
		}
	}
}

// runClaim claims and processes at most one work-queue item, inside the
// in-flight span begun by the caller. It reports whether it found work.
func runClaim(prefix, claimID string) bool {
	defer inflight.end()
	items, err := db.ClaimPDFWorkBatch(1, claimID)
	claimedAt := time.Now()
	if err != nil {
		logging.Errorf("%s claim: %v", prefix, err)
		return false
	}
	if len(items) == 0 {
		return false
	}

	batch, skipped := buildTaskBatch(items, claimedAt)
	for _, jobID := range skipped {
		if err := db.DeletePDFWorkItem(jobID); err != nil {
			logging.Errorf("%s delete skipped item %s: %v", prefix, jobID, err)
		}
	}
	if len(batch) > 0 {
		processOne(prefix, batch[0])
	}
	return true
}

// inflight tracks the pipelines that hold, or may be about to take, a claim
// on a work-queue row, so a shutting-down worker can wait for them.
var inflight inflightTracker

type inflightTracker struct {
	mu       sync.Mutex
	n        int
	draining bool
	idle     chan struct{} // closed when n drops to 0 while draining
}

// begin opens an in-flight span, or reports false once draining has started.
func (t *inflightTracker) begin() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.draining {
		return false
	}
	t.n++
	return true
}

func (t *inflightTracker) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.n--
	if t.draining && t.n == 0 && t.idle != nil {
		close(t.idle)
		t.idle = nil
	}
}

// drain stops new spans from opening and waits up to timeout for the open
// ones to end. It reports how many were still open when it returned.
func (t *inflightTracker) drain(timeout time.Duration) int {
	t.mu.Lock()
	t.draining = true
	if t.n == 0 {
		t.mu.Unlock()
		return 0
	}
	idle := make(chan struct{})
	t.idle = idle
	t.mu.Unlock()

	select {
	case <-idle:
	case <-time.After(timeout):
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.n
}

// StopWorker is called when the worker is told to shut down. It stops the
// ingestion pipelines from claiming more work, gives the jobs they are running
// up to timeout to finish, and then hands the claims of any that did not back
// to the queue.
//
// Without the hand-back, an interrupted job keeps its claim until another
// worker's maintenance loop finds it stale; with no other worker running (or
// one that is only started for unclaimed work) it waits until the API's
// stalled-job sweep fails it. Released, the row is ordinary queued work again.
//
// The caller exits right after this returns, ending any pipeline still running
// before the worker that picks the row up can get far.
func StopWorker(timeout time.Duration) {
	if open := inflight.drain(timeout); open > 0 {
		logging.Warnf("[worker] %d pipeline(s) still running after %s; releasing their claims", open, timeout)
	}
	if err := db.ReleaseFigureClaims(workerID + "-"); err != nil {
		logging.Errorf("[worker] release figure claims on shutdown: %v", err)
	}
	n, err := db.ReleasePDFWorkClaims(workerID + "-")
	if err != nil {
		logging.Errorf("[worker] release claims on shutdown: %v", err)
		return
	}
	if n > 0 {
		logging.Infof("[worker] returned %d claimed job(s) to the queue on shutdown", n)
	}
}

// processOne runs the full ingestion pipeline for a single claimed task:
// pdftotext extraction → post-extraction (chunk/embed/upsert/DB/enrichment).
// Always cleans up the temp file and the work-queue row before returning.
func processOne(prefix string, t *pdfTask) {
	if t.tempFilePath != "" {
		defer os.Remove(t.tempFilePath)
	}
	defer func() {
		if err := db.DeletePDFWorkItem(t.job.ID()); err != nil {
			logging.Errorf("%s delete work item %s: %v", prefix, t.job.ID(), err)
		}
	}()

	defer func() {
		if OnPDFJobCompleted != nil {
			OnPDFJobCompleted(t.job.UserID())
		}
	}()

	ctx := t.job.Context(context.Background())
	// A panic in extraction, chunking or indexing fails this one job;
	// otherwise the stale claim would be reclaimed and the document would
	// crash a pipeline again.
	defer func() {
		if r := recover(); r != nil {
			logging.LogPanic(ctx, "rag.processOne", r)
			failJob(t.job, fmt.Errorf("internal error while processing this document"))
		}
	}()

	setStage(t.job, StageExtracting)

	// The wait for a parser slot is not extraction time; only the parse is.
	// A web page captured by the extension is turned into its PDF first,
	// under the same gate: the conversion is a sandboxed parser child too.
	var br BatchResult
	var extrErr error
	gateRequested := time.Now()
	withParserGate(func() {
		start := time.Now()
		t.timings.ParserWaitMs = msBetween(gateRequested, start)
		if t.meta.WebCapture {
			if extrErr = convertWebCapture(ctx, t); extrErr != nil {
				return
			}
		}
		br, extrErr = extractPDF(t)
		t.timings.ExtractionMs = msSince(start)
	})

	if extrErr != nil {
		logging.Ctx(ctx).Errorf("%s [job %s] extraction failed: %v", prefix, t.job.ID(), extrErr)
		// The parser's own words (an exit status, its stderr) stay in the
		// log line above; the uploader is told the file could not be read.
		if !jobs.IsPublic(extrErr) {
			extrErr = jobs.Public("this PDF couldn't be read; the file may be damaged or not a real PDF", extrErr)
		}
		failJob(t.job, extrErr)
		return
	}
	if len(br.Items) == 0 {
		logging.Ctx(ctx).Warnf("%s [job %s] no text extracted", prefix, t.job.ID())
		failJob(t.job, ErrScannedPDF)
		return
	}

	logging.Ctx(ctx).Infof("%s [job %s] extracted %d items", prefix, t.job.ID(), len(br.Items))
	dumpExtractedText(t.job, br.Items)
	meta := t.meta
	meta.Page1FurnitureText = br.Page1FurnitureText
	runPostExtraction(t.job, br.Items, br.ArtifactCandidates, meta, t.filePath, t.timings)
}

func msSince(t time.Time) int { return int(time.Since(t).Milliseconds()) }

func msBetween(from, to time.Time) int { return int(to.Sub(from).Milliseconds()) }

// maintenanceWorker runs in a dedicated goroutine and periodically performs
// housekeeping tasks: reclaiming stale work-queue claims from dead workers,
// pruning old completed-job history, and rolling up RAG query telemetry.
func maintenanceWorker() {
	var ticks int
	for {
		time.Sleep(maintenanceInterval)
		ticks++

		if n, err := db.ReclaimStalePDFWork(staleClaimTimeout); err != nil {
			logging.Errorf("[maintenance] reclaim stale: %v", err)
		} else if n > 0 {
			logging.Infof("[maintenance] reclaimed %d stale work-queue item(s)", n)
		}

		if ids, err := db.RequeueOrphanedPDFJobs(staleClaimTimeout); err != nil {
			logging.Errorf("[maintenance] requeue orphaned pdf jobs: %v", err)
		} else {
			for _, id := range ids {
				logging.Warnf("[maintenance] re-queued pdf job %s: running with no work-queue row", id)
			}
		}

		if n, err := db.ReclaimStaleDocumentCleanup(staleClaimTimeout); err != nil {
			logging.Errorf("[maintenance] reclaim stale cleanup: %v", err)
		} else if n > 0 {
			logging.Infof("[maintenance] reclaimed %d stale cleanup item(s)", n)
		}

		if n, err := db.ReclaimStalePayloadUpdates(staleClaimTimeout); err != nil {
			logging.Errorf("[maintenance] reclaim stale payload-sync: %v", err)
		} else if n > 0 {
			logging.Infof("[maintenance] reclaimed %d stale payload-sync item(s)", n)
		}

		// An importer that died while writing a row, or a PDF job that ended
		// without settling its row, would leave the paper hidden or forever
		// "processing". Generous margins: a queued PDF can wait a long time
		// behind a big import, and the sweep only acts once no job for it runs.
		if n, err := db.SweepStaleImportStates(10*time.Minute, 15*time.Minute); err != nil {
			logging.Errorf("[maintenance] sweep import states: %v", err)
		} else if n > 0 {
			logging.Infof("[maintenance] settled %d document(s) left mid-import", n)
		}

		if n, err := db.ReclaimStaleEnrichment(staleClaimTimeout); err != nil {
			logging.Errorf("[maintenance] reclaim stale enrichment: %v", err)
		} else if n > 0 {
			logging.Infof("[maintenance] reclaimed %d stale enrichment item(s)", n)
		}

		if n, err := db.ReclaimStaleFigureJobs(staleClaimTimeout); err != nil {
			logging.Errorf("[maintenance] reclaim stale figures: %v", err)
		} else if n > 0 {
			logging.Infof("[maintenance] reclaimed %d stale figure item(s)", n)
		}

		jobs.R.Prune(JobType, maxJobHistory)

		// Measure the documents that predate storage accounting, a batch every
		// ten ticks (five minutes). Spread out because it is only catching up
		// with history: freshly ingested documents record their own size.
		if ticks%10 == 0 {
			if n := backfillDocumentSizes(); n > 0 {
				logging.Infof("[maintenance] recorded the stored size of %d document(s)", n)
			}
			if n := backfillPageCounts(); n > 0 {
				logging.Infof("[maintenance] recorded the page count of %d document(s)", n)
			}
		}

		// Record the licence of papers not yet checked, a batch every two
		// minutes, off this goroutine: the lookups wait their turn with arXiv.
		if ticks%4 == 0 {
			go func() {
				if n := sweepDocumentLicenses(); n > 0 {
					logging.Infof("[maintenance] recorded the licence of %d document(s)", n)
				}
			}()
		}

		if n, staged, err := db.PurgeFailedJobs(15 * time.Minute); err != nil {
			logging.Errorf("[maintenance] purge failed jobs: %v", err)
		} else if n > 0 {
			RemoveStagedFiles("maintenance", staged)
			logging.Infof("[maintenance] purged %d failed job(s) and %d staged upload(s)", n, len(staged))
		}

		// Roll up RAG query metrics into the daily aggregate table once per hour
		// (every 120 ticks at 30s interval). Trailing 7-day window keeps recent
		// days fresh as new queries arrive.
		if ticks%120 == 0 {
			// Look preprints up again for a published version, a batch an
			// hour; each paper is checked at most weekly.
			if n := CheckPreprintVersions(); n > 0 {
				logging.Infof("[maintenance] found a published version for %d preprint(s)", n)
			}

			// Ask Crossref about retractions, a batch an hour; each paper is
			// checked at most weekly. Off this goroutine: the batch is network
			// lookups that wait their turn with Crossref.
			go func() {
				defer logging.Recover(context.Background(), "rag.CheckRetractions")
				if n := CheckRetractions(); n > 0 {
					logging.Infof("[maintenance] found a retraction notice on %d paper(s)", n)
				}
			}()

			// Roll up the third-party API request log into its daily aggregate,
			// then prune raw rows past the retention window (the daily roll-up
			// preserves the long-horizon graphs). The 7-day rollup window stays
			// well inside the 14-day raw retention so every day is fully captured
			// before its raw rows are removed. The roll-up feeds only the
			// operator dashboards (ext.RecordAnalytics); pruning runs either
			// way, so rows kept while recording was on still age out.
			if ext.RecordAnalytics {
				if err := db.RollupUpstreamRequestsDaily(7); err != nil {
					logging.Errorf("[maintenance] upstream metrics rollup: %v", err)
				}
			}
			if n, err := db.PruneUpstreamRequestLog(14); err != nil {
				logging.Errorf("[maintenance] prune upstream request log: %v", err)
			} else if n > 0 {
				logging.Infof("[maintenance] pruned %d raw upstream request row(s)", n)
			}
			if n, err := db.PruneUpstreamRequestDaily(180); err != nil {
				logging.Errorf("[maintenance] prune upstream request daily: %v", err)
			} else if n > 0 {
				logging.Infof("[maintenance] pruned %d daily upstream request row(s)", n)
			}
			if n, err := db.PruneSecurityEvents(secevent.RetentionDays()); err != nil {
				logging.Errorf("[maintenance] prune security events: %v", err)
			} else if n > 0 {
				logging.Infof("[maintenance] pruned %d security event(s)", n)
			}
		}
	}
}

// buildTaskBatch loads the PDF data for each claimed work-queue item and
// constructs pdfTask values. Items that cannot be loaded are returned in the
// skipped slice so the caller can remove them from the queue.
//
// claimedAt is when the items were claimed: the queue phase of each task ends
// there, and its fetch phase (job lookup, PDF download, page count) begins.
func buildTaskBatch(items []db.WorkQueueItem, claimedAt time.Time) (batch []*pdfTask, skipped []string) {
	fetchStart := claimedAt
	for _, item := range items {
		jobRow, err := db.GetJobByID(item.JobID)
		if err != nil || jobRow == nil {
			logging.Warnf("[worker] job %s not found in DB, skipping", item.JobID)
			skipped = append(skipped, item.JobID)
			continue
		}
		if !claimedJobRunnable(jobRow.Status) {
			// A row for a job that already finished is a duplicate delivery.
			// Running it again would re-insert a document that exists and
			// overwrite the job's outcome with that failure.
			logging.Warnf("[worker] job %s is already %s, dropping its work-queue row", item.JobID, jobRow.Status)
			skipped = append(skipped, item.JobID)
			continue
		}

		job := jobs.R.GetByID(item.JobID)
		if job == nil {
			// The job was submitted by another process: restore it into this
			// process's in-memory registry.
			logging.Infof("[worker] job %s not in local registry, restoring from DB (cross-replica)", item.JobID)
			job = jobs.R.Restore(*jobRow)
		}

		filePath, tempFile, err := loadPDFForJob(item)
		if err != nil {
			logging.Errorf("[worker] job %s: load PDF: %v, marking failed", item.JobID, err)
			jobs.R.FailJob(job, "the uploaded PDF could not be loaded from storage")
			skipped = append(skipped, item.JobID)
			continue
		}

		extra := job.Extra()
		meta := Metadata{
			DocID:           strFromExtra(extra, "doc_id"),
			FileName:        strFromExtra(extra, "file_name"),
			Description:     strFromExtra(extra, "description"),
			Authors:         strFromExtra(extra, "authors"),
			PublicationYear: strFromExtra(extra, "publication_year"),
			Version:         strFromExtra(extra, "version"),
			UserName:        strFromExtra(extra, "user_name"),
			UserID:          job.UserID(),
			PageCount:       intFromExtra(extra, "page_count"),
			IsResearchPaper: boolFromExtra(extra, "is_research_paper"),
			Collection:      strFromExtra(extra, "collection"),
			CollectionID:    strFromExtra(extra, "collection_id"),
			ReadLater:       boolFromExtra(extra, "read_later"),
			ContentHash:     strFromExtra(extra, "content_hash"),
			BlobName:        item.BlobName,
			Reembed:         boolFromExtra(extra, "reembed"),
			AttachExisting:  boolFromExtra(extra, "attach_existing"),
			InferTitle:      boolFromExtra(extra, "infer_title"),
			SourceURL:       strFromExtra(extra, "source_url"),
			ImportedVia:     strFromExtra(extra, "imported_via"),
			AutoCollection:  boolFromExtra(extra, "auto_collection"),
			AutoRoute:       strFromExtra(extra, "auto_route"),
			WebCapture:      boolFromExtra(extra, "web_capture"),
			ItemType:        strFromExtra(extra, "item_type"),
			AccessDate:      strFromExtra(extra, "access_date"),
			PubDate:         strFromExtra(extra, "pub_date"),
			Venue:           strFromExtra(extra, "venue"),
			Publisher:       strFromExtra(extra, "publisher"),
			Number:          strFromExtra(extra, "number"),
			Genre:           strFromExtra(extra, "genre"),
			ISBN:            strFromExtra(extra, "isbn"),
			WorkInference:   strFromExtra(extra, "work_inference"),
			WorkExtra:       StringMapFromExtra(extra, "work_extra"),
		}

		var fileSize int64
		if fi, err := os.Stat(filePath); err == nil {
			fileSize = fi.Size()
		}

		// The size is measured here rather than at submit time because this is
		// the one place every ingestion route passes through with the PDF on
		// local disk: upload, URL import, extension, Zotero, .bib and MCP alike.
		meta.FileSizeBytes = fileSize
		// Page count, likewise: the API tier does not parse PDFs, so most
		// routes submit without one. A web capture is HTML until processOne
		// converts it, and is counted then.
		if meta.PageCount == 0 && !meta.WebCapture {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			meta.PageCount = parserexec.PDFPageCount(ctx, filePath)
			cancel()
		}

		batch = append(batch, &pdfTask{
			job:          job,
			filePath:     filePath,
			tempFilePath: tempFile,
			fileSize:     fileSize,
			meta:         meta,
			timings: db.IngestTimings{
				QueueMs: max(0, msBetween(job.StartedAt(), claimedAt)),
				FetchMs: msSince(fetchStart),
			},
		})
		// A batch of several items fetches them one after another; the next
		// item's fetch starts where this one's ended.
		fetchStart = time.Now()
	}
	return
}

// claimedJobRunnable reports whether a claimed work-queue row should be
// processed, given its job's status in the database. Finished jobs are not.
func claimedJobRunnable(status string) bool {
	return !jobs.IsTerminalStatus(status)
}

// loadPDFForJob makes the work-queue item's PDF available on the local
// filesystem and returns a path the rest of the pipeline can use directly.
// When the PDF lives in blob storage it is streamed (no full-file buffering)
// to a temp file; the caller must remove that temp file afterwards. The
// file_path fallback applies only when storage is off and the API and worker
// share a disk.
func loadPDFForJob(item db.WorkQueueItem) (filePath string, tempFile string, err error) {
	if item.BlobName != "" && blob.Enabled() {
		tmp, tmpErr := staging.CreateTemp("techno-rag-resume-*.pdf")
		if tmpErr != nil {
			return "", "", fmt.Errorf("create temp file: %w", tmpErr)
		}
		// Bounded: an unbounded download that stalls holds the pipeline and
		// the job's claim with no stage change, so the job sits in "queued".
		if dlErr := blob.DownloadToFile(item.BlobName, tmp, blob.WorkerDownloadTimeout); dlErr != nil {
			tmp.Close()
			os.Remove(tmp.Name())
			return "", "", dlErr
		}
		if closeErr := tmp.Close(); closeErr != nil {
			os.Remove(tmp.Name())
			return "", "", fmt.Errorf("close temp file: %w", closeErr)
		}
		return tmp.Name(), tmp.Name(), nil
	}

	if item.FilePath != "" {
		if _, statErr := os.Stat(item.FilePath); statErr != nil {
			return "", "", fmt.Errorf("stat local file %s: %w", item.FilePath, statErr)
		}
		return item.FilePath, "", nil
	}

	return "", "", fmt.Errorf("no blob_name and no file_path for job %s", item.JobID)
}

func runPostExtraction(job *jobs.Job, docItems []DocItem, artifactCandidates []ArtifactCandidate, meta Metadata, pdfPath string, timings db.IngestTimings) {
	err := processIndexing(job, docItems, artifactCandidates, meta, pdfPath, timings)
	if err != nil {
		logging.Ctx(job.Context(context.Background())).Errorf("[job %s] failed: %v", job.ID(), err)
		failJob(job, err)
		return
	}
	setStage(job, StageDone)
	job.Complete("done")
}

// enrichmentWorker drains enrichment_queue: rows enqueued by processIndexing
// once the document is searchable. Runs the slow LLM-driven phase off the
// user-visible critical path. Failures are logged and the row is left
// claimed; ReclaimStaleEnrichment in the maintenance loop returns it to the
// queue after staleClaimTimeout, mirroring the extract pipeline's pattern.
func enrichmentWorker() {
	prefix := "[enrichment]"
	claimID := fmt.Sprintf("%s-enrichment", workerID)
	for {
		items, err := db.ClaimEnrichmentBatch(1, claimID)
		if err != nil {
			logging.Errorf("%s claim: %v", prefix, err)
			time.Sleep(pollInterval)
			continue
		}
		if len(items) == 0 {
			time.Sleep(pollInterval)
			continue
		}
		processEnrichmentItem(prefix, items[0])
	}
}

// processEnrichmentItem runs the enrichment phase for a claimed queue row and
// removes the row on success. On error the row stays claimed so the
// maintenance reclaim sweep can retry it later.
func processEnrichmentItem(prefix string, item db.EnrichmentItem) {
	// Enrichment is best-effort. A panic is logged and the row dropped: left
	// claimed, it would be reclaimed and panic again on every sweep.
	defer func() {
		if r := recover(); r != nil {
			ctx := logging.WithUser(logging.WithJob(context.Background(), item.JobID, JobType), item.UserID)
			logging.LogPanic(ctx, "rag.processEnrichmentItem", r)
			if err := db.DeleteEnrichmentItem(item.JobID); err != nil {
				logging.Ctx(ctx).Errorf("%s [job %s] delete enrichment item after panic: %v", prefix, item.JobID, err)
			}
		}
	}()
	processEnrichment(item.JobID, item.DocID, item.UserID, item.IsResearchPaper, item.Page1Text)
	if err := db.DeleteEnrichmentItem(item.JobID); err != nil {
		logging.Errorf("%s [job %s] delete enrichment item: %v", prefix, item.JobID, err)
	}
}

func setStage(job *jobs.Job, stage Stage) {
	job.SetExtra("stage", string(stage))
}

func failJob(job *jobs.Job, err error) {
	job.SetExtra("stage", string(StageFailed))
	job.Fail(err)
	clearPDFPending(job)
}

// clearPDFPending settles an imported row whose PDF this job was bringing in,
// once the job has ended without attaching it: the paper stays in the
// library as a reference, and shows as having no PDF rather than one on its
// way.
func clearPDFPending(job *jobs.Job) {
	extra := job.Extra()
	docID, _ := extra["doc_id"].(string)
	if docID == "" || !boolFromExtra(extra, "attach_existing") {
		return
	}
	if err := db.ClearDocumentPDFPending(docID); err != nil {
		logging.Errorf("[job %s] clear pdf_pending on %s: %v", job.ID(), docID, err)
	}
}

// SubmitJob enqueues a PDF processing job and returns the job ID.
//
// The caller stages the PDF first: it stores it and sets meta.BlobName, or,
// with storage off, leaves it at filePath on a disk the worker shares.
// SubmitJob does not buffer or upload PDF bytes itself.
func SubmitJob(filePath string, meta Metadata) (string, error) {
	blobName := meta.BlobName

	job := jobs.R.StartMulti(JobType, meta.UserID, map[string]any{
		"file_name":         meta.FileName,
		"stage":             string(StageQueued),
		"chunks_count":      0,
		"is_research_paper": meta.IsResearchPaper,
		"file_path":         filePath,
		"blob_name":         blobName,
		"doc_id":            meta.DocID,
		"description":       meta.Description,
		"authors":           meta.Authors,
		"publication_year":  meta.PublicationYear,
		"version":           meta.Version,
		"user_name":         meta.UserName,
		"page_count":        meta.PageCount,
		"collection":        meta.Collection,
		"collection_id":     meta.CollectionID,
		"read_later":        meta.ReadLater,
		"content_hash":      meta.ContentHash,
		"reembed":           meta.Reembed,
		"attach_existing":   meta.AttachExisting,
		"infer_title":       meta.InferTitle,
		"source_url":        meta.SourceURL,
		"imported_via":      meta.ImportedVia,
		"auto_collection":   meta.AutoCollection,
		"auto_route":        meta.AutoRoute,
		"web_capture":       meta.WebCapture,
		"item_type":         meta.ItemType,
		"access_date":       meta.AccessDate,
		"pub_date":          meta.PubDate,
		"venue":             meta.Venue,
		"publisher":         meta.Publisher,
		"number":            meta.Number,
		"genre":             meta.Genre,
		"isbn":              meta.ISBN,
		"work_inference":    meta.WorkInference,
		"work_extra":        meta.WorkExtra,
	})
	if job == nil {
		return "", fmt.Errorf("failed to create job for doc %s", meta.DocID)
	}

	reserveJobStorage(job.ID(), filePath, meta)
	if err := db.EnqueuePDFWork(job.ID(), blobName, filePath); err != nil {
		logging.Errorf("[submit] failed to enqueue work item for job %s: %v", job.ID(), err)
	}
	workerwake.Notify()

	return job.ID(), nil
}

// reserveJobStorage counts what a new ingestion job will store against its
// owner's limits while it is in flight: until it finishes, its document row
// does not carry the PDF's size, and a paper it creates does not exist yet,
// so without this a burst of queued imports would pass every check. The
// route's own reservation (meta.StorageReservation, checked when it was
// taken) is handed to the job; without one the job's PDF and, for a new
// paper, its record are recorded unchecked, as the route checked them
// already. A re-embed stores nothing new.
func reserveJobStorage(jobID, filePath string, meta Metadata) {
	if meta.StorageReservation != "" {
		if err := db.LinkStorageReservation(meta.StorageReservation, jobID); err != nil {
			logging.Errorf("[submit] hand storage reservation to job %s: %v", jobID, err)
		}
		return
	}
	if meta.Reembed || meta.UserID == "" || (filePath == "" && meta.BlobName == "") {
		return
	}
	size := meta.FileSizeBytes
	if size <= 0 && filePath != "" {
		if fi, err := os.Stat(filePath); err == nil {
			size = fi.Size()
		}
	}
	docs := 1
	if meta.AttachExisting {
		docs = 0
	}
	if err := db.ReserveStorageForJob(meta.UserID, jobID, size, docs); err != nil {
		logging.Errorf("[submit] record storage for job %s: %v", jobID, err)
	}
}

// Job is the snapshot of a job returned by the polling endpoints.
type Job struct {
	ID              string    `json:"id"`
	FileName        string    `json:"file_name"`
	Stage           Stage     `json:"stage"`
	Error           string    `json:"error,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	ChunksCount     int       `json:"chunks_count"`
	UserID          string    `json:"user_id,omitempty"`
	IsResearchPaper bool      `json:"is_research_paper"`
	DocID           string    `json:"doc_id,omitempty"`
	Description     string    `json:"description,omitempty"`
	Authors         string    `json:"authors,omitempty"`
	SourceURL       string    `json:"source_url,omitempty"`
	ImportedVia     string    `json:"imported_via,omitempty"`
	// AutoFile is where the worker filed, or proposed filing, a paper that
	// was imported with an automatic destination. Nil otherwise.
	AutoFile *JobAutoFile `json:"auto_file,omitempty"`
	// Type is the job's kind: "pdf", "zotero-import" or "refimport". The
	// importing tray renders a batch import (one row for a whole library)
	// differently from a single paper.
	Type string `json:"type,omitempty"`
	// Batch carries a batch import's progress and tally. Nil for a PDF job.
	Batch *JobBatch `json:"batch,omitempty"`
	// StageProgress is how far a PDF job's current stage has got, where the
	// stage can count its work: pages parsed while extracting, chunks
	// embedded while embedding. Nil otherwise.
	StageProgress *JobStageProgress `json:"stage_progress,omitempty"`
}

// JobStageProgress counts the work of one stage of a PDF job.
type JobStageProgress struct {
	Stage Stage `json:"stage"`
	Done  int   `json:"done"`
	Total int   `json:"total"`
	// Unit is what is counted: "pages" or "chunks".
	Unit string `json:"unit"`
}

// reportStageProgress records how much of a stage's work is done. The count
// lives in the job row's progress columns, its message naming the stage and
// unit ("extracting:pages"), so a count left from an earlier stage is never
// read as the current one's. Writes are throttled; see SetProgressThrottled.
func reportStageProgress(job *jobs.Job, stage Stage, unit string, done, total int) {
	if total <= 0 {
		return
	}
	if done > total {
		done = total
	}
	job.SetProgressThrottled(done, total, string(stage)+":"+unit)
}

// stageProgressFromRow reads back what reportStageProgress recorded, if it
// was recorded for the stage the job is in now.
func stageProgressFromRow(r db.JobRow, stage Stage) *JobStageProgress {
	s, unit, ok := strings.Cut(r.Message, ":")
	if !ok || Stage(s) != stage || r.ProgressTotal <= 0 || unit == "" {
		return nil
	}
	return &JobStageProgress{Stage: stage, Done: r.ProgressCurrent, Total: r.ProgressTotal, Unit: unit}
}

// JobBatch is the progress of a Zotero or reference-file import.
type JobBatch struct {
	Processed int `json:"processed"`
	Total     int `json:"total"`
	// WithPDF papers were queued for ingestion with a PDF, FetchedPDF of them
	// with an open-access copy fetched for them; References were added
	// without one.
	WithPDF    int `json:"with_pdf"`
	FetchedPDF int `json:"fetched_pdf"`
	// SnapshotPDF of WithPDF had their PDF made from a saved web page.
	SnapshotPDF int `json:"snapshot_pdf,omitempty"`
	References  int `json:"references"`
	// Merged counts duplicates of a reference-file import whose details were
	// merged into the paper already in the library: nothing new was added.
	Merged     int      `json:"merged,omitempty"`
	Duplicates int      `json:"duplicates"`
	ErrorCount int      `json:"error_count"`
	Errors     []string `json:"errors,omitempty"`
	// MissingFiles counts attachments a Zotero export named without carrying
	// their file; Missing lists the first of them as "Item: attachment".
	MissingFiles int      `json:"missing_files,omitempty"`
	Missing      []string `json:"missing,omitempty"`
	// Preview is what a Zotero import paused for review would do.
	Preview *BatchPreview `json:"preview,omitempty"`
	// Conflicts is how many entries of a reference-file import wait on the
	// owner to say what to do with a paper the library already has.
	Conflicts int `json:"conflicts,omitempty"`
}

// BatchPreview mirrors zotero.Preview.
type BatchPreview struct {
	Total        int `json:"total"`
	Duplicates   int `json:"duplicates"`
	WithPDF      int `json:"with_pdf"`
	WithoutPDF   int `json:"without_pdf"`
	Notes        int `json:"notes"`
	Collections  int `json:"collections"`
	Tags         int `json:"tags"`
	MissingFiles int `json:"missing_files"`
	Snapshots    int `json:"snapshots"`
}

func batchFromRow(r db.JobRow) *JobBatch {
	b := &JobBatch{Processed: r.ProgressCurrent, Total: r.ProgressTotal}
	if t := intFromExtra(r.Extra, "total_items"); t > b.Total {
		b.Total = t
	}
	switch r.Type {
	case "zotero-import":
		b.WithPDF = intFromExtra(r.Extra, "with_pdf")
		if b.WithPDF == 0 {
			b.WithPDF = intFromExtra(r.Extra, "imported")
		}
		b.FetchedPDF = intFromExtra(r.Extra, "fetched_pdf")
		b.SnapshotPDF = intFromExtra(r.Extra, "snapshot_pdf")
		b.References = intFromExtra(r.Extra, "references") + intFromExtra(r.Extra, "skipped_no_pdf")
		b.Duplicates = intFromExtra(r.Extra, "skipped_duplicates")
		b.ErrorCount = intFromExtra(r.Extra, "error_count")
		b.MissingFiles = intFromExtra(r.Extra, "missing_files")
		b.Missing = stringsFromExtra(r.Extra, "missing")
	case "refimport":
		if _, split := r.Extra["references"]; split {
			// The papers added, by whether a PDF went with them.
			b.WithPDF = intFromExtra(r.Extra, "with_pdf")
			b.FetchedPDF = intFromExtra(r.Extra, "fetched_pdf")
			b.References = intFromExtra(r.Extra, "references")
		} else {
			// Written before imports told the two apart.
			b.WithPDF = intFromExtra(r.Extra, "imported") + intFromExtra(r.Extra, "replaced")
		}
		b.Merged = intFromExtra(r.Extra, "merged")
		b.Duplicates = intFromExtra(r.Extra, "skipped")
		b.ErrorCount = intFromExtra(r.Extra, "failed")
	}
	b.Errors = stringsFromExtra(r.Extra, "errors")
	if b.ErrorCount < len(b.Errors) {
		b.ErrorCount = len(b.Errors)
	}
	if p, ok := r.Extra["preview"].(map[string]any); ok {
		b.Preview = &BatchPreview{
			Total: intFromExtra(p, "total"), Duplicates: intFromExtra(p, "duplicates"),
			WithPDF: intFromExtra(p, "with_pdf"), WithoutPDF: intFromExtra(p, "without_pdf"),
			Notes: intFromExtra(p, "notes"), Collections: intFromExtra(p, "collections"), Tags: intFromExtra(p, "tags"),
			MissingFiles: intFromExtra(p, "missing_files"), Snapshots: intFromExtra(p, "snapshots"),
		}
	}
	b.Conflicts = intFromExtra(r.Extra, "conflict_count")
	return b
}

// JobAutoFile reports an automatic destination on a job, so the upload
// dialog and the importing dock can say where the paper went.
type JobAutoFile struct {
	// Status is "filed" or "suggested".
	Status       string `json:"status"`
	CollectionID string `json:"collection_id"`
	Path         string `json:"path"`
	Shared       bool   `json:"shared,omitempty"`
}

// JobFromRow converts a job row into its API shape (one entry of GET
// /api/user/jobs).
func JobFromRow(r db.JobRow) Job { return rowToJob(r) }

func rowToJob(r db.JobRow) Job {
	stage := Stage("unknown")
	if v, ok := r.Extra["stage"].(string); ok {
		stage = Stage(v)
	}
	// Batch import jobs leave extra.stage as "completed"; the frontend only
	// treats "done" and "failed" as terminal, so the row status decides.
	switch r.Status {
	case "completed":
		stage = "done"
	case "failed", "abandoned", "error":
		// "abandoned" is what a stale Zotero import is marked when a new
		// one replaces it; left as its last stage it would read as running.
		stage = "failed"
	}
	chunksCount := 0
	if v, ok := r.Extra["chunks_count"].(float64); ok {
		chunksCount = int(v)
	}
	isResearchPaper := false
	if v, ok := r.Extra["is_research_paper"].(bool); ok {
		isResearchPaper = v
	}
	fileName := ""
	if v, ok := r.Extra["file_name"].(string); ok {
		fileName = v
	}
	docID := ""
	if v, ok := r.Extra["doc_id"].(string); ok {
		docID = v
	}
	description := ""
	if v, ok := r.Extra["description"].(string); ok {
		description = v
	}
	authors := ""
	if v, ok := r.Extra["authors"].(string); ok {
		authors = v
	}
	sourceURL := ""
	if v, ok := r.Extra["source_url"].(string); ok {
		sourceURL = v
	}
	importedVia := ""
	if v, ok := r.Extra["imported_via"].(string); ok {
		importedVia = v
	}
	var batch *JobBatch
	var stageProgress *JobStageProgress
	if r.Type != JobType {
		batch = batchFromRow(r)
	} else {
		stageProgress = stageProgressFromRow(r, stage)
	}
	return Job{
		ID:              r.ID,
		FileName:        fileName,
		Stage:           stage,
		Error:           r.ErrorMessage,
		CreatedAt:       r.StartedAt,
		ChunksCount:     chunksCount,
		UserID:          r.UserID,
		IsResearchPaper: isResearchPaper,
		DocID:           docID,
		Description:     description,
		Authors:         authors,
		SourceURL:       sourceURL,
		ImportedVia:     importedVia,
		AutoFile:        autoFileFromExtra(r.Extra),
		Type:            r.Type,
		Batch:           batch,
		StageProgress:   stageProgress,
	}
}

func autoFileFromExtra(extra map[string]any) *JobAutoFile {
	status := strFromExtra(extra, "auto_file_status")
	if status == "" {
		return nil
	}
	return &JobAutoFile{
		Status:       status,
		CollectionID: strFromExtra(extra, "auto_file_collection_id"),
		Path:         strFromExtra(extra, "auto_file_path"),
		Shared:       boolFromExtra(extra, "auto_file_shared"),
	}
}

// GetJobs returns a snapshot of all PDF jobs from the database.
func GetJobs() []Job {
	rows, err := db.ListJobsByType(JobType, maxJobHistory)
	if err != nil {
		logging.Errorf("[jobs] GetJobs DB query failed: %v", err)
		return nil
	}
	result := make([]Job, len(rows))
	for i, r := range rows {
		result[i] = rowToJob(r)
	}
	return result
}

// GetIngestJobsByUserID returns the user's PDF, Zotero-import and refimport
// jobs, which the library shows together as in-flight cards. A failed read
// logs and returns nil.
func GetIngestJobsByUserID(userID string) []Job {
	jobs, err := ListIngestJobsByUserID(userID)
	if err != nil {
		logging.Errorf("[jobs] GetIngestJobsByUserID DB query failed: %v", err)
		return nil
	}
	return jobs
}

// ListIngestJobsByUserID is GetIngestJobsByUserID with the read error kept,
// for callers that must not mistake a failed read for an empty list.
func ListIngestJobsByUserID(userID string) ([]Job, error) {
	rows, err := db.ListJobsByUserAndTypes(
		userID,
		[]string{JobType, "zotero-import", "refimport"},
		maxJobHistory,
	)
	if err != nil {
		return nil, err
	}
	result := make([]Job, 0, len(rows))
	for _, r := range rows {
		result = append(result, rowToJob(r))
	}
	return result, nil
}

// HasActivePDFJobsForUser returns true if the user has any queued or in-progress PDF jobs.
func HasActivePDFJobsForUser(userID string) bool {
	hasRunning, err := db.HasRunningJob(userID, JobType)
	if err != nil {
		logging.Errorf("[jobs] HasActivePDFJobsForUser DB query failed: %v", err)
		return false
	}
	return hasRunning
}

// SetChunksCount updates the chunks_count in the job's extra data.
func SetChunksCount(job *jobs.Job, n int) {
	job.SetExtra("chunks_count", n)
}

func strFromExtra(extra map[string]any, key string) string {
	v, _ := extra[key].(string)
	return v
}

func intFromExtra(extra map[string]any, key string) int {
	if v, ok := extra[key].(float64); ok {
		return int(v)
	}
	return 0
}

// StringMapFromExtra reads a map of strings, as a job held in memory carries
// it or as it comes back from the job's stored JSON.
func StringMapFromExtra(extra map[string]any, key string) map[string]string {
	switch v := extra[key].(type) {
	case map[string]string:
		return v
	case map[string]any:
		out := make(map[string]string, len(v))
		for k, x := range v {
			if s, ok := x.(string); ok && s != "" {
				out[k] = s
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	return nil
}

func boolFromExtra(extra map[string]any, key string) bool {
	v, _ := extra[key].(bool)
	return v
}

// dumpFirstPageText writes the header-inclusive first-page extracted text to a
// separate markdown file for debugging (filename: {jobID}-page1-headers.md).
// Only active when the DEBUG_DUMP environment variable is set.
func dumpFirstPageText(jobID, text string) {
	if os.Getenv("DEBUG_DUMP") == "" {
		return
	}
	if err := os.MkdirAll(markdownScratchDir, 0o755); err != nil {
		logging.Errorf("[job %s] mkdir markdown-scratch: %v", jobID, err)
		return
	}
	name := jobID + "-page1-headers.md"
	path := filepath.Join(markdownScratchDir, name)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		logging.Errorf("[job %s] write markdown-scratch page1: %v", jobID, err)
	}
}

// dumpExtractedText writes the full extracted text to a markdown file for debugging.
// Only active when the DEBUG_DUMP environment variable is set.
func dumpExtractedText(job *jobs.Job, items []DocItem) {
	if os.Getenv("DEBUG_DUMP") == "" {
		return
	}
	if err := os.MkdirAll(markdownScratchDir, 0o755); err != nil {
		logging.Errorf("[job %s] mkdir markdown-scratch: %v", job.ID(), err)
		return
	}

	var b strings.Builder
	for _, it := range items {
		if it.Heading != "" {
			b.WriteString("## ")
			b.WriteString(it.Heading)
			b.WriteByte('\n')
		}
		b.WriteString(it.Text)
		b.WriteString("\n\n")
	}

	name := job.ID() + ".md"
	path := filepath.Join(markdownScratchDir, name)
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		logging.Errorf("[job %s] write markdown-scratch: %v", job.ID(), err)
		return
	}
}

// GetPDFJobForUser returns one ingestion job, or nil when there is no such job
// or it belongs to someone else. The caller cannot tell the two apart, on
// purpose, so a job id cannot be used to probe another user's uploads.
func GetPDFJobForUser(jobID, userID string) (*Job, error) {
	row, err := db.GetJobByID(jobID)
	if err != nil || row == nil {
		return nil, err
	}
	if row.UserID != userID || row.Type != JobType {
		return nil, nil
	}
	j := rowToJob(*row)
	return &j, nil
}

// ListPDFJobsForUser returns the user's most recent ingestion jobs, newest
// first.
func ListPDFJobsForUser(userID string, limit int) ([]Job, error) {
	rows, err := db.ListJobsByUserAndType(userID, JobType, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(rows))
	for _, r := range rows {
		out = append(out, rowToJob(r))
	}
	return out, nil
}

// stringsFromExtra reads a list of strings from a job's extras, which hold it
// as []string until persisted and as []any once read back from the row.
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

// RemoveStagedFiles deletes uploads staged for jobs or confirmations that no
// longer exist (db.PurgeFailedJobs, db.PurgeStalePendingUploads), best-effort:
// one that is already gone is not an error. who names the caller in the log.
func RemoveStagedFiles(who string, files []db.StagedFile) {
	for _, f := range files {
		if f.BlobName != "" {
			if err := blob.DeletePDF(f.BlobName); err != nil {
				logging.Errorf("[%s] delete staged blob %s: %v", who, f.BlobName, err)
			}
		}
		if f.FilePath != "" {
			if err := os.Remove(f.FilePath); err != nil && !os.IsNotExist(err) {
				logging.Errorf("[%s] delete staged file %s: %v", who, f.FilePath, err)
			}
		}
	}
}
