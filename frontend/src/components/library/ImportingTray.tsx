import { useEffect, useRef, useState } from "react";
import BottomStack from "../BottomStack";
import type { UploadJob } from "../../types/library";
import type { QueuedFileInfo } from "../UploadPage";
import { rangeFor } from "./UploadProgress";
import BatchImportRow from "./BatchImportRow";
import { batchAdded, batchAwaitsOwner, batchFraction, batchProgressText, batchSourceLabel } from "../../lib/zoteroImport";
import {
  batchRemainingMs, formatEta, newSession, observe, smoothEta, summarize, trackedFileFraction,
  type BatchRate, type ImportSession,
} from "../../lib/importProgress";

// Stages grouped for the summary line, in pipeline order. "processing" is
// folded into "extracting" and "indexing" into "embedding", the same way
// they're treated in the modal index.
const SUMMARY_STAGES: { key: string; label: string }[] = [
  { key: "queued",     label: "waiting" },
  { key: "extracting", label: "reading" },
  { key: "embedding",  label: "preparing" },
  { key: "saving",     label: "almost ready" },
];

// Order used to sort rows in the expanded list. Failed rows sort first (need
// attention), then active rows in pipeline progression with the most-advanced
// stages near the top, then queued last.
const STAGE_RANK: Record<string, number> = {
  failed:     0,
  saving:     1,
  indexing:   2,
  embedding:  3,
  extracting: 4,
  processing: 4,
  queued:     5,
};

/** What the Add dialog says while it reads a file's metadata, so the tray
 *  calls the same step by the same name. */
const PRE_JOB_LABEL = "Reading metadata…";

/** How long the tray says imports have landed before it goes. */
const COMPLETION_MS = 5000;

function rowStageLabel(r: { stage: string; preJob?: boolean }): string {
  if (r.stage === "failed") return "Failed";
  if (r.preJob) return PRE_JOB_LABEL;
  return rangeFor(r.stage).label;
}

function summaryStageKey(stage: string, preJob?: boolean): string {
  // Reading the metadata is reading the file, as far as the reader can tell.
  if (preJob) return "extracting";
  if (stage === "processing") return "extracting";
  if (stage === "indexing") return "embedding";
  return stage;
}

function truncateFilename(name: string, max = 48): string {
  if (name.length <= max) return name;
  const dot = name.lastIndexOf(".");
  if (dot < 0 || name.length - dot > 8) return name.slice(0, max - 1) + "…";
  const ext = name.slice(dot);
  return name.slice(0, max - ext.length - 1) + "…" + ext;
}

function formatDuration(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return rem === 0 ? `${m}m` : `${m}m ${rem}s`;
}

// Map a job's error string to a short user-facing reason. Falls back to a
// generic phrase when the error is missing or opaque.
function failureReason(err?: string): string {
  if (!err) return "import failed";
  const m = err.toLowerCase();
  if (m.includes("password") || m.includes("encrypted")) return "PDF is password-protected";
  if (m.includes("duplicate") || m.includes("already")) return "already in your library";
  if (m.includes("too large") || m.includes("size")) return "file too large";
  if (m.includes("network") || m.includes("timeout") || m.includes("fetch")) return "network error";
  if (m.includes("unsupported") || m.includes("format") || m.includes("not a pdf")) return "unsupported format";
  if (m.includes("extract") || m.includes("parse")) return "couldn't extract text";
  // Truncate raw error for unknown shapes; keep it readable.
  const trimmed = err.trim().replace(/\s+/g, " ");
  return trimmed.length > 80 ? trimmed.slice(0, 77) + "…" : trimmed;
}

/** "12 of 30 pages" while the backend is counting the row's current stage. */
function stageCountLabel(r: { stage: string; job: UploadJob | null }): string | null {
  const p = r.job?.stage_progress;
  if (!p || p.total <= 0 || p.stage !== r.stage) return null;
  return `${Math.min(p.done, p.total)} of ${p.total} ${p.unit}`;
}

interface TrayRow {
  localId: string;
  fileName: string;
  title: string;
  job: UploadJob | null;
  /** The pipeline's stage; "queued" also stands for a file whose job does
   *  not exist yet (see `preJob`). */
  stage: string;
  /** Added in the Add dialog, which is still reading the file's metadata:
   *  there is no job to wait on yet. */
  preJob?: boolean;
  sourceUrl?: string;
  importedVia?: string;
  startedAt?: number;
}

