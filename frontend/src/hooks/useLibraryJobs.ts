import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { authFetch } from "../lib/authFetch";
import type { UploadJob, UserDocument, JobStatus } from "../types/library";
import type { QueuedFileInfo } from "../components/UploadPage";
import { exampleShelf as computeExampleShelf, useExampleImportState } from "../lib/exampleCollection";
import {
  eventTouchesDocuments,
  useUserEvents,
  useUserEventsStatus,
  type CitationJobState,
} from "../lib/userEvents";

// ── useLibraryJobs ─────────────────────────────────────────────
// Upload-job and citation-count-job state. While the user event stream is
// open it carries all of it: a snapshot on connect, then each job's current
// state as it changes, so there are no timers at all. While it is down
// nothing is polled: the snapshot it sends on reconnecting catches up.
// Job events arrive in bursts (a Zotero import emits several per PDF); the
// REST reads they trigger are folded together over this window.
const EVENT_COALESCE_MS = 300;
// A batch import adds papers without a PDF job of their own to announce them,
// so while one advances the library is re-read at most this often.
const BATCH_DOCS_REFRESH_MS = 4000;

/** A Zotero or reference-file import: one job standing for a whole library. */
export function isBatchJob(job: Pick<UploadJob, "type">): boolean {
  return !!job.type && job.type !== "pdf";
}

function isTerminalStage(stage: string): boolean {
  return stage === "done" || stage === "failed";
}

/** Job types GET /api/user/jobs lists; an event for one of these without a
 *  `job` payload means the list should be re-read. */
const LISTED_JOB_TYPES = new Set(["pdf", "zotero-import", "refimport"]);
/** GET /jobs returns at most this many (backend rag.maxJobHistory). Merged
 *  events are trimmed to it too, or a long-lived tab's list never shrinks. */
const MAX_JOB_HISTORY = 500;
/** A reconnect quicker than this (a proxy closing a long-lived response, a
 *  network blip) is not a gap worth re-downloading the library for: any job
 *  that moved in it shows up in the snapshot's job list itself. */
const DOCS_GAP_MS = 30_000;

