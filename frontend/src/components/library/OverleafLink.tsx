import { useEffect, useState } from "react";
import { type BibFeed, bibFeedUrl, createBibFeed, deleteBibFeed, getBibFeed } from "../../lib/bibFeeds";

interface OverleafLinkProps {
  /** A collection id, "tag:<id>" for one tag's papers, or "__all" for the
   *  whole library. */
  scope: string;
}

/**
 * The "Link for Overleaf" row of the export submenu. It expands in place to
 * the collection's secret .bib link, which Overleaf fetches through
 * "New file → From external URL" and fetches again on Refresh.
 *
 * A link is only made when asked for: it is readable by anyone who has it, so
 * opening the row must not quietly publish one.
 */
export default function OverleafLink({ scope }: OverleafLinkProps) {
  const [open, setOpen] = useState(false);
  const [feed, setFeed] = useState<BibFeed | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [confirmingReset, setConfirmingReset] = useState(false);

  useEffect(() => {
    if (!open || loaded) return;
    let cancelled = false;
    getBibFeed(scope)
      .then((f) => { if (!cancelled) setFeed(f); })
      .catch(() => { if (!cancelled) setError("Couldn't load the link."); })
      .finally(() => { if (!cancelled) setLoaded(true); });
    return () => { cancelled = true; };
  }, [open, loaded, scope]);

  const run = async (action: () => Promise<void>, failure: string) => {
    setBusy(true);
    setError(null);
    try {
      await action();
    } catch (err) {
      console.error("overleaf link", err);
      setError(failure);
    } finally {
      setBusy(false);
      setConfirmingReset(false);
    }
  };

  const create = () => run(async () => { setFeed(await createBibFeed(scope)); setCopied(false); }, "Couldn't create the link.");
  const turnOff = () => run(async () => { await deleteBibFeed(scope); setFeed(null); }, "Couldn't turn the link off.");

  const url = feed ? bibFeedUrl(feed) : "";
  const copy = () => {
    navigator.clipboard.writeText(url).then(
      () => { setCopied(true); setTimeout(() => setCopied(false), 2000); },
      () => setError("Copy failed. Select the link and copy it by hand."),
    );
  };

  return (
    <>
      <button
        type="button"
        role="menuitem"
        className="lib-export-menu__item"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
      >
        <span className="lib-export-menu__label">Link for Overleaf</span>
        <span className="lib-export-menu__hint">live .bib URL</span>
      </button>

      {open && (
        <div className="lib-overleaf" onClick={(e) => e.stopPropagation()}>
          {!loaded ? (
            <p className="lib-overleaf__text"><span className="spinner spinner--sm" /> Loading…</p>
          ) : feed ? (
            <>
              <div className="lib-overleaf__row">
                <input
                  className="lib-overleaf__url"
                  type="text"
                  readOnly
                  value={url}
                  aria-label="Overleaf bibliography link"
                  onFocus={(e) => e.currentTarget.select()}
                />
                <button type="button" className="lib-overleaf__btn lib-overleaf__btn--primary" onClick={copy} disabled={busy}>
                  {copied ? "Copied" : "Copy"}
                </button>
              </div>
              <p className="lib-overleaf__text">
                In Overleaf: <strong>New file → From external URL</strong>, paste the link and name the
                file <code>refs.bib</code>. Press <strong>Refresh</strong> on that file to pull in new papers.
              </p>
              <p className="lib-overleaf__text lib-overleaf__text--muted">
                Anyone with the link can read this bibliography (metadata only, no PDFs).
                {feed.last_used_at && <> Last fetched {new Date(feed.last_used_at).toLocaleString()}.</>}
              </p>
              {confirmingReset ? (
                <div className="lib-overleaf__row">
                  <span className="lib-overleaf__text">The current link will stop working in every project using it.</span>
                  <button type="button" className="lib-overleaf__btn" onClick={() => void create()} disabled={busy}>Replace</button>
                  <button type="button" className="lib-overleaf__btn" onClick={() => setConfirmingReset(false)} disabled={busy}>Cancel</button>
                </div>
              ) : (
                <div className="lib-overleaf__row">
                  <button type="button" className="lib-overleaf__btn" onClick={() => setConfirmingReset(true)} disabled={busy}>New link</button>
                  <button type="button" className="lib-overleaf__btn" onClick={() => void turnOff()} disabled={busy}>Turn off</button>
                </div>
              )}
            </>
          ) : (
            <>
              <p className="lib-overleaf__text">
                A secret URL Overleaf can fetch this bibliography from, as BibTeX, whenever you press Refresh.
              </p>
              <div className="lib-overleaf__row">
                <button type="button" className="lib-overleaf__btn lib-overleaf__btn--primary" onClick={() => void create()} disabled={busy}>
                  {busy ? "Creating…" : "Create link"}
                </button>
              </div>
            </>
          )}
          {error && <p className="lib-overleaf__text lib-export-menu__hint--error" role="alert">{error}</p>}
        </div>
      )}
    </>
  );
}