function hostnameFor(url: string): string {
  try { return new URL(url).hostname.replace(/^www\./, ""); } catch { return url; }
}

function ExtensionBadge({ sourceUrl }: { sourceUrl?: string }) {
  const label = sourceUrl
    ? `Imported via browser extension from ${sourceUrl}`
    : "Imported via browser extension";
  return (
    <span
      className="importing-tray__row-extension"
      title={label}
      aria-label={label}
    >
      <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M3 8h6V4a2 2 0 0 1 4 0v4h6a2 2 0 0 1 2 2v4h-2.5a2.5 2.5 0 1 0 0 5H21v2a2 2 0 0 1-2 2h-4v-2.5a2.5 2.5 0 1 0-5 0V21H5a2 2 0 0 1-2-2v-4h2.5a2.5 2.5 0 1 0 0-5H3Z" />
      </svg>
      {sourceUrl && <span className="importing-tray__row-source">{hostnameFor(sourceUrl)}</span>}
    </span>
  );
}

interface ImportingTrayProps {
  placeholderCards: QueuedFileInfo[];
  jobByFileName: Map<string, UploadJob>;
  allJobs: UploadJob[];
  onProgressModalOpen: (fileName: string) => void;
  onCancelJob: (jobId: string) => void;
  onRetryJob: (jobId: string) => void;
  /** Zotero / reference-file imports to show as one row each. */
  batchJobs?: UploadJob[];
  onDismissBatch?: (jobId: string) => void;
  onConfirmBatch?: (jobId: string) => Promise<void> | void;
  onReviewBatch?: (jobId: string) => void;
}

