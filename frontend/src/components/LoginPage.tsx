import { useEffect, useState, type FormEvent, type MouseEvent } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import ProviderIcon from "./ProviderIcon";
import LoginShell from "./LoginShell";
import { useSignInMode, useSignInProviders, useSignupMode } from "../hooks/useSignInProviders";
import { hosted } from "../ext";
import {
  PROVIDER_LABEL,
  isSignInProvider,
  lastProvider,
  markSigningIn,
  providerLoginUrl,
  rememberProvider,
  safeRedirect,
  type SignInProvider,
} from "../lib/signIn";
import { asInviteStatus, inAppBrowser, orderProviders, type InviteStatus } from "../lib/loginUi";

const ERRORS: Record<string, { title: string; body: string }> = {
  auth_failed: {
    title: "Sign-in didn’t complete",
    body: "Open this page in your default browser and try again.",
  },
  cancelled: {
    title: "Sign-in was cancelled",
    body: "Nothing was shared. Choose a sign-in method to try again.",
  },
  // backend/auth/oauth.go: SIGNUP_DAILY_LIMIT_PER_IP new accounts from this
  // address today already. Signing in to an existing account still works.
  signup_limited: {
    title: "Too many new accounts from this network today",
    body: "To keep sign-ups fair, only a few new accounts can be created from one network each day. Try again tomorrow, or from another network. If you already have an account, sign in with the method you used before.",
  },
  // backend/auth/oauth.go: an older account carries this username, but
  // nothing on record shows it belongs to the account that just signed in.
  account_unverified: {
    title: "We couldn’t confirm this account is yours",
    body: "An older account uses this username, and we can’t confirm it belongs to the account you signed in with. Ask the administrator to restore your access.",
  },
};

/** How long a "Redirecting…" button waits for the provider's page before it
 *  gives the buttons back, for a navigation the browser dropped or the person
 *  stopped. */
const REDIRECT_RESET_MS = 15_000;

interface PendingLink {
  provider: SignInProvider;
  email: string;
  existing_providers: SignInProvider[];
}

/**
 * The one sign-in page, for new and returning people alike: OAuth does not
 * distinguish signing up from logging in, so neither does this page. Under
 * approval signup, new accounts land in the queue unless an invite or admin
 * share link came along.
 */
export default function LoginPage() {
  const location = useLocation();
  const mode = useSignInMode();
  const params = new URLSearchParams(location.search);
  const redirect = safeRedirect(params.get("redirect"));
  const invite = params.get("invite") ?? undefined;
  const error = params.get("error");

  if (mode === null) {
    return (
      <LoginShell>
        <div className="auth-card" aria-busy="true" />
      </LoginShell>
    );
  }
  if (mode === "password") return <PasswordSignIn redirect={redirect} />;

  if (params.get("account_exists") === "1") {
    return <AccountExists redirect={redirect} invite={invite} />;
  }

  return <ChooseProvider redirect={redirect} invite={invite} error={error} />;
}

/** What the invite on this link will do, or null while it is being asked.
 *  A link without an invite needs no question. */
function useInviteStatus(invite: string | undefined): InviteStatus | null {
  const [status, setStatus] = useState<InviteStatus | null>(invite ? null : "none");
  useEffect(() => {
    if (!invite) return;
    let live = true;
    fetch(`/api/auth/invite-status?invite=${encodeURIComponent(invite)}`, { credentials: "same-origin" })
      .then((r) => (r.ok ? r.json() : null))
      .then((data) => live && setStatus(asInviteStatus(data?.status)))
      // Unknown is the ordinary path: the page says what it says without one.
      .catch(() => live && setStatus("none"));
    return () => {
      live = false;
    };
  }, [invite]);
  return status;
}

/** The provider whose button was clicked, while its page loads. Cleared when
 *  the browser restores this page from its back/forward cache, and after a
 *  while in case the navigation never happened. */
function useRedirecting() {
  const [redirecting, setRedirecting] = useState<SignInProvider | null>(null);
  useEffect(() => {
    const onShow = (e: PageTransitionEvent) => {
      if (e.persisted) setRedirecting(null);
    };
    window.addEventListener("pageshow", onShow);
    return () => window.removeEventListener("pageshow", onShow);
  }, []);
  useEffect(() => {
    if (!redirecting) return;
    const t = setTimeout(() => setRedirecting(null), REDIRECT_RESET_MS);
    return () => clearTimeout(t);
  }, [redirecting]);
  return [redirecting, setRedirecting] as const;
}

