import { useCallback, useEffect, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { downloadText } from "../../lib/download";
import { manifestIdFor, wordManifest } from "../../addins/manifest";

interface AddinKey {
  id: string;
  name: string;
  scopes?: string[];
  created_at: string;
  expires_at: string;
  last_used_at?: string | null;
}

// Keys for the add-ins are extension keys with the citation scope only; the
// browser-extension tab lists the rest.
const CITATION_SCOPE = "citations:read";

/**
 * The Word add-in and the Google Docs add-on: a key for them, the Word
 * manifest for this instance, and how to install each.
 */
export default function CitationsTab() {
  const [keys, setKeys] = useState<AddinKey[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [created, setCreated] = useState<string | null>(null);
  const [copied, setCopied] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [pendingRevoke, setPendingRevoke] = useState<string | null>(null);
  const origin = window.location.origin;

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await authFetch("/api/user/extension-tokens", { credentials: "include" });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const all = (await res.json()) as AddinKey[];
      setKeys(all.filter((k) => k.scopes?.includes(CITATION_SCOPE)));
      setError(null);
    } catch {
      setError("Could not load keys.");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const create = async () => {
    setBusy(true);
    setError(null);
    try {
      const res = await authFetch("/api/user/extension-tokens", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ purpose: "citations" }),
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      setCreated((await res.json()).token);
      void load();
    } catch {
      setError("Could not create a key.");
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (id: string) => {
    try {
      const res = await authFetch(`/api/user/extension-tokens/${id}`, { method: "DELETE", credentials: "include" });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      setPendingRevoke(null);
      void load();
    } catch {
      setError("Could not revoke the key.");
    }
  };

  const copy = (what: string, text: string) => {
    navigator.clipboard.writeText(text).then(() => {
      setCopied(what);
      setTimeout(() => setCopied(null), 2000);
    }, () => setError("Copy failed. Select the text and copy it by hand."));
  };

  const downloadManifest = async () => {
    downloadText(wordManifest(origin, await manifestIdFor(origin)), "amberglow-word-manifest.xml", "application/xml");
  };

  return (
    <div className="settings-stack">
      <div className="setup-panel">
        <section className="settings-section">
          <h3 className="settings-section__title">Add-in key</h3>
          <p className="settings-section__desc">
            For Google Docs, or for Word when its sign-in window can't open: paste it into the add-in on first use.
            Search and citations only. Expires after 90 days.
          </p>
          {created ? (
            <>
              <div className="mcp-token-display">
                <code className="mcp-token-value">{created}</code>
                <button className="mcp-copy-btn mcp-copy-btn--primary" onClick={() => copy("key", created)}>
                  {copied === "key" ? "Copied" : "Copy"}
                </button>
              </div>
              <p className="ext-token-caption">It won't be shown again.</p>
              <div className="ext-token-saved">
                <button type="button" className="ext-token-saved-btn" onClick={() => setCreated(null)}>I've saved it</button>
              </div>
            </>
          ) : (
            <button className="mcp-generate-btn" onClick={() => void create()} disabled={busy}>
              {busy ? "Creating…" : "Create key"}
            </button>
          )}
          {error && <div className="ext-error" role="alert"><span>{error}</span></div>}
        </section>

        <section className="settings-section">
          <h3 className="settings-section__title">Microsoft Word</h3>
          <p className="settings-section__desc">
            A manifest that points Word at this server. Download it, then add it to Word:
          </p>
          <button className="ext-download-btn" onClick={() => void downloadManifest()}>
            Download Word manifest (.xml)
          </button>
          <dl className="setup-fields">
            <div className="setup-field">
              <dt>Word on the web / Mac</dt>
              <dd><span>Home → Add-ins → More Add-ins → My Add-ins → Upload My Add-in → the manifest</span></dd>
            </div>
            <div className="setup-field">
              <dt>Word for Windows</dt>
              <dd><span>Put the manifest in a shared network folder and add it as a trusted add-in catalog
                (File → Options → Trust Center → Trusted Add-in Catalogs), then Insert → My Add-ins → Shared Folder</span></dd>
            </div>
            <div className="setup-field">
              <dt>For a whole organisation</dt>
              <dd><span>Microsoft 365 admin center → Settings → Integrated apps → Upload custom apps</span></dd>
            </div>
          </dl>
          <p className="settings-section__desc">
            The <strong>Cite</strong> button then appears in the Amberglow group of the References tab. Choose{" "}
            <strong>Sign in to Amberglow</strong> there; no key needed.
          </p>
        </section>

        <section className="settings-section">
          <h3 className="settings-section__title">Google Docs</h3>
          <p className="settings-section__desc">
            An Apps Script add-on, in <code>integrations/gdocs/</code> of the Amberglow repository:
          </p>
          <dl className="setup-fields">
            <div className="setup-field">
              <dt>1</dt>
              <dd><span>In a document, open Extensions → Apps Script, and copy in <code>Code.js</code>,{" "}
                <code>Sidebar.html</code>, <code>Setup.html</code> and <code>appsscript.json</code> (or push them with <code>clasp</code>)</span></dd>
            </div>
            <div className="setup-field">
              <dt>2</dt>
              <dd><span>Reload the document and open Extensions → Amberglow → Open citations</span></dd>
            </div>
            <div className="setup-field">
              <dt>3</dt>
              <dd>
                <span>Enter this server's address, then your key: </span>
                <code>{origin}</code>{" "}
                <button className="mcp-copy-btn" onClick={() => copy("origin", origin)}>{copied === "origin" ? "Copied" : "Copy"}</button>
              </dd>
            </div>
          </dl>
          <p className="settings-section__desc">
            Use that document as a template: File → Make a copy keeps the add-on with it.
          </p>
        </section>

        <section className="settings-section">
          <h3 className="settings-section__title">Active keys</h3>
          {loading ? (
            <p className="ext-tokens-empty">Loading…</p>
          ) : keys.length === 0 ? (
            <p className="ext-tokens-empty">No add-in keys yet.</p>
          ) : (
            <table className="ext-tokens-table">
              <thead>
                <tr><th>Name</th><th>Created</th><th>Expires</th><th>Last used</th><th aria-label="actions" /></tr>
              </thead>
              <tbody>
                {keys.map((k) => (
                  <tr key={k.id}>
                    <td>{k.name || "(unnamed)"}</td>
                    <td className="ext-tokens-meta">{new Date(k.created_at).toLocaleDateString()}</td>
                    <td className="ext-tokens-meta">{new Date(k.expires_at).toLocaleDateString()}</td>
                    <td className="ext-tokens-meta">{k.last_used_at ? new Date(k.last_used_at).toLocaleString() : "never"}</td>
                    <td className="ext-tokens-actions">
                      {pendingRevoke === k.id ? (
                        <span className="ext-revoke-confirm">
                          <button className="ext-revoke-confirm-btn" onClick={() => void revoke(k.id)}>Revoke</button>
                          <button className="ext-revoke-cancel-btn" onClick={() => setPendingRevoke(null)}>Cancel</button>
                        </span>
                      ) : (
                        <button className="ext-revoke-btn" onClick={() => setPendingRevoke(k.id)}>Revoke</button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </section>
      </div>
    </div>
  );
}
