import { useEffect, useState } from "react";
import { Link, Navigate, useLocation } from "react-router-dom";
import LoginShell from "./LoginShell";
import { leaveFor, safeExternalRedirect } from "../lib/oauthRedirect";
import "./OAuthConsent.css";

/** Where the browser goes after the decision, as the server describes it. */
interface RedirectTarget {
  kind: "loopback" | "web" | "app" | "extension";
  target: string;
}

interface ConsentRequest {
  client_name: string;
  /** The server named this client (the browser extension), so its name is
   *  not the client's own claim. */
  first_party?: boolean;
  /** "mcp" for an agent, "extension" for the browser extension. */
  scope?: string;
  redirect: RedirectTarget;
}

/** What the page says for each kind of client. */
interface ScopeCopy {
  title: string;
  can: string;
  warning: string;
  manage: string;
}

const SCOPE_COPY: Record<"mcp" | "extension", ScopeCopy> = {
  mcp: {
    title: "Connect an agent to your library?",
    can: "It will be able to search and read your papers, add and organize them, and publish answers that cite them, as you.",
    warning: "Only allow this if you just connected an agent yourself. If you didn't start this, decline.",
    manage: "You can disconnect it at any time on the MCP server page in settings.",
  },
  extension: {
    title: "Connect the browser extension to your library?",
    can:
      "It will be able to list your collections and create new ones, save the PDFs and pages you choose to your library, " +
      "and suggest which collection a paper belongs in. It cannot open your papers, notes or chats, delete anything, or share.",
    warning: "Only allow this if you just clicked Sign in in the extension. If you didn't, decline.",
    manage: "You can disconnect it at any time on the Browser extension page in settings.",
  },
};

const copyFor = (r: ConsentRequest): ScopeCopy => (r.scope === "extension" ? SCOPE_COPY.extension : SCOPE_COPY.mcp);

type Phase =
  | { kind: "loading" }
  | { kind: "ready"; request: ConsentRequest }
  | { kind: "sending"; request: ConsentRequest; allow: boolean }
  | { kind: "done"; request: ConsentRequest; allowed: boolean }
  | { kind: "error"; code: string };

/** What each problem means for the person, and what they can do about it. */
const ERRORS: Record<string, { title: string; body: string }> = {
  unknown_client: {
    title: "This app is no longer registered",
    body: "The agent asked to connect with a registration this server no longer has. Remove the amberglow server from your agent, add it again, and connect once more.",
  },
  invalid_redirect_uri: {
    title: "This request was stopped",
    body: "The app asked to send you back to an address it did not register. Nothing was connected.",
  },
  invalid_request: {
    title: "This request was stopped",
    body: "The request from your agent was incomplete. Start the connection again from your agent.",
  },
  expired: {
    title: "This request has expired",
    body: "It was already answered or waited too long. Start the connection again from your agent.",
  },
  pending_approval: {
    title: "Your account is waiting for approval",
    body: "An agent can connect once your account has been approved.",
  },
  consent_required: {
    title: "Accept the current terms first",
    body: "Open the app, accept the updated Terms of Use and Privacy Policy, then connect your agent again.",
  },
  session_revoked: {
    title: "You were signed out",
    body: "Sign in again, then start the connection again from your agent.",
  },
  server_error: {
    title: "Something went wrong",
    body: "The request could not be completed. Try connecting again from your agent.",
  },
};

/**
 * How long the page must have been in front of the person, visible and
 * focused, before Allow works. A page that opened this one in a new window
 * (or navigated its opener here) cannot then catch a keypress or a second
 * click meant for itself and spend it on Allow.
 */
export const ALLOW_DELAY_MS = 800;

function useDeliberate(active: boolean): boolean {
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!active) return;
    let timer: number | undefined;
    const arm = () => {
      window.clearTimeout(timer);
      if (document.visibilityState === "visible" && document.hasFocus()) {
        timer = window.setTimeout(() => setArmed(true), ALLOW_DELAY_MS);
      }
    };
    // Losing focus or being hidden starts the wait again.
    const rearm = () => {
      setArmed(false);
      arm();
    };
    arm();
    window.addEventListener("focus", rearm);
    window.addEventListener("blur", rearm);
    document.addEventListener("visibilitychange", rearm);
    return () => {
      window.clearTimeout(timer);
      window.removeEventListener("focus", rearm);
      window.removeEventListener("blur", rearm);
      document.removeEventListener("visibilitychange", rearm);
    };
  }, [active]);
  return armed;
}

function describeTarget(r: RedirectTarget): string {
  switch (r.kind) {
    case "loopback":
      return `an app on this computer (${r.target})`;
    case "web":
      return r.target;
    case "extension":
      return "the extension in this browser";
    default:
      return r.target ? `the app that opens ${r.target}:// links` : "the app";
  }
}

/**
 * The page an MCP client (Claude Code, Cursor, …) or the browser extension
 * sends the browser to when it asks to connect: who is asking, what it would
 * be able to do, Allow or Decline. The decision goes back to the client,
 * which then signs itself in and keeps itself signed in (backend/mcpauth).
 */
