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
 * What a person sees before the pane is connected: what the add-in does, and
 * a sign-in that mints a key for them.
 */
export default function Connect({ host, onConnect, error }: Props) {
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
        <li><span><strong>Add/Edit Citation</strong>: type a title or author, then press Enter to add it.</span></li>
        <li><span>Click a paper's bubble for a page number, prefix or suffix.</span></li>
        <li>
          <span>
            <strong>Bibliography</strong>, <strong>Refresh</strong> and <strong>Document Preferences</strong>{" "}
            are on the ribbon&apos;s Amberglow tab.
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

      {shown && <p className="error" role="alert">{shown}</p>}

      <p className="fineprint">
        <PaneLink host={host} href={appUrl("/addins/word/support/")}>Help</PaneLink>
        {legalLinks.privacy && <PaneLink host={host} href={appUrl(legalLinks.privacy)}>Privacy</PaneLink>}
        {legalLinks.terms && <PaneLink host={host} href={appUrl(legalLinks.terms)}>Terms</PaneLink>}
      </p>
    </div>
  );
}
