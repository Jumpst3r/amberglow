import { useEffect, useState, type ReactNode } from "react";
import LoginShell from "./LoginShell";
import ThemeToggle from "./ThemeToggle";
import { hosted } from "../ext";

/**
 * The screens an account can be held at before the app: waiting for
 * approval, turned down, suspended. They sit in the sign-in page's own frame
 * (LoginShell), so signing in and landing here is one continuous place — the
 * same picture of the library behind, the same card in front — rather than a
 * jump from a designed page to a bare one.
 */

export function GateShell({ children }: { children: ReactNode }) {
  return (
    <LoginShell
      staticBrand
      footer={
        <>
          <a href="/api/auth/logout">Sign out</a>
          <span aria-hidden="true">·</span>
          <ThemeToggle />
        </>
      }
    >
      {children}
    </LoginShell>
  );
}

export function AccountDenied({ reason }: { reason?: string }) {
  return (
    <GateShell>
      <div className="auth-card">
        <h1 className="auth-card__title">Access not approved</h1>
        <p className="auth-card__body">
          An administrator reviewed this account and did not approve it for access.
        </p>
        {reason && <blockquote className="gate-card__reason">{reason}</blockquote>}
        <p className="gate-card__hint">
          If you think this is a mistake, contact the person who invited you.
          Signing in again will not resubmit the request.
        </p>
      </div>
    </GateShell>
  );
}

export function AccountSuspended() {
  return (
    <GateShell>
      <div className="auth-card">
        <h1 className="auth-card__title">Account suspended</h1>
        <p className="auth-card__body">
          This account is suspended. Your data is kept.
        </p>
        <p className="gate-card__hint">Contact the person who runs this instance if you think this is a mistake.</p>
      </div>
    </GateShell>
  );
}

interface PendingProps {
  /** Who is signed in, so a wrong-account sign-in is noticed while waiting. */
  name?: string;
  email?: string;
  /** Asks the server now. Resolves true once the account is through. */
  onCheck: () => Promise<boolean>;
}

type Check = "idle" | "checking" | "still-pending";

const check = (
  <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <polyline points="20 6 9 17 4 12" />
  </svg>
);

/**
 * Waiting for an administrator to approve the account.
 *
 * The longest pause in the whole first visit, and the one the reader can do
 * nothing about, so the screen's job is to make leaving safe: where they are
 * in the process, how they will hear (the approval email, a browser
 * notification, this tab letting them in by itself), and what is on the
 * other side.
 */
export function AccountPending({ name, email, onCheck }: PendingProps) {
  const [state, setState] = useState<Check>("idle");
  const [notifyPermission, setNotifyPermission] = useState<NotificationPermission | "unsupported">(
    () => (typeof Notification === "undefined" ? "unsupported" : Notification.permission),
  );

  // "Still in review" answers the click; it is not a standing status.
  useEffect(() => {
    if (state !== "still-pending") return;
    const t = window.setTimeout(() => setState("idle"), 6000);
    return () => window.clearTimeout(t);
  }, [state]);

  const checkNow = async () => {
    setState("checking");
    const through = await onCheck();
    // Once through, the app replaces this screen; nothing left to say here.
    if (!through) setState("still-pending");
  };

  const who = email || name;
  const copy = hosted.pending;

  return (
    <GateShell>
      <div className="auth-card gate-card">
        <h1 className="auth-card__title">{copy?.title ?? "Your request is in"}</h1>
        <p className="auth-card__body">
          {copy?.body ?? hosted.pendingReview ?? "An administrator reviews each new account. Nothing more is needed from you."}
        </p>

        <ol className="gate-steps">
          <li className="gate-steps__step gate-steps__step--done">
            <span className="gate-steps__mark" aria-hidden="true">{check}</span>
            <span className="gate-steps__copy">
              <span className="gate-steps__title">Signed in</span>
              {who && <span className="gate-steps__hint">as {who}</span>}
            </span>
          </li>
          <li className="gate-steps__step gate-steps__step--current" aria-current="step">
            <span className="gate-steps__mark" aria-hidden="true" />
            <span className="gate-steps__copy">
              <span className="gate-steps__title">{copy?.stepTitle ?? "Account review"}</span>
              <span className="gate-steps__hint">{copy?.stepHint ?? "In progress. This page lets you in by itself when it is done."}</span>
            </span>
          </li>
          <li className="gate-steps__step">
            <span className="gate-steps__mark" aria-hidden="true" />
            <span className="gate-steps__copy">
              <span className="gate-steps__title">Start your library</span>
              <span className="gate-steps__hint">Add papers, ask questions, and check each answer against the page it cites.</span>
            </span>
          </li>
        </ol>

        <p className="gate-card__hint">
          {copy?.closing
            ? copy.closing(email)
            : email && hosted.emailsOnApproval
              ? <>You can close this tab. We’ll email <strong>{email}</strong> when you’re approved.</>
              : "You can close this tab and sign in again later; your place in the queue is kept."}
        </p>

        <div className="gate-card__actions">
          <button type="button" className="gate-card__btn" onClick={checkNow} disabled={state === "checking"}>
            {state === "checking" ? "Checking…" : "Check now"}
          </button>
          {notifyPermission === "default" && (
            <button
              type="button"
              className="gate-card__btn gate-card__btn--quiet"
              onClick={() => { void Notification.requestPermission().then(setNotifyPermission); }}
            >
              Notify me in this browser
            </button>
          )}
        </div>
        <p className="gate-card__status" role="status">
          {state === "still-pending"
            ? (copy?.stillWaiting ?? "Still in review. This page keeps checking.")
            : notifyPermission === "granted"
              ? "A browser notification will tell you, as long as this tab stays open."
              : ""}
        </p>
      </div>
    </GateShell>
  );
}

/** The server did not answer, so it is not known whose account this is. */
export function ServerUnreachable() {
  return (
    <GateShell>
      <div className="auth-card gate-card" role="alert">
        <h1 className="auth-card__title">Can't reach the server</h1>
        <p className="auth-card__body">Your library is safe. Check your connection, or try again in a minute.</p>
        <button type="button" className="gate-card__btn" onClick={() => window.location.reload()}>Try again</button>
      </div>
    </GateShell>
  );
}
