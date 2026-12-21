import { useEffect, useReducer, useRef } from "react";
import { createPortal } from "react-dom";
import { authFetch } from "../../lib/authFetch";
import { IconX } from "./icons";
import { useMobileSheet } from "../../hooks/useMobileSheet";

type StepStatus = "pending" | "querying" | "ok" | "empty" | "error" | "skipped";

interface MetadataStep {
  key: string;
  group: string;
  label: string;
  source: string;
  status: StepStatus;
  detail: string;
  count: number;
}

interface RefetchMetadataModalProps {
  docId: string;
  docTitle: string;
  onClose: () => void;
  /** Called once the refetch finishes having written new data, so the detail
   *  pane can reload its references / cited-by lists. */
  onRefreshed: () => void;
}

type State = {
  steps: MetadataStep[];
  phase: "running" | "done" | "error";
  message: string;
};

type Action =
  | { type: "plan"; steps: MetadataStep[] }
  | { type: "step"; step: Partial<MetadataStep> & { key: string } }
  | { type: "done"; message: string }
  | { type: "error"; message: string };

function reducer(state: State, action: Action): State {
  switch (action.type) {
    case "plan":
      return { ...state, steps: action.steps };
    case "step":
      return {
        ...state,
        steps: state.steps.map((s) =>
          s.key === action.step.key ? { ...s, ...action.step } : s
        ),
      };
    case "done":
      return { ...state, phase: "done", message: action.message };
    case "error":
      return { ...state, phase: "error", message: action.message };
    default:
      return state;
  }
}

// Group steps in plan order while preserving the first-seen order of groups.
function groupSteps(steps: MetadataStep[]): { group: string; label: string; rows: MetadataStep[] }[] {
  const order: string[] = [];
  const byGroup = new Map<string, { group: string; label: string; rows: MetadataStep[] }>();
  for (const s of steps) {
    let g = byGroup.get(s.group);
    if (!g) {
      g = { group: s.group, label: s.label, rows: [] };
      byGroup.set(s.group, g);
      order.push(s.group);
    }
    g.rows.push(s);
  }
  return order.map((k) => byGroup.get(k)!);
}

function StatusIcon({ status }: { status: StepStatus }) {
  switch (status) {
    case "querying":
      return <span className="spinner spinner--sm" style={{ width: 12, height: 12 }} aria-label="Querying" />;
    case "ok":
      return (
        <svg className="refetch-meta__icon refetch-meta__icon--ok" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-label="Found data">
          <polyline points="20 6 9 17 4 12" />
        </svg>
      );
    case "error":
      return (
        <svg className="refetch-meta__icon refetch-meta__icon--error" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-label="Failed">
          <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
        </svg>
      );
    case "empty":
    case "skipped":
      return (
        <svg className="refetch-meta__icon refetch-meta__icon--muted" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-label={status === "skipped" ? "Skipped" : "Nothing found"}>
          <line x1="5" y1="12" x2="19" y2="12" />
        </svg>
      );
    default:
      return <span className="refetch-meta__dot" aria-label="Pending" />;
  }
}

