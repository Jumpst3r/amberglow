import { Fragment, useCallback, useEffect, useState } from "react";
import { authFetch } from "../lib/authFetch";
import { afterBoot } from "../lib/afterBoot";
import { useDocumentVisible, useInterval } from "../hooks/usePolling";

/** One thing wrong with the server's model setup, worded with its fix. */
export interface ModelProblem {
  component: string;
  message: string;
}

/** GET /api/admin/model-status: the server's latest startup model check. */
export interface ModelStatus {
  ok: boolean;
  /** null until the server's first check has finished. */
  checked_at: string | null;
  /** The deployment configures its own models; nothing is checked. */
  skipped?: boolean;
  problems: ModelProblem[];
}

/** Dismissed for this tab's session: the problem is still there next time. */
const DISMISS_KEY = "model-status-dismissed";

/** While the server's first check is still running, ask again soon. */
const PENDING_POLL_MS = 15_000;
/** While something fails the server re-checks every minute; follow it, so the
 *  banner goes away by itself once the fix lands. */
const PROBLEM_POLL_MS = 60_000;

function readDismissed(): boolean {
  try { return window.sessionStorage.getItem(DISMISS_KEY) === "1"; } catch { return false; }
}

function isModelStatus(v: unknown): v is ModelStatus {
  return !!v && typeof v === "object" && typeof (v as ModelStatus).ok === "boolean" && Array.isArray((v as ModelStatus).problems);
}

/** A message's `commands` as code, the rest as text. */
function MessageText({ text }: { text: string }) {
  return (
    <>
      {text.split("`").map((part, i) => (i % 2 === 1 ? <code key={i}>{part}</code> : <Fragment key={i}>{part}</Fragment>))}
    </>
  );
}

/**
 * Tells an admin when the server's models do not answer (or answer with too
 * small a context window), so a new install's setup problem shows up before
 * the first paper fails to process. Admins only; hidden while the check
 * passes or was skipped, and dismissible for the session.
 */
export default function ModelStatusBanner({ enabled }: { enabled: boolean }) {
  const [status, setStatus] = useState<ModelStatus | null>(null);
  const [dismissed, setDismissed] = useState(readDismissed);
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState("");
  const active = enabled && !dismissed;

  const load = useCallback(() => {
    authFetch("/api/admin/model-status", { credentials: "include" })
      .then((res) => (res.ok ? res.json() : null))
      .then((data: unknown) => { if (isModelStatus(data)) setStatus(data); })
      .catch(() => { /* a background notice: try again at the next poll */ });
  }, []);

  useEffect(() => {
    if (!active) return;
    return afterBoot(load);
  }, [active, load]);

  const visible = useDocumentVisible();
  const pending = !status || (!status.skipped && status.checked_at === null);
  const failing = !!status && !status.ok;
  useInterval(load, active && visible && !checking ? (pending ? PENDING_POLL_MS : failing ? PROBLEM_POLL_MS : null) : null);

  if (!active || !status || status.ok || status.problems.length === 0) return null;

  const checkAgain = async () => {
    setChecking(true);
    setError("");
    try {
      const res = await authFetch("/api/admin/model-status/check", { method: "POST", credentials: "include" });
      const data: unknown = res.ok ? await res.json() : null;
      if (!isModelStatus(data)) throw new Error();
      setStatus(data);
    } catch {
      setError("Couldn't run the check. Try again in a moment.");
    } finally {
      setChecking(false);
    }
  };

  const dismiss = () => {
    try { window.sessionStorage.setItem(DISMISS_KEY, "1"); } catch { /* no storage: hidden until reload */ }
    setDismissed(true);
  };

  return (
    <div className="model-status-banner" role="region" aria-label="Model setup problems">
      <svg className="model-status-banner__icon" viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z" />
        <line x1="12" y1="9" x2="12" y2="13" />
        <line x1="12" y1="17" x2="12.01" y2="17" />
      </svg>
      <div className="model-status-banner__body">
        <p className="model-status-banner__title">
          {status.problems.length === 1 ? "The model setup has a problem" : "The model setup has problems"}
        </p>
        <ul className="model-status-banner__list">
          {status.problems.map((p, i) => (
            <li key={i}><MessageText text={p.message} /></li>
          ))}
        </ul>
        <p className="model-status-banner__note">
          The server checks again every minute until this is fixed. Only admins see this.
        </p>
        {error && <p className="model-status-banner__error">{error}</p>}
      </div>
      <div className="model-status-banner__actions">
        <button className="model-status-banner__check" onClick={() => void checkAgain()} disabled={checking}>
          {checking ? "Checking…" : "Check again"}
        </button>
        <button className="model-status-banner__dismiss" onClick={dismiss} aria-label="Dismiss for this session">
          <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
            <path d="M6 6l12 12M18 6 6 18" />
          </svg>
        </button>
      </div>
    </div>
  );
}