export default function OAuthConsent({ signedIn }: { signedIn: boolean }) {
  const location = useLocation();
  const params = new URLSearchParams(location.search);
  const requestId = params.get("request") ?? "";
  const initialError = params.get("error");
  const [phase, setPhase] = useState<Phase>(
    initialError ? { kind: "error", code: initialError } : requestId ? { kind: "loading" } : { kind: "error", code: "invalid_request" },
  );

  const armed = useDeliberate(phase.kind === "ready");

  useEffect(() => {
    if (!signedIn || initialError || !requestId) return;
    let cancelled = false;
    fetch(`/api/oauth/requests/${encodeURIComponent(requestId)}`, { credentials: "include" })
      .then(async (res) => {
        const data = await res.json().catch(() => ({}));
        if (cancelled) return;
        if (res.ok) setPhase({ kind: "ready", request: data as ConsentRequest });
        else setPhase({ kind: "error", code: data.code ?? "server_error" });
      })
      .catch(() => {
        if (!cancelled) setPhase({ kind: "error", code: "server_error" });
      });
    return () => {
      cancelled = true;
    };
  }, [signedIn, initialError, requestId]);

  // Sign in first, and come back here. An error page needs no account.
  if (!signedIn && !initialError && requestId) {
    const back = `${location.pathname}${location.search}`;
    return <Navigate to={`/login?redirect=${encodeURIComponent(back)}`} replace />;
  }

  const decide = async (allow: boolean) => {
    if (phase.kind !== "ready" || (allow && !armed)) return;
    const request = phase.request;
    setPhase({ kind: "sending", request, allow });
    try {
      const res = await fetch(`/api/oauth/requests/${encodeURIComponent(requestId)}/${allow ? "approve" : "deny"}`, {
        method: "POST",
        credentials: "include",
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        setPhase({ kind: "error", code: data.code ?? "server_error" });
        return;
      }
      const target = safeExternalRedirect(String(data.redirect_to ?? ""));
      if (!target) {
        setPhase({ kind: "error", code: "invalid_redirect_uri" });
        return;
      }
      setPhase({ kind: "done", request, allowed: allow });
      // Hand the answer to the agent. A loopback or web client shows its own
      // page; an app scheme opens the app and leaves this page in place.
      leaveFor(target);
    } catch {
      setPhase({ kind: "error", code: "server_error" });
    }
  };

  let card;
  if (phase.kind === "loading") {
    card = <div className="auth-card" aria-busy="true" />;
  } else if (phase.kind === "error") {
    const e = ERRORS[phase.code] ?? ERRORS.server_error;
    card = (
      <div className="auth-card">
        <h1 className="auth-card__title">{e.title}</h1>
        <p className="auth-card__body">{e.body}</p>
        {signedIn && (
          <Link to="/" className="auth-card__link">
            Go to your library
          </Link>
        )}
      </div>
    );
  } else if (phase.kind === "done") {
    card = (
      <div className="auth-card">
        <h1 className="auth-card__title">{phase.allowed ? "Connected" : "Not connected"}</h1>
        <p className="auth-card__body">
          {phase.allowed
            ? <>Return to <strong>{phase.request.client_name}</strong>: it is signed in and keeps itself signed in. You can close this tab.</>
            : <><strong>{phase.request.client_name}</strong> was not given access. You can close this tab.</>}
        </p>
      </div>
    );
  } else {
    const { request } = phase;
    const sending = phase.kind === "sending";
    const copy = copyFor(request);
    card = (
      <div className="auth-card oauth-consent">
        <h1 className="auth-card__title">{copy.title}</h1>
        <dl className="oauth-consent__facts">
          <div>
            <dt>App</dt>
            <dd>
              <strong>{request.client_name}</strong>
              {!request.first_party && <span className="oauth-consent__unverified"> (the name it gave itself)</span>}
            </dd>
          </div>
          <div>
            <dt>Returns to</dt>
            <dd>{describeTarget(request.redirect)}</dd>
          </div>
        </dl>
        <p className="auth-card__body oauth-consent__scope">{copy.can}</p>
        <div className="auth-card__notice" role="note">
          <p>{copy.warning}</p>
        </div>
        <div className="oauth-consent__actions">
          <button
            type="button"
            className="oauth-consent__btn oauth-consent__btn--primary"
            onClick={() => decide(true)}
            disabled={sending || !armed}
          >
            {sending && phase.allow ? "Connecting…" : "Allow"}
          </button>
          <button
            type="button"
            className="oauth-consent__btn"
            onClick={() => decide(false)}
            disabled={sending}
          >
            {sending && !phase.allow ? "Declining…" : "Decline"}
          </button>
        </div>
        <p className="auth-card__fineprint">{copy.manage}</p>
      </div>
    );
  }

  return <LoginShell footer={null}>{card}</LoginShell>;
}