export default function RefetchMetadataModal({ docId, docTitle, onClose, onRefreshed }: RefetchMetadataModalProps) {
  const [state, dispatch] = useReducer(reducer, { steps: [], phase: "running", message: "" });
  // On a phone this is a bottom sheet: focus stays inside it, and a swipe
  // down throws it away.
  const sheet = useMobileSheet({ onClose });
  const refreshedRef = useRef(false);


  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      // Allow closing only once the run is no longer streaming, to avoid
      // orphaning the connection mid-flight. Escape always aborts + closes.
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); onClose(); }
    };
    // Captured and stopped here, so Escape closes this dialog and not also
    // the paper pane or the library page underneath it.
    document.addEventListener("keydown", handler, true);
    return () => document.removeEventListener("keydown", handler, true);
  }, [onClose]);

  useEffect(() => {
    const controller = new AbortController();

    const run = async () => {
      let res: Response;
      try {
        res = await authFetch(`/api/user/documents/${docId}/refetch-metadata`, {
          method: "POST",
          credentials: "include",
          signal: controller.signal,
        });
      } catch (err) {
        if ((err as { name?: string }).name === "AbortError") return;
        dispatch({ type: "error", message: "Couldn't reach the server. Check your connection." });
        return;
      }
      if (!res.ok || !res.body) {
        dispatch({ type: "error", message: "Couldn't look up the details. Try again." });
        return;
      }

      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buffer = "";

      for (;;) {
        let result: ReadableStreamReadResult<Uint8Array>;
        try {
          result = await reader.read();
        } catch {
          break;
        }
        if (result.done) break;
        buffer += decoder.decode(result.value, { stream: true });

        const parts = buffer.split("\n\n");
        buffer = parts.pop()!;
        for (const block of parts) {
          let event = "";
          let data = "";
          for (const line of block.split("\n")) {
            if (line.startsWith("event: ")) event = line.slice(7);
            else if (line.startsWith("data: ")) data = line.slice(6);
          }
          if (!event || !data) continue;
          let parsed: Record<string, unknown>;
          try { parsed = JSON.parse(data); } catch { continue; }

          if (event === "plan") {
            dispatch({ type: "plan", steps: (parsed.steps as MetadataStep[]) ?? [] });
          } else if (event === "step") {
            dispatch({ type: "step", step: parsed as unknown as MetadataStep });
          } else if (event === "done") {
            if (parsed.refreshed) refreshedRef.current = true;
            dispatch({ type: "done", message: (parsed.message as string) ?? "" });
          }
        }
      }
    };

    run();
    return () => controller.abort();
  }, [docId]);

  // Reload the pane's data once, after a run that actually wrote something.
  useEffect(() => {
    if (state.phase === "done" && refreshedRef.current) {
      onRefreshed();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state.phase]);

  const groups = groupSteps(state.steps);
  const running = state.phase === "running";

  return createPortal(
    <div className="refetch-meta-backdrop" onClick={onClose}>
      <div
        ref={sheet.ref}
        className="refetch-meta-dialog"
        onClick={(e) => e.stopPropagation()}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label="Refetch metadata"
      >
        {sheet.isPhone && <div className="sheet-grab" data-sheet-handle aria-hidden="true" />}
        <div className="refetch-meta-dialog__header">
          <h3>{running ? "Refetching metadata…" : "Refetch complete"}</h3>
          <button className="refetch-meta-dialog__close" onClick={onClose} aria-label="Close">
            <IconX />
          </button>
        </div>
        <p className="refetch-meta-dialog__doc-name" title={docTitle}>{docTitle}</p>

        {state.phase === "error" ? (
          <p className="refetch-meta-dialog__error" role="alert">{state.message || "Couldn't refresh the metadata."}</p>
        ) : state.steps.length === 0 ? (
          <div className="refetch-meta-dialog__loading">
            <span className="spinner spinner--sm" style={{ width: 12, height: 12 }} /> Connecting…
          </div>
        ) : (
          <div className="refetch-meta-dialog__groups">
            {groups.map((g) => (
              <div key={g.group} className="refetch-meta-group">
                <div className="refetch-meta-group__label">{g.label}</div>
                <ul className="refetch-meta-group__rows">
                  {g.rows.map((s) => (
                    <li key={s.key} className={`refetch-meta-row refetch-meta-row--${s.status}`}>
                      <span className="refetch-meta-row__icon"><StatusIcon status={s.status} /></span>
                      <span className="refetch-meta-row__source">{s.source}</span>
                      <span className="refetch-meta-row__detail">{s.detail}</span>
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </div>
        )}

        {state.phase === "done" && (
          <p className="refetch-meta-dialog__summary">
            {state.message
              ? state.message
              : refreshedRef.current
                ? "Metadata updated from the latest sources."
                : "No new metadata was available from any source."}
          </p>
        )}

        <div className="refetch-meta-dialog__actions">
          <button className="refetch-meta-dialog__btn" onClick={onClose}>
            {running ? "Run in background" : "Close"}
          </button>
        </div>
      </div>
    </div>,
    document.body
  );
}
