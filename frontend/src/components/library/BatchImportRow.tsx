import { useEffect, useRef, useState } from "react";
import type { UploadJob } from "../../types/library";
import { batchAdded, batchAwaitsOwner, batchFraction, batchProgressText, batchSourceLabel, batchStageLabel, batchTally, formatBatchETA, missingFilesPhrase, previewTally } from "../../lib/zoteroImport";

interface Props {
  job: UploadJob;
  onCancel: (jobId: string) => void;
  onDismiss: (jobId: string) => void;
  /** Start a Zotero import that paused on its preview. */
  onConfirm?: (jobId: string) => Promise<void> | void;
  /** Open the duplicate review of a reference-file import. */
  onReview?: (jobId: string) => void;
}

/**
 * One row in the importing tray standing for a whole imported library. While
 * it runs it shows the stage, how many items are done and a rough ETA; once
 * it finishes it keeps the tally (with PDF, without, duplicates, problems)
 * until dismissed, so the outcome can be read after the fact.
 */
export default function BatchImportRow({ job, onCancel, onDismiss, onConfirm, onReview }: Props) {
  const done = job.stage === "done";
  const failed = job.stage === "failed";
  const active = !done && !failed;
  const waiting = batchAwaitsOwner(job);
  const [starting, setStarting] = useState(false);
  const b = job.batch;
  const errors = b?.errors ?? [];
  const errorCount = Math.max(b?.error_count ?? 0, errors.length);
  const [showErrors, setShowErrors] = useState(false);
  // Attachments the export named but did not carry: not a failure of the
  // import, but worth knowing so the files can be exported again.
  const missing = b?.missing ?? [];
  const missingCount = job.stage === "awaiting_confirm" ? 0 : Math.max(b?.missing_files ?? 0, missing.length);
  const [showMissing, setShowMissing] = useState(false);
  const [confirming, setConfirming] = useState(false);

  useEffect(() => {
    if (!confirming) return;
    const id = window.setTimeout(() => setConfirming(false), 4000);
    return () => window.clearTimeout(id);
  }, [confirming]);

  // ETA from the rate seen since this row first saw the import adding papers,
  // so the unzip/parse phases do not skew it.
  const anchor = useRef<{ at: number; processed: number } | null>(null);
  let eta = "";
  if (active && job.stage === "importing" && b && b.total > 0) {
    if (!anchor.current) anchor.current = { at: Date.now(), processed: b.processed };
    const elapsed = (Date.now() - anchor.current.at) / 1000;
    const advanced = b.processed - anchor.current.processed;
    if (elapsed > 5 && advanced > 0) eta = formatBatchETA((b.total - b.processed) / (advanced / elapsed));
  }

  const tally = job.stage === "awaiting_confirm" ? previewTally(b?.preview) : batchTally(b);
  const added = batchAdded(b);
  const title = `${batchSourceLabel(job)}${job.file_name ? ` · ${job.file_name}` : ""}`;

  let status: string;
  if (failed) status = job.error === "cancelled by user" ? "Stopped" : "Failed";
  else if (done) status = added === 1 ? "Added 1 paper" : `Added ${added} papers`;
  else status = batchProgressText(job);

  return (
    <li className={`importing-tray__row importing-tray__row--batch${failed ? " importing-tray__row--failed" : ""}`}>
      <div className="importing-tray__row-main">
        <div className="importing-tray__row-title">
          <span className="importing-tray__row-name importing-tray__row-name--static" title={job.file_name}>{title}</span>
        </div>
        <div className="importing-tray__row-meta">
          <span className={failed ? "importing-tray__row-stage importing-tray__row-stage--failed" : "importing-tray__row-stage"}>
            {status}
          </span>
          {active && job.stage === "importing" && <span className="importing-tray__row-stage">{batchStageLabel(job.stage)}</span>}
          {eta && <span className="importing-tray__row-elapsed">{eta}</span>}
          {failed && job.error && job.error !== "cancelled by user" && (
            <span className="importing-tray__row-reason" title={job.error}>{job.error}</span>
          )}
        </div>
        {(tally.length > 0 || errorCount > 0 || missingCount > 0) && (
          <div className="importing-tray__row-tally">
            {tally.map((t) => <span key={t}>{t}</span>)}
            {missingCount > 0 && (
              missing.length > 0 ? (
                <button
                  type="button"
                  className="importing-tray__row-tally-toggle"
                  aria-expanded={showMissing}
                  title="Zotero listed these attachments but did not write their files into the export. Export again with “Export Files” after downloading them in Zotero."
                  onClick={() => setShowMissing((v) => !v)}
                >
                  {missingFilesPhrase(missingCount)}
                </button>
              ) : (
                <span>{missingFilesPhrase(missingCount)}</span>
              )
            )}
            {errorCount > 0 && (
              errors.length > 0 ? (
                <button
                  type="button"
                  className="importing-tray__row-tally-toggle"
                  aria-expanded={showErrors}
                  onClick={() => setShowErrors((v) => !v)}
                >
                  {errorCount} {errorCount === 1 ? "problem" : "problems"}
                </button>
              ) : (
                <span className="importing-tray__row-tally-problem">{errorCount} {errorCount === 1 ? "problem" : "problems"}</span>
              )
            )}
          </div>
        )}
        {showMissing && missing.length > 0 && (
          <ul className="importing-tray__row-errors">
            {missing.slice(0, 20).map((m, i) => <li key={i}>{m}</li>)}
            {missingCount > 20 && <li>…and {missingCount - 20} more</li>}
          </ul>
        )}
        {showErrors && errors.length > 0 && (
          <ul className="importing-tray__row-errors">
            {errors.slice(0, 20).map((e, i) => <li key={i}>{e}</li>)}
            {errorCount > 20 && <li>…and {errorCount - 20} more</li>}
          </ul>
        )}
        {waiting && (
          <div className="importing-tray__row-decision">
            {job.stage === "awaiting_confirm" ? (
              <button
                type="button"
                className="importing-tray__row-retry"
                disabled={starting || !onConfirm}
                onClick={async () => {
                  setStarting(true);
                  try { await onConfirm?.(job.id); } finally { setStarting(false); }
                }}
              >
                {starting ? "Starting…" : `Import ${(b?.preview?.total ?? 0) - (b?.preview?.duplicates ?? 0)} new`}
              </button>
            ) : (
              <button type="button" className="importing-tray__row-retry" onClick={() => onReview?.(job.id)}>
                Review duplicates
              </button>
            )}
          </div>
        )}
        {active && !waiting && (
          <span className="importing-tray__row-bar" aria-hidden="true">
            <span className="importing-tray__row-bar-fill" style={{ width: `${Math.max(2, batchFraction(job) * 100)}%` }} />
          </span>
        )}
      </div>
      <div className="importing-tray__row-actions">
        {active && !confirming && (
          <button
            type="button"
            className="importing-tray__row-icon-btn"
            onClick={() => setConfirming(true)}
            aria-label={waiting ? `Cancel importing ${job.file_name}` : `Stop importing ${job.file_name}`}
            title={waiting ? "Cancel import" : "Stop import"}
          >
            <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        )}
        {active && confirming && (
          <div className="importing-tray__confirm" role="group" aria-label="Confirm stop import">
            <button type="button" className="importing-tray__confirm-no" onClick={() => setConfirming(false)} autoFocus>
              Keep going
            </button>
            <button
              type="button"
              className="importing-tray__confirm-yes"
              onClick={() => { setConfirming(false); onCancel(job.id); }}
            >
              Stop
            </button>
          </div>
        )}
        {!active && (
          <button
            type="button"
            className="importing-tray__row-icon-btn"
            onClick={() => onDismiss(job.id)}
            aria-label={`Dismiss ${job.file_name}`}
            title="Dismiss"
          >
            <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        )}
      </div>
    </li>
  );
}
