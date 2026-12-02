import { useState } from "react";
import type { DocHost } from "./host";
import { PaneLink } from "./ui";
import { appUrl } from "./ui-helpers";
import { legalLinks } from "../legalLinks";

interface Props {
  host: DocHost;
  onConnect: (token: string) => Promise<void>;
  error: string | null;
}

/**
 * What a person sees before the pane is connected: what the add-in does, a
 * sign-in that mints a key for them, and pasting a key by hand as the
 * fallback (and the only way in hosts without a sign-in dialog).
 */
export default function Connect({ host, onConnect, error }: Props) {
  const [draft, setDraft] = useState("");
  const [showKey, setShowKey] = useState(!host.signIn);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string | null>(null);

  const signIn = async () => {
    if (!host.signIn) return;
    setBusy(true);
    setMessage(null);
    try {
      await onConnect(await host.signIn());
    } catch (err) {
      setMessage(err instanceof Error ? err.message : "Sign-in failed.");
    } finally {
      setBusy(false);
    }
  };

  const paste = async () => {
    const t = draft.trim();
    if (!t) return;
    if (!t.startsWith("ext_")) {
      setMessage("That doesn't look like an add-in key. Keys start with “ext_”.");
      return;
    }
    setDraft("");
    await onConnect(t);
  };

  const shown = message ?? error;

  return (
    <div className="welcome">
      <div className="welcome__brand">
        <img src="/addins/icon-80.png" alt="" width={28} height={28} />
        <span>Amberglow Citations</span>
      </div>
      <div>
        <h1 className="welcome__title">Cite from your library as you write</h1>
        <p className="welcome__lede">Search your papers, insert citations, and keep the bibliography in step, in any journal&apos;s style.</p>
      </div>

      <p className="welcome__demo" aria-hidden="true">
        Retrieval improves factual recall <mark>Lewis et al. 2020</mark> <mark>p. 4</mark>
      </p>

      <ol className="steps">
        <li><span><strong>Add/Edit Citation</strong> — type a title or author, press Enter to add it.</span></li>
        <li><span>Click a paper's bubble for a page number, prefix or suffix.</span></li>
        <li>
          <span>
            <strong>Bibliography</strong>, <strong>Refresh</strong> and <strong>Document Preferences</strong>{" "}
            {host.name === "word" ? "are on the ribbon's Amberglow tab." : "are along the bottom of this pane."}
          </span>
        </li>
      </ol>

      <div className="welcome__actions">
        {host.signIn && (
          <button type="button" className="btn btn--primary btn--lg btn--block" disabled={busy} onClick={() => void signIn()}>
            {busy ? "Waiting for sign-in…" : "Sign in to Amberglow"}
          </button>
        )}
        <p className="hint">
          No account yet? <PaneLink host={host} href={appUrl("/")}>Create one for free</PaneLink>, then sign in here.
        </p>
      </div>

      {showKey ? (
        <div className="keyform">
          <label className="fld">
            <span className="fld__name">Add-in key</span>
            <input
              className="ctl"
              type="password"
              autoComplete="off"
              placeholder="ext_…"
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => { if (e.key === "Enter") void paste(); }}
            />
          </label>
          <p className="hint">
            Create a key under{" "}
            <PaneLink host={host} href={appUrl("/settings/citations")}>Settings → Word &amp; Google Docs</PaneLink>.
            It can search your library and read citation details, nothing else.
          </p>
          <button type="button" className="btn btn--ghost" onClick={() => void paste()} disabled={!draft.trim()}>
            Connect with key
          </button>
        </div>
      ) : (
        <button type="button" className="link" style={{ alignSelf: "flex-start" }} onClick={() => setShowKey(true)}>
          Use an add-in key instead
        </button>
      )}

      {shown && <p className="error" role="alert">{shown}</p>}

      <p className="fineprint">
        <PaneLink host={host} href={appUrl("/addins/word/support/")}>Help</PaneLink>
        {legalLinks.privacy && <PaneLink host={host} href={appUrl(legalLinks.privacy)}>Privacy</PaneLink>}
        {legalLinks.terms && <PaneLink host={host} href={appUrl(legalLinks.terms)}>Terms</PaneLink>}
      </p>
    </div>
  );
}
