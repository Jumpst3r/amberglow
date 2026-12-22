import { useState, type FormEvent } from "react";
import { hosted } from "../../ext";
import SessionExpiredModal from "../SessionExpiredModal";
import { Link } from "react-router-dom";
import BrandMark from "../BrandMark";
import { LoginLink } from "../LoginLink";
import { useSignupMode } from "../../hooks/useSignInProviders";

import type { CitationItem, Source } from "../../types/conversation";
import { citationPage } from "../../utils/citationHelpers";

/* The frame around a conversation opened from a share link
   (/share/conversation/:token): whose page this is, that it is read-only,
   and a way to sign in. Where the deployment has a public site (ext.tsx:
   Landing), it also says how to get an Amberglow of their own and links to
   that site; otherwise the shared answer is the only page a signed-out
   reader sees. */

function formatAsked(iso?: string): string | null {
  if (!iso) return null;
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return null;
  return d.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
}

/** What the sign-in button offers: the deployment's sign-up wording ("Try
 *  for free"), except where new accounts need an invite, where a stranger
 *  can only sign in. The sign-up wording holds while the mode is asked, as
 *  that is what most deployments show. A sign-up button tells the sign-in
 *  page so, which then greets a new account. */
function useSignInButton(): { label: string; intent?: "signup" } {
  const mode = useSignupMode();
  if (mode === "invite" || !hosted.signUpLabel) return { label: "Sign in" };
  return { label: hosted.signUpLabel, intent: "signup" };
}

/** The slim bar above a shared answer. */
export function PublicShareBar({ signedIn, createdAt }: { signedIn: boolean; createdAt?: string }) {
  const asked = formatAsked(createdAt);
  const signIn = useSignInButton();
  return (
    <header className="share-bar">
      <Link to="/" className="share-bar__brand" aria-label="Amberglow home">
        <BrandMark className="share-bar__mark" />
        <span className="share-bar__name">Amberglow</span>
      </Link>
      <span className="share-bar__meta">
        <span className="share-bar__badge">Shared answer</span>
        <span className="share-bar__detail">
          {asked && <>Asked <time dateTime={createdAt}>{asked}</time></>}
        </span>
      </span>
      <span className="share-bar__actions">
        {signedIn ? (
          <Link to="/search" className="share-btn share-btn--primary">Open Amberglow</Link>
        ) : (
          <LoginLink className="share-btn share-btn--primary" intent={signIn.intent}>{signIn.label}</LoginLink>
        )}
      </span>
    </header>
  );
}

/** How many papers the strip names before it points to the references. */
const SHARED_PAPERS_SHOWN = 4;

/** Under a shared answer's question: the papers it was written from, so a
 *  reader sees the evidence before reading the answer. The full list, with
 *  every quoted passage, stays closed under the answer (ReferenceList). A
 *  paper opens at the first passage the answer cites from it. */
export function SharedPapers({ citedItems, sources, onOpen }: {
  citedItems: CitationItem[];
  sources: Source[];
  onOpen: (docId: string, page: number, quote: string) => void;
}) {
  const papers = new Map<string, { source: Source; item: CitationItem }>();
  for (const item of citedItems) {
    const source = sources[item.sourceIndex - 1];
    if (!source?.doc_id || papers.has(source.doc_id)) continue;
    papers.set(source.doc_id, { source, item });
  }
  if (papers.size === 0) return null;
  const all = [...papers.values()];
  const shown = all.slice(0, SHARED_PAPERS_SHOWN);
  const more = all.length - shown.length;
  return (
    <section className="shared-papers" aria-labelledby="shared-papers-label">
      <p id="shared-papers-label" className="shared-papers__label">
        From {all.length} paper{all.length === 1 ? "" : "s"}
      </p>
      <ul className="shared-papers__list">
        {shown.map(({ source, item }) => {
          const title = source.description || source.file_name || "Untitled paper";
          const meta = [source.authors, source.venue].filter(Boolean).join(" · ");
          return (
            <li key={source.doc_id}>
              <button
                type="button"
                className="shared-papers__item"
                onClick={() => onOpen(source.doc_id, citationPage(source, item.page), item.verbatimQuote)}
                title={title}
              >
                <span className="shared-papers__title">{title}</span>
                {meta && <span className="shared-papers__meta">{meta}</span>}
              </button>
            </li>
          );
        })}
      </ul>
      {more > 0 && (
        <p className="shared-papers__more">and {more} more, listed under the answer</p>
      )}
    </section>
  );
}

