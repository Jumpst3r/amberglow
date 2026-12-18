import { useEffect, useRef, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { getPrefetchable } from "../../lib/prefetch";

/** The server's view of an automatic filing decision it can still act on. */
interface AutofileState {
  /** "filed": offer Undo. "suggested": offer File it. */
  status: "filed" | "suggested";
  collection_id: string;
  path: string;
  shared: boolean;
  owner_name?: string;
}

interface AutofileNoticeProps {
  docId: string;
  /** Changes whenever the paper's collection may have changed, so the
   *  notice re-checks rather than offering Undo on a paper already moved. */
  collectionKey: string;
  onChanged: () => void;
}

function prettyPath(path: string): string {
  return path.split("/").join(" › ");
}

/**
 * A paper that Auto filed, or that Auto would file but left for the reader,
 * says so where the paper is shown, with the one action that undoes or
 * completes it. Only the destination is shown — never a reason.
 *
 * "Filed automatically" is news once: when the reader leaves the paper after
 * seeing it, it is acknowledged on the server and not shown again. A
 * suggestion stays until it is answered.
 *
 * A suggestion pointing at a shared collection gets a second step: the
 * reader is told that its members will be able to open the PDF and has to
 * confirm before it goes there.
 */
export default function AutofileNotice({ docId, collectionKey, onChanged }: AutofileNoticeProps) {
  const [state, setState] = useState<AutofileState | null>(null);
  const [confirmShared, setConfirmShared] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  // The paper whose "Filed automatically" notice is on screen, acknowledged
  // when the reader moves on.
  const shownFiledRef = useRef<string | null>(null);

  useEffect(() => {
    shownFiledRef.current = state?.status === "filed" ? docId : null;
  }, [state, docId]);

  useEffect(() => () => {
    const shown = shownFiledRef.current;
    if (shown !== docId) return;
    shownFiledRef.current = null;
    void authFetch(`/api/user/documents/${docId}/autofile/dismiss`, {
      method: "POST",
      credentials: "include",
      keepalive: true,
      headers: { "Content-Type": "application/json" },
      body: "{}",
    }).catch(() => { /* shown again next time; harmless */ });
  }, [docId]);

  useEffect(() => {
    let cancelled = false;
    setState(null);
    setConfirmShared(false);
    setError("");
    getPrefetchable(`/api/user/documents/${docId}/autofile`)
      .then((r) => (r.ok ? r.json() : null))
      .then((data) => { if (!cancelled) setState(data?.autofile ?? null); })
      .catch(() => { /* nothing to show */ });
    return () => { cancelled = true; };
  }, [docId, collectionKey]);

  if (!state) return null;

  const act = async (action: "accept" | "undo" | "dismiss", body?: object) => {
    setBusy(true);
    setError("");
    try {
      const res = await authFetch(`/api/user/documents/${docId}/autofile/${action}`, {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body ?? {}),
      });
      if (!res.ok) throw new Error();
      setState(null);
      onChanged();
    } catch {
      setError("Couldn't reach the server. Check your connection.");
    } finally {
      setBusy(false);
    }
  };

  const where = <strong>{prettyPath(state.path)}</strong>;
  const sharedBy = state.shared && state.owner_name ? <>, shared by {state.owner_name}</> : null;

  return (
    <div className={`dup-notice autofile-notice${state.shared ? " autofile-notice--shared" : ""}`} role="status">
      <span className="dup-notice__icon" aria-hidden="true">
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
          <path d="M12 3l1.9 4.6L18.5 9.5l-4.6 1.9L12 16l-1.9-4.6L5.5 9.5l4.6-1.9z" />
          <path d="M19 15l.8 1.9 1.9.8-1.9.8L19 20.4l-.8-1.9-1.9-.8 1.9-.8z" />
        </svg>
      </span>

      <div className="dup-notice__body">
        {state.status === "filed" ? (
          <>
            <p className="dup-notice__title">Filed automatically</p>
            <p className="dup-notice__text">Added to {where}{sharedBy}.</p>
          </>
        ) : confirmShared ? (
          <>
            <p className="dup-notice__title">Add to a shared collection?</p>
            <p className="dup-notice__text">
              {where}{sharedBy} is shared. Everyone with access to it will be able to open this PDF.
            </p>
          </>
        ) : (
          <>
            <p className="dup-notice__title">Suggested collection</p>
            <p className="dup-notice__text">
              This paper looks like it belongs in {where}{sharedBy}.
              {state.shared && " That collection is shared with other people."}
            </p>
          </>
        )}
        {error && <p className="dup-notice__error">{error}</p>}
      </div>

      <div className="autofile-notice__actions">
        {state.status === "filed" ? (
          <>
            <button type="button" className="dup-notice__dismiss" onClick={() => act("undo")} disabled={busy}>
              {busy ? "Undoing…" : "Undo"}
            </button>
            <button
              type="button"
              className="autofile-notice__close"
              onClick={() => { shownFiledRef.current = null; void act("dismiss"); }}
              disabled={busy}
              aria-label="Dismiss"
              title="Dismiss"
            >
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" aria-hidden="true"><line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" /></svg>
            </button>
          </>
        ) : confirmShared ? (
          <>
            <button type="button" className="dup-notice__dismiss" onClick={() => act("accept", { acknowledge_shared: true })} disabled={busy}>
              {busy ? "Adding…" : "Add for everyone"}
            </button>
            <button type="button" className="dup-notice__dismiss" onClick={() => setConfirmShared(false)} disabled={busy}>
              Cancel
            </button>
          </>
        ) : (
          <>
            <button
              type="button"
              className="dup-notice__dismiss"
              onClick={() => (state.shared ? setConfirmShared(true) : act("accept"))}
              disabled={busy}
            >
              {busy ? "Filing…" : "File it"}
            </button>
            <button type="button" className="dup-notice__dismiss" onClick={() => act("dismiss")} disabled={busy}>
              No thanks
            </button>
          </>
        )}
      </div>
    </div>
  );
}
