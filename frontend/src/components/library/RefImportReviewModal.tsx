import { useEffect, useMemo, useState } from "react";
import { authFetch } from "../../lib/authFetch";

/**
 * The duplicate review of a .bib / .ris / CSL-JSON import. The worker stops
 * when an entry looks like a paper already in the library and waits here for
 * the owner to say, per entry, whether to skip it, add it anyway, or replace
 * the copy they have (which goes to the trash, recoverable for 30 days).
 */

type Action = "skip" | "keep_both" | "replace";

interface Match {
  document_id: string;
  signal: string;
  description?: string;
  authors?: string;
  pub_year?: string;
  venue?: string;
  doi?: string;
}

interface Entry {
  id: string;
  parsed: { title?: string; authors?: string[]; year?: string; venue?: string; doi?: string };
  matches?: Match[];
  resolution?: string;
}

const SIGNAL_LABELS: Record<string, string> = {
  doi: "same DOI",
  content_hash: "same PDF",
  title_author: "same title and first author",
  title: "same title",
};

const ACTION_LABELS: Record<Action, string> = {
  skip: "Skip",
  keep_both: "Add anyway",
  replace: "Replace mine",
};

interface Props {
  jobId: string;
  onClose: () => void;
  onSubmitted: () => void;
}

export default function RefImportReviewModal({ jobId, onClose, onSubmitted }: Props) {
  const [entries, setEntries] = useState<Entry[] | null>(null);
  const [loadError, setLoadError] = useState("");
  const [choices, setChoices] = useState<Record<string, Action>>({});
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState("");

  useEffect(() => {
    let cancelled = false;
    authFetch(`/api/user/refimport/${encodeURIComponent(jobId)}`, { credentials: "include" })
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`))))
      .then((d: { entries?: Entry[] }) => {
        if (cancelled) return;
        const conflicted = (d.entries ?? []).filter((e) => (e.matches?.length ?? 0) > 0);
        setEntries(conflicted);
        // Skipping is the safe default: nothing is added or trashed unless asked.
        setChoices(Object.fromEntries(conflicted.map((e) => [e.id, (e.resolution as Action) || "skip"])));
      })
      .catch(() => { if (!cancelled) setLoadError("Couldn't load the entries to review."); });
    return () => { cancelled = true; };
  }, [jobId]);

  useEffect(() => {
    const handler = (e: KeyboardEvent) => { if (e.key === "Escape" && !submitting) onClose(); };
    window.addEventListener("keydown", handler);
    return () => window.removeEventListener("keydown", handler);
  }, [onClose, submitting]);

  const counts = useMemo(() => {
    const c: Record<Action, number> = { skip: 0, keep_both: 0, replace: 0 };
    for (const a of Object.values(choices)) c[a] += 1;
    return c;
  }, [choices]);

  const setAll = (a: Action) => setChoices((prev) => Object.fromEntries(Object.keys(prev).map((k) => [k, a])));

  const submit = async () => {
    setSubmitting(true);
    setSubmitError("");
    try {
      const res = await authFetch(`/api/user/refimport/${encodeURIComponent(jobId)}/resolve`, {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ resolutions: Object.entries(choices).map(([entry_id, action]) => ({ entry_id, action })) }),
      });
      if (!res.ok) {
        const d = await res.json().catch(() => ({}));
        setSubmitError(d.error ?? "Couldn't save your choices.");
        return;
      }
      onSubmitted();
      onClose();
    } catch {
      setSubmitError("Couldn't reach the server. Check your connection.");
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="upload-progress-modal" onClick={() => { if (!submitting) onClose(); }} role="presentation">
      <div
        className="upload-progress-modal__box refimport-review"
        role="dialog"
        aria-modal="true"
        aria-labelledby="refimport-review-title"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="upload-progress-modal__header">
          <h3 className="upload-progress-modal__title" id="refimport-review-title">Papers you may already have</h3>
          <button className="icon-btn" onClick={onClose} title="Close" aria-label="Close" disabled={submitting}>
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        </div>

        {loadError && <p className="refimport-review__error" role="alert">{loadError}</p>}
        {!entries && !loadError && <p className="refimport-review__note"><span className="spinner" /> Loading…</p>}

        {entries && entries.length > 0 && (
          <>
            <p className="refimport-review__note">
              Replaced papers go to the trash for 30 days.
            </p>
            <div className="refimport-review__all" role="group" aria-label="Choose for every entry">
              <span>All:</span>
              {(Object.keys(ACTION_LABELS) as Action[]).map((a) => (
                <button key={a} type="button" className="importing-tray__bulk-btn" onClick={() => setAll(a)}>{ACTION_LABELS[a]}</button>
              ))}
            </div>
            <ul className="refimport-review__list">
              {entries.map((e) => {
                const m = e.matches![0];
                return (
                  <li key={e.id} className="refimport-review__item">
                    <div className="refimport-review__pair">
                      <div>
                        <span className="refimport-review__label">In the file</span>
                        <strong>{e.parsed.title || "Untitled"}</strong>
                        <span className="refimport-review__meta">
                          {[e.parsed.authors?.slice(0, 3).join(", "), e.parsed.year, e.parsed.venue].filter(Boolean).join(" · ")}
                        </span>
                      </div>
                      <div>
                        <span className="refimport-review__label">In your library · {SIGNAL_LABELS[m.signal] ?? "similar"}</span>
                        <strong>{m.description || "Untitled"}</strong>
                        <span className="refimport-review__meta">{[m.authors, m.pub_year, m.venue].filter(Boolean).join(" · ")}</span>
                      </div>
                    </div>
                    <div className="refimport-review__choices" role="radiogroup" aria-label={`What to do with ${e.parsed.title ?? "this entry"}`}>
                      {(Object.keys(ACTION_LABELS) as Action[]).map((a) => (
                        <label key={a} className={`refimport-review__choice${choices[e.id] === a ? " refimport-review__choice--on" : ""}`}>
                          <input
                            type="radio"
                            name={`res-${e.id}`}
                            checked={choices[e.id] === a}
                            onChange={() => setChoices((prev) => ({ ...prev, [e.id]: a }))}
                          />
                          {ACTION_LABELS[a]}
                        </label>
                      ))}
                    </div>
                  </li>
                );
              })}
            </ul>
          </>
        )}
        {entries && entries.length === 0 && (
          <p className="refimport-review__note">All reviewed.</p>
        )}

        {submitError && <p className="refimport-review__error" role="alert">{submitError}</p>}
        <div className="refimport-review__footer">
          <span className="refimport-review__summary">
            {entries && entries.length > 0 && [
              counts.skip > 0 && `${counts.skip} skipped`,
              counts.keep_both > 0 && `${counts.keep_both} added`,
              counts.replace > 0 && `${counts.replace} replaced`,
            ].filter(Boolean).join(" · ")}
          </span>
          <button type="button" className="importing-tray__bulk-btn" onClick={onClose} disabled={submitting}>Later</button>
          <button
            type="button"
            className="refimport-review__go"
            onClick={submit}
            disabled={submitting || !entries || entries.length === 0}
          >
            {submitting ? "Saving…" : "Continue import"}
          </button>
        </div>
      </div>
    </div>
  );
}
