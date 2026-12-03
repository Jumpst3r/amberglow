import { useEffect, useState, useCallback } from "react";
// Settings styles ride with the pages that use them (see styles/README.md).
import "../styles/23-settings.css";
import { authFetch } from "../lib/authFetch";
import { CHROME_WEB_STORE_URL, isFirefox } from "../lib/extensionStore";
import { hosted } from "../ext";
import { Card, Row, Section, Status } from "./settings/ui";

interface ExtensionToken {
  id: string;
  name: string;
  scopes?: string[];
  created_at: string;
  expires_at: string;
  last_used_at?: string | null;
}

/** Mirrors the server's default: 90 days, and dead after 60 days unused. */
const TOKEN_LIFETIME_DAYS = 90;
const TOKEN_IDLE_DAYS = 60;

interface Props {
  isLoggedIn: boolean;
  /** Rendered inside the desktop overlay rather than as its own route: the
   *  dialog runs its own entrance animation, so the page skips its. */
  embedded?: boolean;
}

export default function ExtensionPage({ isLoggedIn, embedded = false }: Props) {
  const [tokens, setTokens] = useState<ExtensionToken[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [newName, setNewName] = useState("");
  const [justCreated, setJustCreated] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [pendingRevokeId, setPendingRevokeId] = useState<string | null>(null);
  const [generating, setGenerating] = useState(false);

  const serverUrl = typeof window !== "undefined"
    ? `${window.location.protocol}//${window.location.host}`
    : "https://your-server.com";

  // Bundle server URL + token into one "setup key" the user pastes into the
  // extension. Avoids asking them to type a URL anywhere.
  const setupKey = justCreated
    ? "trk_" + (typeof window !== "undefined"
        ? btoa(JSON.stringify({
            s: serverUrl,
            t: justCreated,
            // The popup is a separate document, so carry the app's explicit
            // preference rather than guessing from the operating system.
            d: document.documentElement.classList.contains("theme-dark") ? "dark" : "light",
          }))
            .replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "")
        : "")
    : null;

  const loadTokens = useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const res = await authFetch("/api/user/extension-tokens", { credentials: "include" });
      if (!res.ok) throw new Error("failed");
      const data = await res.json();
      // The Word add-in's keys ("Microsoft Word") are listed too: this is
      // where they can be revoked from the app.
      setTokens(Array.isArray(data) ? data : []);
    } catch {
      setLoadError("Could not load tokens.");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (isLoggedIn) loadTokens();
  }, [isLoggedIn, loadTokens]);

  const createToken = async () => {
    setActionError(null);
    setGenerating(true);
    try {
      const res = await authFetch("/api/user/extension-tokens", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name: newName.trim() || "Browser extension" }),
      });
      if (!res.ok) throw new Error("failed");
      const data = await res.json();
      setJustCreated(data.token);
      setNewName("");
      loadTokens();
    } catch {
      setActionError("Could not create token.");
    } finally {
      setGenerating(false);
    }
  };

  const revokeToken = async (id: string) => {
    setActionError(null);
    try {
      const res = await authFetch(`/api/user/extension-tokens/${id}`, {
        method: "DELETE",
        credentials: "include",
      });
      if (!res.ok) throw new Error("failed");
      setPendingRevokeId(null);
      loadTokens();
    } catch {
      setActionError("Could not revoke token.");
    }
  };

  const copyToClipboard = (text: string) => {
    navigator.clipboard.writeText(text).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    });
  };

  /* The working parts, written once: the page and the dialog arrange them
     differently but drive the same state. */
  const keyControl = setupKey ? (
    <>
      <div className="mcp-token-display">
        <code className="mcp-token-value">{setupKey}</code>
        <button
          className="mcp-copy-btn mcp-copy-btn--primary"
          onClick={() => copyToClipboard(setupKey)}
        >
          {copied ? "Copied" : "Copy"}
        </button>
      </div>
      <p className="ext-token-caption">
        Your token, with this server's address bundled in. It won't be shown
        again.
      </p>
      <div className="ext-token-saved">
        <button
          type="button"
          className="ext-token-saved-btn"
          onClick={() => setJustCreated(null)}
        >
          I've saved it
        </button>
      </div>
    </>
  ) : (
    <div className="ext-token-row">
      <input
        type="text"
        className="ext-input"
        placeholder="Token name (e.g. Laptop). Press Enter to generate."
        value={newName}
        onChange={(e) => setNewName(e.target.value)}
        onKeyDown={(e) => { if (e.key === "Enter" && !generating) createToken(); }}
      />
      <button
        className="mcp-generate-btn"
        onClick={createToken}
        disabled={generating}
      >
        {generating ? "Generating…" : "Generate token"}
      </button>
    </div>
  );

  const tokensTable = loading ? (
    <p className="ext-tokens-empty">Loading…</p>
  ) : loadError ? (
    <div className="ext-error" role="alert">
      <span>{loadError}</span>
      <button className="ext-error-retry" onClick={loadTokens}>Retry</button>
    </div>
  ) : tokens.length === 0 ? (
    <p className="ext-tokens-empty">No active tokens. Generate one above.</p>
  ) : (
    <table className="ext-tokens-table">
      <thead>
        <tr>
          <th>Name</th>
          <th>Created</th>
          <th>Expires</th>
          <th>Last used</th>
          <th aria-label="actions" />
        </tr>
      </thead>
      <tbody>
        {tokens.map((t) => (
          <tr key={t.id}>
            <td>{t.name || "(unnamed)"}</td>
            <td className="ext-tokens-meta">
              {new Date(t.created_at).toLocaleDateString()}
            </td>
            <td className="ext-tokens-meta">
              {new Date(t.expires_at).toLocaleDateString()}
            </td>
            <td className="ext-tokens-meta">
              {t.last_used_at ? new Date(t.last_used_at).toLocaleString() : "never"}
            </td>
            <td className="ext-tokens-actions">
              {pendingRevokeId === t.id ? (
                <span className="ext-revoke-confirm">
                  <button
                    className="ext-revoke-confirm-btn"
                    onClick={() => revokeToken(t.id)}
                  >
                    Revoke {t.name || "this"}
                  </button>
                  <button
                    className="ext-revoke-cancel-btn"
                    onClick={() => setPendingRevokeId(null)}
                  >
                    Cancel
                  </button>
                </span>
              ) : (
                <button
                  className="ext-revoke-btn"
                  onClick={() => setPendingRevokeId(t.id)}
                >
                  Revoke
                </button>
              )}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );

  const chromeLink = (
    <a
      key="chrome"
      className="ext-download-btn"
      href={CHROME_WEB_STORE_URL}
      target="_blank"
      rel="noopener noreferrer"
    >
      Add to Chrome <span aria-hidden="true">↗</span>
    </a>
  );
  // Same tab: Firefox shows its install prompt over the page.
  const firefoxUrl = hosted.firefoxExtensionUrl;
  const firefoxLink = firefoxUrl && (
    <a key="firefox" className="ext-download-btn" href={firefoxUrl}>
      Add to Firefox
    </a>
  );
  const storeLink = (
    <div className="ext-install-links">
      {!firefoxLink ? chromeLink : isFirefox() ? [firefoxLink, chromeLink] : [chromeLink, firefoxLink]}
    </div>
  );
  const installNote =
    "Chrome, Edge, Brave and other Chromium browsers install it from the Chrome Web Store." +
    (firefoxLink ? " Firefox on desktop (version 140 or later) installs it from here and keeps it up to date." : "");

  /* Inside the overlay this is a settings panel: the bundle, the keys that
     authenticate it, and the keys already issued. No hero, no pitch — and
     drawn with the parts every other settings tab uses, so the controls sit
     on a card under their heading rather than loose on the canvas. */
  if (embedded) {
    return (
      <div className="setup-panel">
        <Section title="Install">
          <Card>
            <Row label="Browser extension" help={installNote} control={storeLink} />
          </Card>
        </Section>

        <Section
          title="Setup key"
          description={`This server's address and a token, in one string. Paste it into the extension's Options page. Keys expire after ${TOKEN_LIFETIME_DAYS} days, or after ${TOKEN_IDLE_DAYS} days unused.`}
        >
          <Card>
            {!isLoggedIn ? (
              <Row
                label="New key"
                help="Log in to manage keys."
                control={<a href="/api/auth/login" className="settings-btn settings-btn--primary">Log in</a>}
              />
            ) : setupKey ? (
              <Row label="Your new key" help="Your token, with this server's address bundled in. It won't be shown again.">
                <div className="setup-secret">
                  <code className="setup-secret__value">{setupKey}</code>
                  <button type="button" className="settings-btn" onClick={() => copyToClipboard(setupKey)}>
                    {copied ? "Copied" : "Copy"}
                  </button>
                  <button type="button" className="settings-btn settings-btn--primary" onClick={() => setJustCreated(null)}>
                    I've saved it
                  </button>
                </div>
                {actionError && <Status tone="error">{actionError}</Status>}
              </Row>
            ) : (
              <Row label="New key" htmlFor="ext-key-name" help="Name it after the browser it is for.">
                <div className="setup-secret">
                  <input
                    id="ext-key-name"
                    type="text"
                    className="settings-input"
                    placeholder="e.g. Laptop"
                    value={newName}
                    onChange={(e) => setNewName(e.target.value)}
                    onKeyDown={(e) => { if (e.key === "Enter" && !generating) createToken(); }}
                  />
                  <button type="button" className="settings-btn settings-btn--primary" onClick={createToken} disabled={generating}>
                    {generating ? "Generating…" : "Generate key"}
                  </button>
                </div>
                {actionError && <Status tone="error">{actionError}</Status>}
              </Row>
            )}
          </Card>
        </Section>

        {isLoggedIn && (
          <Section title="Active keys" description="Revoke a key to sign that browser, or Word, out.">
            <Card>
              {loading ? (
                <Row label="Loading…" />
              ) : loadError ? (
                <Row
                  label="Could not load keys."
                  control={<button type="button" className="settings-btn" onClick={loadTokens}>Retry</button>}
                />
              ) : tokens.length === 0 ? (
                <Row label="No active keys" help="Generate one above." />
              ) : (
                tokens.map((t) => (
                  <Row
                    key={t.id}
                    label={t.name || "(unnamed)"}
                    help={`Created ${new Date(t.created_at).toLocaleDateString()} · expires ${new Date(t.expires_at).toLocaleDateString()} · ${t.last_used_at ? `last used ${new Date(t.last_used_at).toLocaleDateString()}` : "never used"}`}
                    control={pendingRevokeId === t.id ? (
                      <span className="setup-actions">
                        <button type="button" className="settings-btn" onClick={() => setPendingRevokeId(null)}>Cancel</button>
                        <button type="button" className="settings-btn settings-btn--danger" onClick={() => revokeToken(t.id)}>Revoke</button>
                      </span>
                    ) : (
                      <button type="button" className="settings-btn" onClick={() => setPendingRevokeId(t.id)}>Revoke</button>
                    )}
                  />
                ))
              )}
            </Card>
          </Section>
        )}

        <Section title="Use responsibly">
          <Card padded>
            <p className="settings-section__desc">
              Only import what you're licensed to access. Saving the paper you're
              reading is fine; scripted bulk collection is not, and sharing
              paywalled material may breach your publisher's terms.
            </p>
          </Card>
        </Section>
      </div>
    );
  }

  return (
    <div className={`mcp-page ext-page${embedded ? "" : " page-enter"}`}>
      <section className="mcp-hero">
        <p className="mcp-greeting">Browser extension</p>
        <h1 className="mcp-headline">Save any PDF you can read.</h1>
        <p className="mcp-subtitle">
          Send the paper you're reading straight into your library, including
          paywalled or VPN-gated papers your browser can already access. Click
          the toolbar icon, pick a collection, done.
        </p>
      </section>

      <section className="mcp-step">
        <h2><span className="mcp-step-number">1</span>Install the extension</h2>
        <p className="mcp-step-desc">{installNote}</p>
        <div style={{ margin: "0.75rem 0" }}>{storeLink}</div>
      </section>

      <section className="ext-callout">
        <p className="ext-callout-label">Use responsibly</p>
        <p className="ext-callout-body">
          Only import content you're licensed to access. Saving the paper
          you're reading is fine; scripted bulk collection is not. Sharing a
          collection containing paywalled material with other users may breach
          your publisher's terms.
        </p>
      </section>

      <section className="mcp-step">
        <h2><span className="mcp-step-number">2</span>Generate a token</h2>
        <p className="mcp-step-desc">
          Tokens let the extension read your collections and import PDFs as
          you, and nothing else. They expire after {TOKEN_LIFETIME_DAYS} days (or{" "}
          {TOKEN_IDLE_DAYS} days unused); revoke them here when a device is lost
          or no longer needed.
        </p>

        {!isLoggedIn ? (
          <div className="mcp-login-prompt">
            <p>You need to be logged in to manage tokens.</p>
            <a href="/api/auth/login" className="ext-login-btn">Log in</a>
          </div>
        ) : (
          <div className="mcp-token-area">
            {keyControl}

            {actionError && (
              <div className="ext-error" role="alert">
                <span>{actionError}</span>
              </div>
            )}

            <h3 className="ext-tokens-heading">Active tokens</h3>
            {tokensTable}
          </div>
        )}
      </section>

      <section className="mcp-step">
        <h2><span className="mcp-step-number">3</span>Configure and use</h2>
        <p className="mcp-step-desc">
          Right-click the extension's toolbar icon, choose "Options", and paste
          the setup key into the single field there. Then open any PDF in a
          tab, click the extension icon, pick a collection, and the PDF is
          ingested into your library.
        </p>
        <div className="ext-options-sketch" aria-hidden="true">
          <span className="ext-options-sketch-title">Extension · Options</span>
          <div className="ext-options-sketch-field">
            <span>Paste setup key</span>
            <span className="ext-options-sketch-caret">trk_…</span>
          </div>
        </div>
      </section>
    </div>
  );
}
