import { hosted } from "../../ext";
import { Link } from "react-router-dom";
import BrandMark from "../BrandMark";
import { LoginLink } from "../LoginLink";
import { useSignupMode } from "../../hooks/useSignInProviders";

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
 *  that is what most deployments show. */
function useSignInLabel(): string {
  const mode = useSignupMode();
  return mode === "invite" ? "Sign in" : hosted.signUpLabel ?? "Sign in";
}

/** The slim bar above a shared answer. */
export function PublicShareBar({ signedIn, createdAt }: { signedIn: boolean; createdAt?: string }) {
  const asked = formatAsked(createdAt);
  const signInLabel = useSignInLabel();
  return (
    <header className="share-bar">
      <Link to="/" className="share-bar__brand" aria-label="Amberglow home">
        <BrandMark className="share-bar__mark" />
        <span className="share-bar__name">Amberglow</span>
      </Link>
      <span className="share-bar__meta">
        <span className="share-bar__badge">Shared answer</span>
        <span className="share-bar__detail">
          Read-only{asked && <> · Asked <time dateTime={createdAt}>{asked}</time></>}
        </span>
      </span>
      <span className="share-bar__actions">
        {signedIn ? (
          <Link to="/search" className="share-btn share-btn--primary">Open Amberglow</Link>
        ) : (
          <LoginLink className="share-btn share-btn--primary">{signInLabel}</LoginLink>
        )}
      </span>
    </header>
  );
}

/** Closes a shared answer for a signed-out reader: what made it, and how to
 *  get one. Only where there is a public site to send them to. */
export function PublicShareCta({ paperCount }: { paperCount: number }) {
  const signInLabel = useSignInLabel();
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
          <LoginLink className="share-btn share-btn--primary">{signInLabel}</LoginLink>
          <Link to="/" className="share-btn">How it works</Link>
        </div>
      </div>
    </aside>
  );
}

/** A share link that no longer opens: expired, revoked, or mistyped. */
export function PublicShareUnavailable({ message, signedIn }: { message?: string | null; signedIn: boolean }) {
  const signInLabel = useSignInLabel();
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
            <LoginLink className="conversation-error__btn">{signInLabel}</LoginLink>
          )}
          {hosted.Landing && (
            <Link className="conversation-error__btn conversation-error__btn--secondary" to="/">What is Amberglow?</Link>
          )}
        </div>
      </div>
    </div>
  );
}
