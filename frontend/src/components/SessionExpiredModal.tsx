import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import ProviderIcon from "./ProviderIcon";
import { useFocusTrap } from "../hooks/useFocusTrap";
import { useSignInMode, useSignInProviders } from "../hooks/useSignInProviders";
import { orderProviders } from "../lib/loginUi";
import { PROVIDER_LABEL, lastProvider, markSigningIn, providerLoginUrl, rememberProvider, type SignInProvider } from "../lib/signIn";
import "./LoginPage.css";
import BrandMark from "./BrandMark";

interface Props {
  open: boolean;
  /** The card's wording, for another reason to sign in than an expired
   *  session (a follow-up on a shared answer). */
  title?: string;
  description?: string;
  /** Makes the veil dismissable (Escape, a click beside the card, "Not now");
   *  an expired session has no way out but signing in. */
  onClose?: () => void;
}

/**
 * The session ran out while the app was open.
 *
 * Drawn as the sign-in page is — the brand and a card — over a heavily blurred
 * copy of the page, too blurred to read. Signing in goes straight to the
 * provider and back to this address, where the arrival veil (ArrivalVeil)
 * fades the frame out.
 */
export default function SessionExpiredModal({ open, title, description, onClose }: Props) {
  const dialogRef = useFocusTrap<HTMLDivElement>(open);
  // Only asked for once the modal opens: it is mounted for the whole session.
  const loaded = useSignInProviders(open);
  const mode = useSignInMode();
  const [redirecting, setRedirecting] = useState<SignInProvider | null>(null);

  // Blur what is behind by filtering the page's own layers rather than relying
  // on the veil's backdrop-filter, which some webviews drop. The veil is
  // portaled to <body> so it can sit outside everything that gets blurred
  // (including other portaled dialogs).
  useEffect(() => {
    if (!open) return;
    document.body.classList.add("session-expired");
    return () => document.body.classList.remove("session-expired");
  }, [open]);

  useEffect(() => {
    if (!open || !onClose) return;
    const handler = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      onClose();
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [open, onClose]);

  if (!open) return null;

  const last = lastProvider();
  const providers = loaded ? orderProviders(loaded, last) : null;
  const redirect = window.location.pathname + window.location.search;

  return createPortal(
    <div className="session-veil" onClick={onClose ? (e) => { if (e.target === e.currentTarget) onClose(); } : undefined}>
      <div className="login-brand" role="img" aria-label="Amberglow">
        <BrandMark className="logo__glyph login-brand__glyph" />
        <span className="login-brand__name" aria-hidden="true">amberglow</span>
      </div>
      <div
        className="auth-card session-veil__card"
        ref={dialogRef}
        tabIndex={-1}
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="session-expired-title"
        aria-describedby="session-expired-desc"
      >
        <h2 id="session-expired-title" className="auth-card__title">{title ?? "You’ve been signed out"}</h2>
        <p id="session-expired-desc" className="auth-card__body">
          {description ?? "Your session ran out. Sign in again and you’ll be back on this page, as you left it."}
        </p>
        {mode === "password" ? (
          <div className="auth-card__providers">
            {/* Single-user: the password is asked for on the sign-in page,
                which comes back here afterwards. */}
            <a href={`/login?redirect=${encodeURIComponent(redirect)}`} className="auth-provider-btn">
              <span>{title ? "Sign in" : "Sign in again"}</span>
            </a>
          </div>
        ) : (
        <div className="auth-card__providers" aria-busy={providers === null}>
          {providers === null
            ? <span className="auth-skeleton auth-skeleton--button" aria-hidden="true" />
            : providers.map((p) => {
                const busy = redirecting === p;
                return (
                  <a
                    key={p}
                    href={providerLoginUrl(p, { redirect })}
                    className={`auth-provider-btn${busy ? " is-busy" : ""}`}
                    aria-disabled={redirecting !== null && !busy ? true : undefined}
                    onClick={(e) => {
                      if (redirecting) { e.preventDefault(); return; }
                      if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                      rememberProvider(p);
                      // The return trip picks this frame back up and fades it out.
                      markSigningIn();
                      setRedirecting(p);
                    }}
                  >
                    {busy ? <span className="auth-spinner" aria-hidden="true" /> : <ProviderIcon provider={p} />}
                    <span>{busy ? `Redirecting to ${PROVIDER_LABEL[p]}…` : `Continue with ${PROVIDER_LABEL[p]}`}</span>
                    {last === p && providers.length > 1 && !busy && (
                      <span className="auth-provider-btn__badge">Last used</span>
                    )}
                  </a>
                );
              })}
        </div>
        )}
        {onClose && (
          <button type="button" className="session-veil__dismiss" onClick={onClose}>Not now</button>
        )}
      </div>
    </div>,
    document.body,
  );
}