/** Closes a shared answer for a signed-out reader: what made it, and how to
 *  get one. Only where there is a public site to send them to. */
export function PublicShareCta({ paperCount }: { paperCount: number }) {
  const signIn = useSignInButton();
  if (!hosted.Landing) return null;
  return (
    <aside className="share-cta" aria-labelledby="share-cta-title">
      <BrandMark className="share-cta__mark" />
      <div className="share-cta__body">
        <p id="share-cta-title" className="share-cta__title">Ask your own papers</p>
        <p className="share-cta__text">
          {paperCount > 0
            ? <>This answer was written from {paperCount} paper{paperCount === 1 ? "" : "s"} in someone's Amberglow library. </>
            : <>This answer was written from someone's Amberglow library. </>}
          Upload your PDFs and every answer cites the paper and page, opened at the passage.
        </p>
        <div className="share-cta__actions">
          <LoginLink className="share-btn share-btn--primary" intent={signIn.intent}>{signIn.label}</LoginLink>
          <Link to="/" className="share-btn">How it works</Link>
        </div>
      </div>
    </aside>
  );
}

/** The follow-up composer under a shared answer, for a signed-out reader. A
 *  shared answer is someone else's and cannot be continued, so sending opens
 *  the sign-in card over the blurred page (SessionExpiredModal), to ask it
 *  of a library of one's own. */
export function PublicFollowUpBar() {
  const [query, setQuery] = useState("");
  const [signIn, setSignIn] = useState(false);
  const mode = useSignupMode();
  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (query.trim()) setSignIn(true);
  };
  return (
    <>
      <form className="followup-bar" onSubmit={handleSubmit}>
        <input
          type="text"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Ask a follow-up question…"
          aria-label="Ask a follow-up question"
        />
        <button type="submit" aria-label="Send" disabled={!query.trim()}>
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <line x1="22" y1="2" x2="11" y2="13" />
            <polygon points="22 2 15 22 11 13 2 9 22 2" />
          </svg>
        </button>
      </form>
      <SessionExpiredModal
        open={signIn}
        title="Sign in to ask a follow-up"
        description={mode === "invite"
          ? "This answer is from someone else's library. Sign in and ask it of your own papers."
          : "This answer is from someone else's library. Sign in or create an account, and ask it of your own papers."}
        onClose={() => setSignIn(false)}
      />
    </>
  );
}

/** A share link that no longer opens: expired, revoked, or mistyped. */
export function PublicShareUnavailable({ message, signedIn }: { message?: string | null; signedIn: boolean }) {
  const signIn = useSignInButton();
  return (
    <div className="conversation-page">
      <div className="conversation-error share-unavailable">
        <BrandMark className="share-unavailable__mark" />
        <p className="share-unavailable__title">This shared answer isn't available</p>
        <p>{message ?? "The link has expired, or its owner stopped sharing it."}</p>
        <div className="conversation-error__actions">
          {signedIn ? (
            <Link className="conversation-error__btn" to="/search">Start a new search</Link>
          ) : (
            <LoginLink className="conversation-error__btn" intent={signIn.intent}>{signIn.label}</LoginLink>
          )}
          {hosted.Landing && (
            <Link className="conversation-error__btn conversation-error__btn--secondary" to="/">What is Amberglow?</Link>
          )}
        </div>
      </div>
    </div>
  );
}