export function useLibraryJobs(
  documents: UserDocument[],
  onDocumentsChange: () => void,
) {
  const onDocumentsChangeRef = useRef(onDocumentsChange);
  useEffect(() => { onDocumentsChangeRef.current = onDocumentsChange; });

  // ── In-flight uploads ──
  const [queuedFiles, setQueuedFiles] = useState<QueuedFileInfo[]>([]);
  const [activeJobs, setActiveJobs] = useState<UploadJob[]>([]);
  const [allJobs, setAllJobs] = useState<UploadJob[]>([]);
  const prevJobStagesRef = useRef<Map<string, string>>(new Map());
  const prevBatchProcessedRef = useRef<Map<string, number>>(new Map());
  const lastBatchRefreshRef = useRef(0);
  // Batch imports seen running in this session: their outcome stays in the
  // tray until dismissed. One that finished before the page loaded is old
  // news and is not resurfaced.
  const seenActiveBatchIdsRef = useRef<Set<string>>(new Set());
  const [dismissedBatchIds, setDismissedBatchIds] = useState<Set<string>>(new Set());

  const handleFileQueued = useCallback((info: QueuedFileInfo) => {
    setQueuedFiles((prev) => [...prev, info]);
  }, []);

  const handleFileTitleResolved = useCallback(
    (localId: string, patch: { title?: string; authors?: string; isResearchPaper?: boolean }) => {
      setQueuedFiles((prev) =>
        prev.map((f) =>
          f.localId === localId
            ? {
                ...f,
                title: patch.title ?? f.title,
                authors: patch.authors ?? f.authors,
                isResearchPaper: patch.isResearchPaper ?? f.isResearchPaper,
              }
            : f,
        ),
      );
    },
    [],
  );

  const handleFileFailed = useCallback((localId: string) => {
    setQueuedFiles((prev) => prev.filter((f) => f.localId !== localId));
  }, []);

  // Document re-reads are folded together: a burst of finished jobs should
  // re-download the library once, not once per job.
  const docsTimerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const refreshDocuments = useCallback(() => {
    docsTimerRef.current ??= setTimeout(() => {
      docsTimerRef.current = undefined;
      onDocumentsChangeRef.current();
    }, EVENT_COALESCE_MS);
  }, []);
  useEffect(() => () => clearTimeout(docsTimerRef.current), []);

  // The job list as last applied, so a single job's update can be merged in.
  const allJobsRef = useRef<UploadJob[]>([]);

  // Applies a full job list, from a poll, a snapshot or a merged event.
  const applyJobs = useCallback((data: UploadJob[]) => {
    allJobsRef.current = data;
    const prev = prevJobStagesRef.current;
    let needsRefetch = false;
    for (const job of data) {
      const prevStage = prev.get(job.id);
      const wasTerminal = prevStage === "done" || prevStage === "failed";
      const isTerminal = job.stage === "done" || job.stage === "failed";
      if (isTerminal && prevStage && !wasTerminal) {
        needsRefetch = true;
      }
      // The rag pipeline inserts the document into Postgres at the
      // start of "saving"; refetch then so the placeholder card is
      // replaced immediately rather than on the slow library poll.
      if (job.stage === "saving" && prevStage && prevStage !== "saving" && prevStage !== "done" && prevStage !== "failed") {
        needsRefetch = true;
      }
      prev.set(job.id, job.stage);
      if (isBatchJob(job)) {
        if (!isTerminalStage(job.stage)) seenActiveBatchIdsRef.current.add(job.id);
        const processed = job.batch?.processed ?? 0;
        const prevProcessed = prevBatchProcessedRef.current.get(job.id);
        prevBatchProcessedRef.current.set(job.id, processed);
        if (prevProcessed !== undefined && processed > prevProcessed
            && Date.now() - lastBatchRefreshRef.current > BATCH_DOCS_REFRESH_MS) {
          lastBatchRefreshRef.current = Date.now();
          needsRefetch = true;
        }
      }
    }
    if (needsRefetch) refreshDocuments();

    setAllJobs(data);
    const running = data.filter((j) => !isTerminalStage(j.stage));
    setActiveJobs(running);

    const doneFileNames = new Set(
      data.filter((j) => isTerminalStage(j.stage) && !isBatchJob(j)).map((j) => j.file_name)
    );
    setQueuedFiles((prev) => prev.filter((f) => !doneFileNames.has(f.fileName)));
  }, [refreshDocuments]);

  const pollJobs = useCallback(() => {
    authFetch("/api/user/jobs", { credentials: "include" })
      .then((r) => r.json())
      .then((data: UploadJob[]) => {
        if (Array.isArray(data)) applyJobs(data);
      })
      .catch(() => {});
  }, [applyJobs]);

  /** Merges one job's current state into the list: replaced in place, or
   *  put first when new (the list is newest first). */
  const applyJobUpdate = useCallback((job: UploadJob) => {
    const list = allJobsRef.current;
    const i = list.findIndex((j) => j.id === job.id);
    applyJobs(i === -1 ? [job, ...list].slice(0, MAX_JOB_HISTORY) : list.map((j, k) => (k === i ? job : j)));
    // A job first seen already saving or finished has no earlier stage for
    // applyJobs to compare against, but its paper may already be there.
    if (i === -1 && eventTouchesDocuments({ stage: job.stage })) refreshDocuments();
  }, [applyJobs, refreshDocuments]);

  // Build lookup: fileName -> active job
  const jobByFileName = useMemo(() => {
    const map = new Map<string, UploadJob>();
    for (const job of activeJobs) map.set(job.file_name, job);
    return map;
  }, [activeJobs]);

  // ── Batch imports (Zotero, .bib/.ris) ──
  // One umbrella job per imported library. It shows as a single row in the
  // importing tray (stage, progress, and the tally once it finishes); the PDF
  // jobs it dispatches show beside it like any other upload.
  const batchJobs = useMemo(
    () => allJobs.filter((j) => isBatchJob(j)
      && !dismissedBatchIds.has(j.id)
      && (!isTerminalStage(j.stage) || seenActiveBatchIdsRef.current.has(j.id))),
    [allJobs, dismissedBatchIds],
  );
  const dismissBatchJob = useCallback((jobId: string) => {
    setDismissedBatchIds((prev) => new Set(prev).add(jobId));
  }, []);

  // Placeholder cards: queued files + active PDF jobs without a matching
  // document. Batch jobs are not papers and never get one.
  const placeholderCards = useMemo(() => {
    const docFileNames = new Set(documents.map((d) => d.file_name));
    const fromQueued = queuedFiles.filter((f) => !docFileNames.has(f.fileName));
    const queuedFileNames = new Set(queuedFiles.map((f) => f.fileName));
    const fromJobs: QueuedFileInfo[] = activeJobs
      .filter((j) => !isBatchJob(j) && !docFileNames.has(j.file_name) && !queuedFileNames.has(j.file_name))
      .map((j) => ({
        localId: j.id,
        fileName: j.file_name,
        title: j.description || j.file_name,
        authors: j.authors || "",
        collection: "",
        isResearchPaper: j.is_research_paper,
      }));
    return [...fromQueued, ...fromJobs];
  }, [queuedFiles, documents, activeJobs]);

  /** Anything on its way into the library: a paper, or a whole library. */
  const hasActiveImports = placeholderCards.length > 0 || activeJobs.some(isBatchJob);

  // The example shelf a new account can start from: while it is arriving the
  // onboarding progress view shows it, and the importing dock stands down.
  const exampleImport = useExampleImportState();
  const exampleImporting = exampleImport.status === "running";
  const exampleCopying = exampleImport.status === "running" && !!exampleImport.copying;
  const exampleShelf = useMemo(() => {
    const activeStageByFileName = new Map<string, string>();
    for (const job of activeJobs) activeStageByFileName.set(job.file_name, job.stage);
    return computeExampleShelf({
      importing: exampleImporting,
      copying: exampleCopying,
      documentFileNames: documents.map((d) => d.file_name),
      queuedLocalIds: queuedFiles.map((f) => f.localId),
      activeStageByFileName,
    });
  }, [exampleImporting, exampleCopying, documents, queuedFiles, activeJobs]);

  // ── Citation-count job ──
  const [citationCountJob, setCitationCountJob] = useState<JobStatus | null>(null);
  const prevCitationJobActiveRef = useRef(false);
  const applyCitation = useCallback((data: CitationJobState) => {
    if (!data || typeof data.status !== "string") return;
    if (data.status === "idle" || data.status === "done") {
      if (prevCitationJobActiveRef.current) refreshDocuments();
      prevCitationJobActiveRef.current = false;
      setCitationCountJob(null);
    } else {
      prevCitationJobActiveRef.current = true;
      setCitationCountJob({
        status: data.status,
        progress: data.progress ?? 0,
        done: data.done ?? 0,
        total: data.total ?? 0,
        message: data.message,
      });
    }
  }, [refreshDocuments]);

  const pollCitation = useCallback(() => {
    authFetch("/api/user/citation-count-job", { credentials: "include" })
      .then((r) => r.json())
      .then(applyCitation)
      .catch(() => {});
  }, [applyCitation]);

  // ── Live updates ──
  // The snapshot arrives on every (re)connect, so it also covers catching up
  // after the tab was hidden or the connection dropped. A job event carries
  // the job's current state; one without it (an older backend, a row that
  // could not be read) falls back to re-reading what it can affect, folded
  // together over a short window.
  const pendingReadsRef = useRef({ jobs: false, citation: false, timer: undefined as ReturnType<typeof setTimeout> | undefined });
  useEffect(() => () => clearTimeout(pendingReadsRef.current.timer), []);
  const queueReads = useCallback((jobs: boolean, citation: boolean) => {
    const p = pendingReadsRef.current;
    p.jobs ||= jobs;
    p.citation ||= citation;
    p.timer ??= setTimeout(() => {
      p.timer = undefined;
      if (p.jobs) pollJobs();
      if (p.citation) pollCitation();
      p.jobs = p.citation = false;
    }, EVENT_COALESCE_MS);
  }, [pollJobs, pollCitation]);

  const snapshotsSeenRef = useRef(0);
  // When the stream last stopped being open; null while it is.
  const lostAtRef = useRef<number | null>(null);
  useUserEvents({
    snapshot: (snap) => {
      const known = prevJobStagesRef.current;
      // A job that came and went unseen: applyJobs has no earlier stage to
      // compare against, so it would not re-read the library for it.
      const unseenFinished = Array.isArray(snap.jobs)
        && snap.jobs.some((j) => !known.has(j.id) && eventTouchesDocuments({ stage: j.stage }));
      if (Array.isArray(snap.jobs)) applyJobs(snap.jobs);
      applyCitation(snap.citation);
      const gap = lostAtRef.current === null ? 0 : Date.now() - lostAtRef.current;
      lostAtRef.current = null;
      // A later snapshot may follow a gap (hidden tab, dropped connection,
      // lost events) in which the library changed; re-read it once then.
      if (snapshotsSeenRef.current++ > 0 && (snap.resync || unseenFinished || gap > DOCS_GAP_MS)) {
        refreshDocuments();
      }
    },
    job: (ev) => {
      if (ev.job) {
        applyJobUpdate(ev.job);
        return;
      }
      if (ev.citation) {
        applyCitation(ev.citation);
        return;
      }
      const type = ev.type ?? "";
      queueReads(!type || LISTED_JOB_TYPES.has(type), !type || type.startsWith("citation"));
      // Other jobs (a citing-papers backfill, say) may still have changed
      // documents when they finish.
      if (!type || eventTouchesDocuments(ev)) refreshDocuments();
    },
  });

  // Note when the stream stops being open, so the next snapshot knows how
  // long the gap was.
  const streamStatus = useUserEventsStatus();
  useEffect(() => {
    if (streamStatus !== "open") lostAtRef.current ??= Date.now();
  }, [streamStatus]);

  // ── PDF job cancel ──
  const handleCancel = useCallback(async (jobId: string) => {
    try {
      await authFetch(`/api/user/jobs/${jobId}`, { method: "DELETE", credentials: "include" });
    } catch {
      // ignore — next poll reflects current state
    }
    onDocumentsChangeRef.current();
  }, []);

  // ── Batch import confirm (Zotero preview) ──
  const confirmBatchJob = useCallback(async (jobId: string) => {
    try {
      await authFetch(`/api/user/zotero-import/${encodeURIComponent(jobId)}/confirm`, { method: "POST", credentials: "include" });
    } catch {
      // the next poll shows whether it started
    }
    pollJobs();
  }, [pollJobs]);

  // ── PDF job retry ──
  const [retryingJobIds, setRetryingJobIds] = useState<Set<string>>(new Set());

  const handleRetry = useCallback(async (jobId: string) => {
    setRetryingJobIds((prev) => new Set(prev).add(jobId));
    try {
      await authFetch(`/api/user/jobs/${jobId}/retry`, { method: "POST", credentials: "include" });
      // The new job will appear in the next poll cycle.
    } catch {
      // Silently ignore — the next poll will reflect current state.
    } finally {
      setRetryingJobIds((prev) => {
        const next = new Set(prev);
        next.delete(jobId);
        return next;
      });
    }
  }, []);

  return {
    // Upload jobs
    queuedFiles,
    activeJobs,
    allJobs,
    jobByFileName,
    placeholderCards,
    hasActiveImports,
    exampleShelf,
    handleFileQueued,
    handleFileTitleResolved,
    handleFileFailed,
    // Citation count job
    citationCountJob,
    // Batch imports (Zotero, .bib/.ris)
    batchJobs,
    dismissBatchJob,
    confirmBatchJob,
    // Re-read the job list now (after a review is submitted, say).
    refreshJobs: pollJobs,
    // PDF job retry / cancel
    retryingJobIds,
    handleRetry,
    handleCancel,
  };
}
