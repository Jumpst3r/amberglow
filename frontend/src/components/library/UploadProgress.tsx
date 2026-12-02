import { useEffect } from "react";
import { createPortal } from "react-dom";
import type { UploadJob } from "../../types/library";
import { useFocusTrap } from "../../hooks/useFocusTrap";

// ── Stage → progress mapping ────────────────────────────────────
// Each stage occupies a range in [0, 1]. The fill snaps to `start` on
// stage entry, then creeps toward `end` over `durationMs` so the bar
// feels alive between 2-second polls. Tuned to match observed wall-time
// ratios in the ingestion pipeline (extraction and saving dominate).
type StageRange = { start: number; end: number; durationMs: number; label: string };
const STAGE_PROGRESS: Record<string, StageRange> = {
  queued:     { start: 0.015, end: 0.08, durationMs: 8000,  label: "Queued" },
  processing: { start: 0.10,  end: 0.40, durationMs: 25000, label: "Processing…" },
  extracting: { start: 0.10,  end: 0.40, durationMs: 25000, label: "Extracting text…" },
  embedding:  { start: 0.40,  end: 0.72, durationMs: 30000, label: "Generating embeddings…" },
  indexing:   { start: 0.72,  end: 0.84, durationMs: 6000,  label: "Indexing…" },
  saving:     { start: 0.84,  end: 0.96, durationMs: 60000, label: "Finalizing…" },
  done:       { start: 1.0,   end: 1.0,  durationMs: 500,   label: "Ready" },
  failed:     { start: 0,     end: 0,    durationMs: 0,     label: "Failed" },
};

// eslint-disable-next-line react-refresh/only-export-components
export function rangeFor(stage: string): StageRange {
  return STAGE_PROGRESS[stage] ?? STAGE_PROGRESS.queued;
}

// Midpoint of a stage's progress range — used for the tray's shared bar
// where we average per-job progress without animating each row's stage creep.
// eslint-disable-next-line react-refresh/only-export-components
export function stageProgressMidpoint(stage: string): number {
  if (stage === "done") return 1;
  if (stage === "failed") return 0;
  const r = rangeFor(stage);
  return (r.start + r.end) / 2;
}

// ── Upload progress modal ───────────────────────────────────────

// Processing pipeline stages in display order.
const PIPELINE_STAGES: { key: string; label: string }[] = [
  { key: "queued",     label: "Queued" },
  { key: "extracting", label: "Extracting text" },
  { key: "embedding",  label: "Generating embeddings" },
  { key: "indexing",   label: "Indexing" },
  { key: "saving",     label: "Saving" },
  { key: "done",       label: "Complete" },
];

// Map a stage value to its index in the pipeline. Legacy "processing" stage
// maps to the same position as "extracting" for backwards compatibility.
function stageIndex(stage: string): number {
  if (stage === "processing") return 1; // legacy — treat same as "extracting"
  return PIPELINE_STAGES.findIndex((s) => s.key === stage);
}

export function UploadProgressModal({ fileName, job, onClose, onRetry }: {
  fileName: string;
  job: UploadJob | null;
  onClose: () => void;
  onRetry?: (jobId: string) => void;
}) {
  const dialogRef = useFocusTrap<HTMLDivElement>(true);
  const currentStage = job?.stage ?? "queued";
  const failed = currentStage === "failed";
  const done = currentStage === "done";
  const activeIdx = stageIndex(currentStage);

  useEffect(() => {
    const handler = (e: KeyboardEvent) => { if (e.key === "Escape") onClose(); };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [onClose]);

  return createPortal(
    <div className="upload-progress-modal" onClick={onClose} role="presentation">
      <div
        ref={dialogRef}
        tabIndex={-1}
        className="upload-progress-modal__box"
        role="dialog"
        aria-modal="true"
        aria-labelledby="upload-progress-modal-title"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="upload-progress-modal__header">
          <h3 className="upload-progress-modal__title" id="upload-progress-modal-title">Upload progress</h3>
          <button className="icon-btn" onClick={onClose} title="Close" aria-label="Close">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        </div>
        <div className="upload-progress-modal__file">{fileName}</div>

        {/* Stage breakdown */}
        {!failed ? (
          <ol className="upload-progress-modal__pipeline" aria-label="Processing stages">
            {PIPELINE_STAGES.map((s, i) => {
              const isActive = i === activeIdx && !done;
              const isComplete = done || i < activeIdx;
              return (
                <li
                  key={s.key}
                  className="upload-progress-modal__stage-item"
                >
                  <span className="upload-progress-modal__stage-icon" aria-hidden="true">
                    {isComplete ? (
                      <svg className="upload-progress-modal__stage-dot upload-progress-modal__stage-dot--completed upload-progress-modal__stage-dot--check" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
                        <polyline points="20 6 9 17 4 12" />
                      </svg>
                    ) : isActive ? (
                      <span className="upload-progress-modal__stage-dot upload-progress-modal__stage-dot--active" />
                    ) : (
                      <span className="upload-progress-modal__stage-dot upload-progress-modal__stage-dot--pending" />
                    )}
                  </span>
                  <span className={`upload-progress-modal__stage-name${isActive ? " upload-progress-modal__stage-name--active" : ""}${isComplete ? " upload-progress-modal__stage-name--completed" : ""}`}>
                    {s.label}
                  </span>
                </li>
              );
            })}
          </ol>
        ) : (
          <div className="upload-progress-modal__stage-row">
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" style={{ color: "var(--danger)", flexShrink: 0 }}>
              <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
            </svg>
            <span className="upload-progress-modal__stage-label upload-progress-modal__stage-label--error">Failed</span>
          </div>
        )}

        {failed && job?.error && (
          <div className="upload-progress-modal__error">{job.error}</div>
        )}
        {failed && onRetry && job && (
          <div className="upload-progress-modal__retry-row">
            <button
              className="upload-progress-modal__retry-btn"
              onClick={() => { onRetry(job.id); onClose(); }}
            >
              Retry
            </button>
          </div>
        )}
        {!failed && !done && <div className="upload-progress-modal__hint">Updates automatically</div>}
      </div>
    </div>,
    document.body
  );
}