export default function ImportingTray({
  placeholderCards, jobByFileName, allJobs,
  onProgressModalOpen, onCancelJob, onRetryJob,
  batchJobs = [], onDismissBatch, onConfirmBatch, onReviewBatch,
}: ImportingTrayProps) {
  const activeBatches = batchJobs.filter((j) => j.stage !== "done" && j.stage !== "failed");
  const finishedBatches = batchJobs.filter((j) => j.stage === "done" || j.stage === "failed");
  // ── Build rows from active placeholders + orphaned failed jobs ──
  // Failed jobs are surfaced here so they can be retried, even once
  // useLibraryJobs has dropped them from placeholderCards.
  const [dismissedIds, setDismissedIds] = useState<Set<string>>(new Set());

  const rows: TrayRow[] = [];
  for (const info of placeholderCards) {
    if (dismissedIds.has(info.localId)) continue;
    const job = jobByFileName.get(info.fileName) ?? null;
    rows.push({
      localId: info.localId,
      fileName: info.fileName,
      title: info.title || info.fileName,
      job,
      stage: job?.stage ?? "queued",
      preJob: !job,
      sourceUrl: job?.source_url,
      importedVia: job?.imported_via,
      startedAt: job?.created_at ? Date.parse(job.created_at) : undefined,
    });
  }
  const placeholderFileNames = new Set(placeholderCards.map((p) => p.fileName));
  for (const j of allJobs) {
    if (j.stage !== "failed") continue;
    if (j.type && j.type !== "pdf") continue;
    if (placeholderFileNames.has(j.file_name)) continue;
    if (dismissedIds.has(`failed-${j.id}`) || dismissedIds.has(j.id)) continue;
    rows.push({
      localId: `failed-${j.id}`,
      fileName: j.file_name,
      title: j.description || j.file_name,
      job: j,
      stage: "failed",
      sourceUrl: j.source_url,
      importedVia: j.imported_via,
      startedAt: j.created_at ? Date.parse(j.created_at) : undefined,
    });
  }

  rows.sort((a, b) => {
    const ra = STAGE_RANK[a.stage] ?? 99;
    const rb = STAGE_RANK[b.stage] ?? 99;
    if (ra !== rb) return ra - rb;
    return (a.startedAt ?? 0) - (b.startedAt ?? 0);
  });

  // ── Stage breakdown for the summary line ────────────────────────
  const stageCounts = new Map<string, number>();
  let failedCount = 0;
  for (const r of rows) {
    if (r.stage === "failed") { failedCount += 1; continue; }
    const key = summaryStageKey(r.stage, r.preJob);
    stageCounts.set(key, (stageCounts.get(key) ?? 0) + 1);
  }
  const activeCount = rows.length - failedCount;

  // ── Session progress and remaining time ─────────────────────────
  // Every file seen since the tray last went idle stays in the count, so
  // finished files hold the bar up instead of dropping out of an average of
  // whatever is still in flight. See lib/importProgress.
  const renderNow = Date.now();
  const sessionRef = useRef<ImportSession | null>(null);
  sessionRef.current = observe(
    sessionRef.current ?? newSession(renderNow),
    rows.map((r) => ({ key: r.fileName, stage: r.stage, createdAt: r.startedAt, reported: r.job?.stage_progress })),
    renderNow,
  );
  const session = sessionRef.current;
  const progress = summarize(session, renderNow);

  // A batch import's item count is real progress; its PDFs are then
  // processed like any upload, so the two are weighed together.
  const batchRatesRef = useRef<Map<string, BatchRate>>(new Map());
  let batchMean = 0;
  let batchEta = 0;
  for (const j of activeBatches) {
    batchMean += batchFraction(j) / activeBatches.length;
    if (j.stage === "importing" && j.batch) {
      const rate = batchRatesRef.current.get(j.id);
      if (!rate) batchRatesRef.current.set(j.id, { since: renderNow, processedAtSince: j.batch.processed });
      const rem = batchRemainingMs(rate, j.batch.processed, j.batch.total, renderNow);
      if (rem !== null && rem > batchEta) batchEta = rem;
    }
  }
  const pdfsInFlight = activeCount > 0;
  const meanProgress = activeBatches.length > 0
    ? (pdfsInFlight ? (batchMean + progress.fraction) / 2 : batchMean)
    : progress.fraction;

  // Smoothed so a stage change nudges the estimate rather than jolting it;
  // between changes it counts down with the clock. Left out while nothing is
  // moving (all queued, or overdue with no count to go on): a figure that
  // stands still while the elapsed time runs reads as broken.
  const rawEtaMs = Math.max(progress.estimating ? progress.remainingMs : 0, batchEta);
  const etaRef = useRef<{ shown: number | null; at: number }>({ shown: null, at: 0 });
  const etaMs = rawEtaMs > 0 ? smoothEta(etaRef.current.shown, renderNow - etaRef.current.at, rawEtaMs) : 0;
  etaRef.current = { shown: rawEtaMs > 0 ? etaMs : null, at: renderNow };

  // Most-advanced active row — drives the collapsed "current focus" subline.
  const focusRow = rows.find((r) => r.stage !== "failed");

  // ── Live tick for elapsed timers ───────────────────────────────
  // Ticks while there are active rows so the collapsed batch-elapsed
  // counter and per-row elapsed labels both stay current.
  const [now, setNow] = useState(() => Date.now());

  // ── Completion: a brief "done" before the tray goes ──────────────
  // Counted as files leave the tray: one that had a job and never failed has
  // landed in the library. One dropped before it had a job (a duplicate, or
  // a file the Add dialog could not read) was never imported and says so
  // there, so it is not counted here.
  const [completionPulse, setCompletionPulse] = useState<number | null>(null);
  const rowSig = rows.map((r) => `${r.localId}\t${r.job ? 1 : 0}\t${r.stage === "failed" ? 1 : 0}`).join("\n");
  const seenRowsRef = useRef<Map<string, { job: boolean; failed: boolean }>>(new Map());
  const landedRef = useRef(0);
  useEffect(() => {
    const seen = seenRowsRef.current;
    const current = new Set<string>();
    for (const line of rowSig ? rowSig.split("\n") : []) {
      const [id, job, failed] = line.split("\t");
      current.add(id);
      const prev = seen.get(id);
      seen.set(id, { job: (prev?.job ?? false) || job === "1", failed: (prev?.failed ?? false) || failed === "1" });
    }
    const hadRows = seen.size > current.size || [...seen.keys()].some((id) => !current.has(id));
    for (const [id, f] of seen) {
      if (current.has(id)) continue;
      if (f.job && !f.failed) landedRef.current += 1;
      seen.delete(id);
    }
    if (hadRows && current.size === 0 && batchJobs.length === 0) {
      const n = landedRef.current;
      landedRef.current = 0;
      if (n > 0) setCompletionPulse(n);
    }
  }, [rowSig, batchJobs.length]);
  useEffect(() => {
    if (completionPulse === null) return;
    const id = window.setTimeout(() => setCompletionPulse(null), COMPLETION_MS);
    return () => window.clearTimeout(id);
  }, [completionPulse]);
  // New work replaces the "done" line at once.
  useEffect(() => {
    if (rows.length > 0 || batchJobs.length > 0) setCompletionPulse(null);
  }, [rows.length, batchJobs.length]);

  // ── Expand/collapse with session persistence ────────────────────
  const [expanded, setExpanded] = useState<boolean>(() => {
    if (typeof window === "undefined") return false;
    return window.localStorage.getItem("importing-tray:expanded") === "1";
  });
  // Auto-expand on first failure of a session so the user sees what broke.
  // A batch import that finishes opens the panel too: its tally is the
  // outcome, and the collapsed header has room for only part of it.
  const failedBatchCount = finishedBatches.filter((j) => j.stage === "failed").length;
  const sawFailureRef = useRef(false);
  useEffect(() => {
    const anyFailed = failedCount + failedBatchCount > 0;
    if (anyFailed && !sawFailureRef.current) {
      sawFailureRef.current = true;
      setExpanded(true);
    }
    if (!anyFailed) sawFailureRef.current = false;
  }, [failedCount, failedBatchCount]);
  // An import that stopped to ask something opens the panel, where the
  // question and its buttons are.
  const waitingIds = activeBatches.filter(batchAwaitsOwner).map((j) => j.id).join(",");
  useEffect(() => {
    if (waitingIds) setExpanded(true);
  }, [waitingIds]);
  const finishedBatchCount = finishedBatches.length;
  const prevFinishedBatchRef = useRef(finishedBatchCount);
  useEffect(() => {
    if (finishedBatchCount > prevFinishedBatchRef.current) setExpanded(true);
    prevFinishedBatchRef.current = finishedBatchCount;
  }, [finishedBatchCount]);

  // The collapsed header shows batch-elapsed too, so the tick runs whenever
  // there is active work, expanded or not.
  const tickActive = activeCount > 0 || activeBatches.length > 0;
  useEffect(() => {
    if (!tickActive) return;
    const id = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [tickActive]);

  const batchElapsedMs = progress.total > 0 ? Math.max(0, now - progress.startedAt) : 0;

  function toggleExpanded() {
    setExpanded((v) => {
      const next = !v;
      try { window.localStorage.setItem("importing-tray:expanded", next ? "1" : "0"); } catch {/* localStorage may be unavailable */}
      return next;
    });
  }

  // ── Inline confirm for "Cancel all" ─────────────────────────────
  const [confirmingCancel, setConfirmingCancel] = useState(false);
  useEffect(() => {
    if (!confirmingCancel) return;
    const id = window.setTimeout(() => setConfirmingCancel(false), 4000);
    return () => window.clearTimeout(id);
  }, [confirmingCancel]);

  // ── Esc collapses the panel; Cmd/Ctrl+. hides the entire dock ──
  const [hidden, setHidden] = useState(false);
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key === "Escape" && expanded) { setExpanded(false); return; }
      if ((e.metaKey || e.ctrlKey) && e.key === ".") { e.preventDefault(); setHidden((v) => !v); }
    };
    window.addEventListener("keydown", handler);
    return () => window.removeEventListener("keydown", handler);
  }, [expanded]);
  // Reset hidden when the queue empties so the next batch re-shows the dock.
  const nothingShown = rows.length === 0 && batchJobs.length === 0;
  useEffect(() => { if (nothingShown && completionPulse === null) setHidden(false); }, [nothingShown, completionPulse]);

  if (nothingShown && completionPulse === null) return null;
  if (hidden) return null;

  // ── Summary text ────────────────────────────────────────────────
  const isCompletion = nothingShown && completionPulse !== null;
  const allFailed = activeBatches.length === 0 && activeCount === 0
    && (rows.length > 0 || failedBatchCount > 0) && finishedBatches.every((j) => j.stage === "failed");
  const batchOnlyFinished = activeBatches.length === 0 && rows.length === 0 && finishedBatches.length > 0;
  // Every import left is waiting for the reader (a preview to confirm,
  // duplicates to review): nothing is working, so nothing spins.
  const onlyWaiting = activeCount === 0 && activeBatches.length > 0 && activeBatches.every(batchAwaitsOwner);

  // "3 of 12 done" once part of a multi-file session has landed.
  const doneFrag = progress.total > 1 && progress.done > 0 ? (
    <span className="importing-tray__summary-frag">
      <span className="importing-tray__summary-sep" aria-hidden="true">·</span>
      {progress.done} of {progress.total} done
    </span>
  ) : null;

  let summary: React.ReactNode;
  if (activeBatches.length > 0) {
    const lead = activeBatches[0];
    const pdfsWorking = activeCount;
    summary = (
      <>
        <span className="importing-tray__summary-strong">
          {batchAwaitsOwner(lead) && activeBatches.length === 1
            ? `${batchSourceLabel(lead)} ready`
            : `Importing ${activeBatches.length === 1 ? batchSourceLabel(lead).toLowerCase() : `${activeBatches.length} libraries`}`}
        </span>
        <span className="importing-tray__summary-frag">
          <span className="importing-tray__summary-sep" aria-hidden="true">·</span>
          {batchProgressText(lead)}
        </span>
        {pdfsWorking > 0 && (
          <span className="importing-tray__summary-frag">
            <span className="importing-tray__summary-sep" aria-hidden="true">·</span>
            {pdfsWorking} PDF{pdfsWorking === 1 ? "" : "s"} in progress
          </span>
        )}
        {failedCount > 0 && (
          <span className="importing-tray__summary-frag importing-tray__summary-failed">
            <span className="importing-tray__summary-sep" aria-hidden="true">·</span>
            {failedCount} failed
          </span>
        )}
      </>
    );
  } else if (batchOnlyFinished) {
    const added = finishedBatches.reduce((acc, j) => acc + batchAdded(j.batch), 0);
    const failedAll = finishedBatches.every((j) => j.stage === "failed");
    summary = (
      <>
        <span className={`importing-tray__summary-strong${failedAll ? " importing-tray__summary-failed" : ""}`}>
          {failedAll ? "Import stopped" : "Import complete"}
        </span>
        {added > 0 && (
          <span className="importing-tray__summary-frag">
            <span className="importing-tray__summary-sep" aria-hidden="true">·</span>
            {added} paper{added === 1 ? "" : "s"} added
          </span>
        )}
      </>
    );
  } else if (isCompletion) {
    const n = completionPulse!;
    summary = <span className="importing-tray__summary-strong">{n === 1 ? "1 paper added" : `${n} papers added`}</span>;
  } else if (rows.length === 1) {
    const only = rows[0];
    const stageLabel = rowStageLabel(only).replace(/…$/, "");
    summary = (
      <>
        <span className="importing-tray__summary-strong">Importing</span>
        <span className="importing-tray__summary-sep" aria-hidden="true">·</span>
        <span className={only.stage === "failed" ? "importing-tray__summary-failed" : undefined}>{stageLabel}</span>
        {doneFrag}
      </>
    );
  } else {
    const named = SUMMARY_STAGES
      .map((s) => ({ key: s.key, label: s.label, n: stageCounts.get(s.key) ?? 0 }))
      .filter((s) => s.n > 0);
    const visible = named.slice(0, 2);
    const overflow = named.slice(2).reduce((a, s) => a + s.n, 0);
    summary = (
      <>
        <span className="importing-tray__summary-strong">Importing {rows.length}</span>
        {doneFrag}
        {visible.map((s) => (
          <span key={s.key} className="importing-tray__summary-frag">
            <span className="importing-tray__summary-sep" aria-hidden="true">·</span>
            {s.n} {s.label}
          </span>
        ))}
        {overflow > 0 && (
          <span className="importing-tray__summary-frag">
            <span className="importing-tray__summary-sep" aria-hidden="true">·</span>
            +{overflow}
          </span>
        )}
        {failedCount > 0 && (
          <span className="importing-tray__summary-frag importing-tray__summary-failed">
            <span className="importing-tray__summary-sep" aria-hidden="true">·</span>
            {failedCount} failed
          </span>
        )}
      </>
    );
  }

  const failedJobs = rows.filter((r) => r.stage === "failed" && r.job);
  const cancelableJobs = rows.filter((r) => r.stage !== "failed" && r.job);

  function handleConfirmCancelAll() {
    cancelableJobs.forEach((r) => r.job && onCancelJob(r.job.id));
    setConfirmingCancel(false);
  }

  function dismissRow(localId: string) {
    setDismissedIds((prev) => {
      const next = new Set(prev);
      next.add(localId);
      return next;
    });
  }

  const dock = (
    <section
      className={`importing-tray${expanded ? " importing-tray--expanded" : ""}${isCompletion || (batchOnlyFinished && !allFailed) ? " importing-tray--complete" : ""}${allFailed ? " importing-tray--all-failed" : ""}`}
      aria-label={isCompletion || batchOnlyFinished ? "Imports complete" : "Importing documents"}
      role="region"
    >
      <button
        type="button"
        className="importing-tray__header"
        onClick={toggleExpanded}
        aria-expanded={expanded}
        aria-controls="importing-tray-list"
        disabled={isCompletion}
      >
        <span className="importing-tray__icon" aria-hidden="true">
          {isCompletion || (batchOnlyFinished && !allFailed) ? (
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
              <polyline points="20 6 9 17 4 12" />
            </svg>
          ) : onlyWaiting ? (
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="importing-tray__icon-waiting">
              <circle cx="12" cy="12" r="10" />
              <line x1="10" y1="9" x2="10" y2="15" /><line x1="14" y1="9" x2="14" y2="15" />
            </svg>
          ) : allFailed ? (
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
              <line x1="12" y1="8" x2="12" y2="13" /><circle cx="12" cy="17" r="0.5" fill="currentColor" />
              <circle cx="12" cy="12" r="10" />
            </svg>
          ) : (
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="importing-tray__icon-spin">
              <path d="M21 12a9 9 0 1 1-6.2-8.55" />
            </svg>
          )}
        </span>

        <span className="importing-tray__summary-block">
          <span className="importing-tray__summary">{summary}</span>
          {!isCompletion && !expanded && activeBatches.length === 0 && focusRow && (
            <span className="importing-tray__focus" aria-hidden="true">
              <span className="importing-tray__focus-arrow">›</span>
              <span className="importing-tray__focus-name">{truncateFilename(focusRow.title, 56)}</span>
              <span className="importing-tray__focus-sep">·</span>
              <span className="importing-tray__focus-stage">
                {rowStageLabel(focusRow).replace(/…$/, "").toLowerCase()}
              </span>
            </span>
          )}
        </span>

        {!isCompletion && (activeCount > 0 || activeBatches.length > 0) && (etaMs > 0 || batchElapsedMs > 5000) && (
          <span
            className="importing-tray__timing"
            aria-label={etaMs > 0 ? `About ${formatEta(etaMs)} remaining` : undefined}
            title={etaMs > 0 && batchElapsedMs > 0
              ? `Estimated from how long recent imports took: about ${formatEta(batchElapsedMs + etaMs)} in total`
              : undefined}
          >
            {etaMs > 0 && (
              <span className="importing-tray__timing-eta">
                {etaMs < 5000 ? "almost done" : `~${formatEta(etaMs)} left`}
              </span>
            )}
            {batchElapsedMs > 5000 && (
              <span className="importing-tray__timing-elapsed" title="Time since this batch started">
                {formatDuration(batchElapsedMs)}
              </span>
            )}
          </span>
        )}

        {!isCompletion && (
          <span className={`importing-tray__chevron${expanded ? " importing-tray__chevron--open" : ""}`} aria-hidden="true">
            <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <polyline points="6 9 12 15 18 9" />
            </svg>
          </span>
        )}

        {!isCompletion && (activeCount > 0 || activeBatches.length > 0) && (
          <span
            className="importing-tray__bar"
            role="progressbar"
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={Math.round(meanProgress * 100)}
            aria-label="Combined import progress"
          >
            <span
              className="importing-tray__bar-fill"
              style={{ width: `${Math.max(2, meanProgress * 100)}%` }}
            />
          </span>
        )}
      </button>

      {expanded && !isCompletion && (
        <div className="importing-tray__panel">
          <ul id="importing-tray-list" className="importing-tray__list" aria-label="Files being imported">
            {batchJobs.map((j) => (
              <BatchImportRow
                key={j.id}
                job={j}
                onCancel={onCancelJob}
                onDismiss={(id) => onDismissBatch?.(id)}
                onConfirm={onConfirmBatch}
                onReview={onReviewBatch}
              />
            ))}
            {rows.map((r) => {
              const failed = r.stage === "failed";
              const stageLabel = rowStageLabel(r);
              const filePct = trackedFileFraction(session, r.fileName, renderNow) ?? 0;
              const stageCount = stageCountLabel(r);
              const elapsedMs = r.startedAt ? now - r.startedAt : 0;
              const showElapsed = !failed && r.startedAt && elapsedMs > 3000;
              return (
                <li key={r.localId} className={`importing-tray__row${failed ? " importing-tray__row--failed" : ""}`}>
                  <div className="importing-tray__row-main">
                    <div className="importing-tray__row-title">
                      <button
                        type="button"
                        className="importing-tray__row-name"
                        title={`${r.fileName}: open progress details`}
                        onClick={() => onProgressModalOpen(r.fileName)}
                      >
                        {truncateFilename(r.title)}
                      </button>
                      {r.importedVia === "extension" && <ExtensionBadge sourceUrl={r.sourceUrl} />}
                    </div>
                    <div className="importing-tray__row-meta">
                      <span className={failed ? "importing-tray__row-stage importing-tray__row-stage--failed" : "importing-tray__row-stage"}>
                        {stageLabel}
                      </span>
                      {!failed && stageCount && (
                        <span className="importing-tray__row-count">{stageCount}</span>
                      )}
                      {showElapsed && (
                        <span className="importing-tray__row-elapsed" aria-label="Elapsed time">
                          {formatDuration(elapsedMs)}
                        </span>
                      )}
                      {failed && r.job?.error && (
                        <span className="importing-tray__row-reason" title={r.job.error}>
                          {failureReason(r.job.error)}
                        </span>
                      )}
                    </div>
                    {!failed && (
                      <span className="importing-tray__row-bar" aria-hidden="true">
                        <span className="importing-tray__row-bar-fill" style={{ width: `${Math.max(2, filePct * 100)}%` }} />
                      </span>
                    )}
                  </div>
                  <div className="importing-tray__row-actions">
                    {failed && r.job && (
                      <>
                        <button
                          type="button"
                          className="importing-tray__row-retry"
                          onClick={() => r.job && onRetryJob(r.job.id)}
                          aria-label={`Retry ${r.fileName}`}
                        >
                          Retry
                        </button>
                        <button
                          type="button"
                          className="importing-tray__row-icon-btn"
                          onClick={() => dismissRow(r.localId)}
                          aria-label={`Dismiss ${r.fileName}`}
                          title="Dismiss"
                        >
                          <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
                            <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
                          </svg>
                        </button>
                      </>
                    )}
                    {!failed && r.job && (
                      <button
                        type="button"
                        className="importing-tray__row-icon-btn"
                        onClick={() => r.job && onCancelJob(r.job.id)}
                        aria-label={`Cancel ${r.fileName}`}
                        title="Cancel"
                      >
                        <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
                          <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
                        </svg>
                      </button>
                    )}
                  </div>
                </li>
              );
            })}
          </ul>

          {(failedJobs.length > 1 || cancelableJobs.length > 1) && (
            <div className="importing-tray__footer">
              {!confirmingCancel && cancelableJobs.length > 1 && (
                <button
                  type="button"
                  className="importing-tray__bulk-btn"
                  onClick={() => setConfirmingCancel(true)}
                >
                  Cancel all ({cancelableJobs.length})
                </button>
              )}
              {confirmingCancel && (
                <div className="importing-tray__confirm" role="group" aria-label="Confirm cancel all">
                  <span className="importing-tray__confirm-label">
                    Cancel {cancelableJobs.length} imports?
                  </span>
                  <button
                    type="button"
                    className="importing-tray__confirm-no"
                    onClick={() => setConfirmingCancel(false)}
                    autoFocus
                  >
                    Keep going
                  </button>
                  <button
                    type="button"
                    className="importing-tray__confirm-yes"
                    onClick={handleConfirmCancelAll}
                  >
                    Cancel all
                  </button>
                </div>
              )}
              {failedJobs.length > 1 && !confirmingCancel && (
                <button
                  type="button"
                  className="importing-tray__bulk-btn importing-tray__bulk-btn--retry"
                  onClick={() => failedJobs.forEach((r) => r.job && onRetryJob(r.job.id))}
                >
                  Retry all failed ({failedJobs.length})
                </button>
              )}
            </div>
          )}
        </div>
      )}
    </section>
  );

  if (typeof document === "undefined") return dock;
  return <BottomStack>{dock}</BottomStack>;
}
