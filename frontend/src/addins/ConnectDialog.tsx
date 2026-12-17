/// <reference types="office-js" />
import { useEffect, useState } from "react";
import { loginUrl } from "../lib/signIn";
import { DIALOG_NOTICES, isDialogNoticeCode } from "./dialogNotices";
import { CONNECT_PATH, type DialogMessage } from "./hosts/word";

// The page Word opens in a dialog when someone clicks "Sign in" in the pane.
// It is a top-level window on this origin, so the app's own sign-in works
// here as it does in a browser tab; once signed in it creates a key with the
// citation scope only and hands it to the pane through Office. The session
// cookie never leaves this window, and the pane never sees it.

type State =
  | { kind: "checking" }
  | { kind: "signed-out" }
  | { kind: "ready"; name: string }
  | { kind: "pending" }
  | { kind: "setup" }
  | { kind: "connecting" }
  | { kind: "done" }
  | { kind: "error"; text: string }
  /** A message from a ribbon command, which has no pane to show it in. */
  | { kind: "notice"; text: string }
  /** The ribbon's Unlink Citations, asking before it acts. */
  | { kind: "confirm-unlink" };

function send(message: DialogMessage) {
  const body = JSON.stringify(message);
  // targetOrigin needs DialogApi 1.2; without it, Office only delivers to a
  // parent on this same domain anyway.
  if (Office.context.requirements.isSetSupported("DialogApi", "1.2")) {
    Office.context.ui.messageParent(body, { targetOrigin: window.location.origin });
  } else {
    Office.context.ui.messageParent(body);
  }
}

export default function ConnectDialog() {
  const params = new URLSearchParams(window.location.search);
  // Only a known code is shown, as the text it stands for: anyone can link
  // to this page, so the URL must not choose the words.
  const code = params.get("message");
  const notice = code === null ? null : isDialogNoticeCode(code) ? DIALOG_NOTICES[code] : DIALOG_NOTICES.failed;
  const confirm = params.get("confirm") === "unlink";
  const [state, setState] = useState<State>(
    confirm ? { kind: "confirm-unlink" } : notice ? { kind: "notice", text: notice } : { kind: "checking" },
  );

  useEffect(() => {
    if (notice || confirm) return;
    fetch("/api/auth/me", { credentials: "same-origin" })
      .then(async (res) => {
        if (res.status === 401) return setState({ kind: "signed-out" });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const me = (await res.json()) as { status?: string; display_name?: string; name?: string; consent_required?: boolean };
        if (me.status !== "approved") return setState({ kind: "pending" });
        if (me.consent_required) return setState({ kind: "setup" });
        setState({ kind: "ready", name: me.display_name || me.name || "" });
      })
      .catch(() => setState({ kind: "error", text: "Can't reach Amberglow. Check your connection and try again." }));
  }, [notice, confirm]);

  const connect = async () => {
    setState({ kind: "connecting" });
    try {
      const res = await fetch("/api/user/extension-tokens", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ purpose: "citations", name: "Microsoft Word" }),
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const { token } = (await res.json()) as { token: string };
      send({ type: "key", token });
      setState({ kind: "done" });
    } catch {
      setState({ kind: "error", text: "Couldn't connect Word. Try again." });
    }
  };

  const cancel = () => send({ type: "error", text: "Sign-in was cancelled." });

  const title = state.kind === "notice" ? "Amberglow" : state.kind === "confirm-unlink" ? "Unlink citations?" : "Connect Word to Amberglow";

  return (
    <main className="dlg">
      <div className="welcome__brand">
        <img src="/addins/icon-80.png" alt="" width={28} height={28} />
        <span>Amberglow Citations</span>
      </div>
      <h1 className="welcome__title">{title}</h1>
      {state.kind === "checking" && <p className="muted">Checking your sign-in…</p>}
      {state.kind === "signed-out" && (
        <>
          <p>Sign in with the account that holds your library. New here? Signing in creates one.</p>
          <a className="btn btn--primary btn--lg" href={loginUrl({ redirect: CONNECT_PATH })}>Sign in</a>
        </>
      )}
      {state.kind === "ready" && (
        <>
          <p>
            {state.name ? `Signed in as ${state.name}. ` : ""}Word will be able to search your library and read citation
            details. It cannot open your PDFs, notes or chats, and you can revoke it any time under Settings.
          </p>
          <div className="dlg__actions">
            <button type="button" className="btn btn--primary btn--lg" onClick={() => void connect()}>Connect Word</button>
            <button type="button" className="btn btn--ghost" onClick={cancel}>Cancel</button>
          </div>
        </>
      )}
      {state.kind === "pending" && (
        <p>Your account is waiting for approval. You'll get an email once it's ready; then sign in here again.</p>
      )}
      {state.kind === "setup" && (
        <>
          <p>Finish setting up your account first, then come back and sign in again.</p>
          <a className="btn btn--primary btn--lg" href="/">Finish setting up</a>
        </>
      )}
      {state.kind === "connecting" && <p className="muted">Connecting…</p>}
      {state.kind === "done" && <p>Connected. You can close this window.</p>}
      {state.kind === "error" && <p className="error" role="alert">{state.text}</p>}
      {state.kind === "notice" && (
        <>
          <p role="alert">{state.text}</p>
          <div className="dlg__actions dlg__actions--row">
            <button type="button" className="btn btn--primary" onClick={() => send({ type: "error", text: "" })}>OK</button>
          </div>
        </>
      )}
      {state.kind === "confirm-unlink" && (
        <>
          <p className="muted">
            Every citation and the bibliography become plain text, for the version you submit. They will no longer
            update. Use Undo straight away if you change your mind.
          </p>
          <div className="dlg__actions dlg__actions--row">
            <button type="button" className="btn btn--ghost" onClick={() => send({ type: "error", text: "" })} autoFocus>Cancel</button>
            <button type="button" className="btn btn--danger" onClick={() => send({ type: "confirm" })}>Unlink</button>
          </div>
        </>
      )}
    </main>
  );
}