function ChooseProvider({ redirect, invite, error }: { redirect?: string; invite?: string; error: string | null }) {
  const loaded = useSignInProviders();
  const last = lastProvider();
  const providers = loaded ? orderProviders(loaded, last) : null;
  const err = error ? (ERRORS[error] ?? ERRORS.auth_failed) : null;
  const inviteStatus = useInviteStatus(invite);
  const signupMode = useSignupMode();
  const [redirecting, setRedirecting] = useRedirecting();
  const [inApp] = useState(() => (typeof navigator === "undefined" ? null : inAppBrowser(navigator.userAgent)));
  const names = (providers ?? []).map((p) => PROVIDER_LABEL[p]).join(" or ");
  // The copy names the providers and depends on the invite, so it waits for
  // both rather than changing under the reader.
  const copyReady = providers !== null && inviteStatus !== null && signupMode !== null;

  const start = (p: SignInProvider) => (e: MouseEvent<HTMLAnchorElement>) => {
    // A second click while the first is on its way would only start a
    // second sign-in; a click meant for a new tab leaves this page as it is.
    if (redirecting) {
      e.preventDefault();
      return;
    }
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    rememberProvider(p);
    markSigningIn();
    setRedirecting(p);
  };

  return (
    <LoginShell>
      <div className="auth-card">
        {/* Held invisible, not absent, while an invite is being checked, so
            the card keeps its height and the heading does not swap. */}
        <h1 className={`auth-card__title${inviteStatus === null ? " is-pending" : ""}`}>
          {inviteStatus === "live" ? "You’re invited" : signupMode === "approval" ? "Sign in or request access" : "Sign in"}
        </h1>

        {!copyReady ? (
          <p className="auth-card__body auth-card__body--placeholder" aria-hidden="true">
            <span className="auth-skeleton auth-skeleton--line" />
            <span className="auth-skeleton auth-skeleton--line auth-skeleton--short" />
          </p>
        ) : inviteStatus === "live" ? (
          <p className="auth-card__body">
            Your invite skips the review: you’re in as soon as you sign in with {names}.
          </p>
        ) : (
          <p className="auth-card__body">
            Continue with {names}.{" "}
            {signupMode === "approval"
              ? (hosted.loginApprovalNote ?? "New accounts are reviewed by an administrator before they can be used.")
              : signupMode === "invite"
                ? "New accounts need an invite link from an administrator."
                : null}
          </p>
        )}

        {inviteStatus === "expired" && (
          <div className="auth-card__notice" role="status">
            <strong>This invite has expired.</strong> You can still sign in to
            request access, or ask whoever sent it for a new link.
          </div>
        )}

        {err && (
          <div className="auth-card__alert" role="alert">
            <strong>{err.title}.</strong> {err.body}
          </div>
        )}

        {inApp && <InAppNotice app={inApp} />}

        <div className="auth-card__providers" aria-busy={providers === null}>
          {providers === null
            ? [0, 1].map((i) => <span key={i} className="auth-skeleton auth-skeleton--button" aria-hidden="true" />)
            : providers.map((p) => {
                const busy = redirecting === p;
                return (
                  <a
                    key={p}
                    href={providerLoginUrl(p, { redirect, invite })}
                    className={`auth-provider-btn${busy ? " is-busy" : ""}`}
                    aria-disabled={redirecting !== null && !busy ? true : undefined}
                    onClick={start(p)}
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
        {hosted.Landing && (
          <p className="auth-card__fineprint">
            <Link to="/" className="auth-card__link">What is Amberglow?</Link>
          </p>
        )}
        <span className="sr-only" role="status" aria-live="polite">
          {redirecting ? `Redirecting to ${PROVIDER_LABEL[redirecting]}` : ""}
        </span>
      </div>
    </LoginShell>
  );
}

/** A warning shown inside another app's built-in browser, where Google and
 *  GitHub sign-in usually fail, with a way out that works on every phone:
 *  copy the address and paste it into the real browser. */
function InAppNotice({ app }: { app: string }) {
  const [copied, setCopied] = useState<"idle" | "done" | "failed">("idle");
  const copy = async () => {
    const url = window.location.href;
    try {
      await navigator.clipboard.writeText(url);
      setCopied("done");
    } catch {
      // Older webviews have no async clipboard; the selection fallback is
      // deprecated but still the only thing that works in them.
      const field = document.createElement("textarea");
      field.value = url;
      field.setAttribute("readonly", "");
      field.style.position = "fixed";
      field.style.opacity = "0";
      document.body.appendChild(field);
      field.select();
      const ok = document.execCommand("copy");
      field.remove();
      setCopied(ok ? "done" : "failed");
    }
  };
  const where = app === "an app" ? "an app’s built-in browser" : `${app}’s built-in browser`;
  return (
    <div className="auth-card__notice" role="note">
      <p>
        <strong>You’re in {where}.</strong> Sign-in is often blocked here. Open
        this page in Safari, Chrome or your usual browser instead.
      </p>
      <button type="button" className="auth-card__copy" onClick={copy}>
        {copied === "done" ? "Link copied. Paste it in your browser." : copied === "failed" ? "Copy failed. Use the menu’s “Open in browser”." : "Copy link"}
      </button>
    </div>
  );
}

function AccountExists({ redirect, invite }: { redirect?: string; invite?: string }) {
  const navigate = useNavigate();
  const [pending, setPending] = useState<PendingLink | null | "missing">(null);

  useEffect(() => {
    let live = true;
    fetch("/api/auth/pending-link", { credentials: "same-origin" })
      .then((r) => (r.ok ? r.json() : null))
      .then((data) => {
        if (!live) return;
        if (data && isSignInProvider(data.provider) && Array.isArray(data.existing_providers)) {
          setPending({
            provider: data.provider,
            email: String(data.email ?? ""),
            existing_providers: data.existing_providers.filter(isSignInProvider),
          });
        } else {
          setPending("missing");
        }
      })
      .catch(() => live && setPending("missing"));
    return () => {
      live = false;
    };
  }, []);

  const backQuery = new URLSearchParams();
  if (redirect) backQuery.set("redirect", redirect);
  if (invite) backQuery.set("invite", invite);
  const back = `/login${backQuery.toString() ? `?${backQuery}` : ""}`;

  const startOver = async () => {
    await fetch("/api/auth/pending-link", { method: "DELETE", credentials: "same-origin" }).catch(() => {});
    navigate(back, { replace: true });
  };

  if (pending === null) {
    return (
      <LoginShell>
        <div className="auth-card" aria-busy="true" />
      </LoginShell>
    );
  }

  if (pending === "missing" || pending.existing_providers.length === 0) {
    return (
      <LoginShell>
        <div className="auth-card">
          <h1 className="auth-card__title">This sign-in expired</h1>
          <p className="auth-card__body">Start again and it will pick up where you left off.</p>
          <Link to={back} className="auth-card__link">Back to sign-in</Link>
        </div>
      </LoginShell>
    );
  }

  const newLabel = PROVIDER_LABEL[pending.provider];
  const existing = pending.existing_providers;
  const existingLabels = existing.map((p) => PROVIDER_LABEL[p]).join(" or ");

  return (
    <LoginShell>
      <div className="auth-card">
        <h1 className="auth-card__title">You already have an account</h1>
        <p className="auth-card__body">
          <strong className="auth-card__email">{emailWithBreak(pending.email)}</strong> belongs
          to an account that signs in with {existingLabels}. Sign in with{" "}
          {existingLabels} once to connect {newLabel} to it. After that, either
          one works.
        </p>
        <div className="auth-card__providers">
          {existing.map((p) => (
            <a
              key={p}
              href={providerLoginUrl(p, { redirect, invite, pending: true })}
              className="auth-provider-btn"
              onClick={() => { rememberProvider(p); markSigningIn(); }}
            >
              <ProviderIcon provider={p} />
              <span>Sign in with {PROVIDER_LABEL[p]} to connect {newLabel}</span>
            </a>
          ))}
        </div>
        <button type="button" className="auth-card__link" onClick={startOver}>
          Use a different {newLabel} account
        </button>
      </div>
    </LoginShell>
  );
}

/** An address with a line-break opportunity after the "@", so a long one
 *  wraps between the name and the domain instead of mid-word. */
function emailWithBreak(email: string) {
  const at = email.indexOf("@");
  if (at < 0) return email;
  return (
    <>
      {email.slice(0, at + 1)}
      <wbr />
      {email.slice(at + 1)}
    </>
  );
}

/** Single-user sign-in: one password, set where the app is deployed
 *  (AMBERGLOW_PASSWORD). */
function PasswordSignIn({ redirect }: { redirect?: string }) {
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || !password) return;
    setBusy(true);
    setError(null);
    try {
      const res = await fetch("/api/auth/password", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ password }),
      });
      if (res.ok) {
        // A full load, as on the return from a provider, so the app boots
        // signed in and plays the same arrival.
        markSigningIn();
        window.location.assign(redirect ?? "/library");
        return;
      }
      setError(
        res.status === 429
          ? "Too many attempts. Wait a minute and try again."
          : res.status === 401
            ? "That password isn’t right."
            : "Sign-in didn’t complete. Try again.",
      );
    } catch {
      setError("Couldn’t reach the server. Try again.");
    }
    setBusy(false);
  };

  return (
    <LoginShell>
      <form className="auth-card" onSubmit={submit}>
        <h1 className="auth-card__title">Sign in</h1>
        <p className="auth-card__body">Enter the password set for this Amberglow.</p>
        {error && (
          <div className="auth-card__alert" role="alert">
            {error}
          </div>
        )}
        <label className="auth-password">
          <span className="sr-only">Password</span>
          <input
            type="password"
            className="auth-password__input"
            autoComplete="current-password"
            autoFocus
            placeholder="Password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            disabled={busy}
          />
        </label>
        <button type="submit" className="auth-provider-btn" disabled={busy || !password}>
          {busy && <span className="auth-spinner" aria-hidden="true" />}
          <span>{busy ? "Signing in…" : "Sign in"}</span>
        </button>
      </form>
    </LoginShell>
  );
}
