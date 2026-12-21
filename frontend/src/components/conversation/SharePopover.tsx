import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { restrictedSourceReason, type ConversationShareLink, type RestrictedSource } from "../../lib/conversationSharing";
import { legalLinks } from "../../legalLinks";

/**
 * The result of "Share": the read-only link, already on the clipboard, in a
 * field the reader can see and select, with Copy and Open.
 *
 * A link lasts 24 hours unless the owner keeps it until they revoke it, and
 * this is where they revoke it: a link made earlier is shown again rather
 * than replaced, so a permanent one is never out of reach.
 *
 * A conversation that cites a paper whose licence does not allow it to be
 * republished (anything but CC BY, CC BY-SA, CC0 or public domain, or a
 * licence not known) cannot be shared publicly: the popover names those
 * papers instead, and says what the owner can do where they can (a paper
 * with no DOI is never looked up until it has one). Only the papers the
 * answer cites count: one research read and set aside is not shown or
 * served by the link. Sharing a collection with named people is not
 * affected.
 */
export default function SharePopover({
  link,
  error,
  restricted = null,
  busy,
  revoked,
  onClose,
  onSetPermanent,
  onRevoke,
}: {
  link: ConversationShareLink | null;
  error: string | null;
  /** Cited papers that keep the conversation off a public link; null or
   *  empty when it may be shared. */
  restricted?: RestrictedSource[] | null;
  /** A change to the link is in flight. */
  busy: boolean;
  /** The link was just revoked. */
  revoked: boolean;
  onClose: () => void;
  onSetPermanent: (permanent: boolean) => void;
  onRevoke: () => void;
}) {
  const ref = useRef<HTMLDivElement | null>(null);
  const [copied, setCopied] = useState(true);
  const url = link?.url ?? null;

  useEffect(() => {
    const onDown = (e: MouseEvent) => {
      const anchor = ref.current?.parentElement;
      if (anchor && !anchor.contains(e.target as Node)) onClose();
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") onClose(); };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [onClose]);

  useEffect(() => {
    if (!copied) return;
    const t = window.setTimeout(() => setCopied(false), 2200);
    return () => window.clearTimeout(t);
  }, [copied]);

  const copy = () => {
    if (!url) return;
    void navigator.clipboard?.writeText(url).then(() => setCopied(true));
  };

  const permanent = !!link && !link.expires_at;

  return (
    <div className="share-pop" ref={ref} role="dialog" aria-label="Share link">
      {revoked ? (
        <p className="share-pop__status" role="status">
          Link revoked. Anyone who opens it now sees that it no longer exists.
        </p>
      ) : restricted && restricted.length > 0 ? (
        <>
          <p className="share-pop__title">This conversation can’t be shared publicly</p>
          <p className="share-pop__notice">
            A public link shows the cited papers to anyone, so every paper the
            answer cites needs a licence that allows republishing it: CC BY,
            CC BY-SA, CC0 or public domain. These don’t have one:
          </p>
          <ul className="share-pop__restricted">
            {restricted.map((r) => (
              <li key={r.doc_id}>
                <span className="share-pop__restricted-title">{r.title || "Untitled paper"}</span>
                <span className="share-pop__hint">
                  {restrictedSourceReason(r)}
                  {r.needs_identifier && (
                    <>
                      {" "}
                      <Link to={`/library/doc/${encodeURIComponent(r.doc_id)}`} onClick={onClose}>Open the paper</Link>
                    </>
                  )}
                </span>
              </li>
            ))}
          </ul>
          <p className="share-pop__notice">
            You can still share the collection these papers are in with named
            people.
          </p>
          {link && (
            <div className="share-pop__foot">
              <span className="share-pop__hint">An earlier link to this conversation no longer opens.</span>
              <button type="button" className="share-pop__revoke" onClick={onRevoke} disabled={busy}>
                Revoke link
              </button>
            </div>
          )}
        </>
      ) : error && !link ? (
        <p className="share-pop__error" role="alert">{error}</p>
      ) : !link || !url ? (
        <p className="share-pop__status">Creating a link…</p>
      ) : (
        <>
          <p className="share-pop__title">
            {copied ? "Link copied to clipboard" : "Anyone with this link can read the conversation and its cited PDFs"}
          </p>
          <div className="share-pop__row">
            <input
              className="share-pop__url"
              value={url}
              readOnly
              onFocus={(e) => e.currentTarget.select()}
              aria-label="Share link"
            />
            <button type="button" className="answer-tool-btn answer-tool-btn--framed" onClick={copy}>Copy</button>
            <a className="answer-tool-btn answer-tool-btn--framed" href={url} target="_blank" rel="noreferrer">Open</a>
          </div>
          <label className="share-pop__expiry">
            <input
              type="checkbox"
              checked={permanent}
              disabled={busy}
              onChange={(e) => onSetPermanent(e.target.checked)}
            />
            <span>
              Never expires
              <span className="share-pop__hint">
                {permanent
                  ? "This link works until you revoke it."
                  : `This link stops working ${expiryText(link.expires_at)}.`}
              </span>
            </span>
          </label>
          <p className="share-pop__notice">
            The cited PDFs open in full for anyone with the link. Only papers
            under a licence that allows republishing them can be shared this
            way{legalLinks.terms ? (
              <>
                {" "}(see the{" "}
                <a href={`${legalLinks.terms}#content`} target="_blank" rel="noopener noreferrer">Terms of Use</a>)
              </>
            ) : null}.
          </p>
          {error && <p className="share-pop__error" role="alert">{error}</p>}
          <div className="share-pop__foot">
            <button type="button" className="share-pop__revoke" onClick={onRevoke} disabled={busy}>
              Revoke link
            </button>
          </div>
        </>
      )}
    </div>
  );
}

/** "in 23 hours", "in 40 minutes", or the date for anything further out. */
function expiryText(iso: string | null | undefined): string {
  if (!iso) return "in 24 hours";
  const ms = new Date(iso).getTime() - Date.now();
  if (!Number.isFinite(ms)) return "in 24 hours";
  const hours = Math.round(ms / 3_600_000);
  if (hours >= 2 && hours <= 48) return `in ${hours} hours`;
  const minutes = Math.max(1, Math.round(ms / 60_000));
  if (minutes < 120) return `in ${minutes} minute${minutes === 1 ? "" : "s"}`;
  return `on ${new Date(iso).toLocaleString()}`;
}
