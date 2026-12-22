import { useEffect, useState, useCallback } from "react";
// Settings styles ride with the pages that use them (see styles/README.md).
import "../styles/23-settings.css";
import { authFetch } from "../lib/authFetch";
import { CHROME_WEB_STORE_URL, isFirefox } from "../lib/extensionStore";
import { hosted } from "../ext";
import { timeAgo } from "../lib/timeAgo";
import { useIsPhone } from "../hooks/useMediaQuery";
import { Card, EmptyRow, Row, Section, Status } from "./settings/ui";

/** A browser the extension signed in from (GET /api/oauth/apps?scope=extension). */
interface SignedInBrowser {
  id: string;
  client_name: string;
  created_at: string;
  last_used_at: string;
}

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
  const isPhone = useIsPhone();
  const [linkCopied, setLinkCopied] = useState(false);
  const [tokens, setTokens] = useState<ExtensionToken[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [pendingRevokeId, setPendingRevokeId] = useState<string | null>(null);
  const [browsers, setBrowsers] = useState<SignedInBrowser[] | null>(null);
  const [browsersError, setBrowsersError] = useState<string | null>(null);
  const [pendingSignOutId, setPendingSignOutId] = useState<string | null>(null);

  const serverUrl = typeof window !== "undefined"
    ? `${window.location.protocol}//${window.location.host}`
    : "https://your-server.com";

  const loadTokens = useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const res = await authFetch("/api/user/extension-tokens", { credentials: "include" });
      if (!res.ok) throw new Error("failed");
      const data = await res.json();
      // The Word add-in's keys ("Microsoft Word"), and the setup keys
      // earlier versions of the extension took, which still work until they
      // expire: this is where they can be revoked from the app.
      setTokens(Array.isArray(data) ? data : []);
    } catch {
      setLoadError("Could not load tokens.");
    } finally {
      setLoading(false);
    }
  }, []);

  const loadBrowsers = useCallback(async () => {
    setBrowsersError(null);
    try {
      const res = await authFetch("/api/oauth/apps?scope=extension", { credentials: "include" });
      if (!res.ok) throw new Error("failed");
      const data = await res.json();
      setBrowsers(Array.isArray(data.apps) ? data.apps : []);
    } catch {
      setBrowsersError("Could not load signed-in browsers.");
    }
  }, []);

  useEffect(() => {
    if (isLoggedIn) {
      loadTokens();
      void loadBrowsers();
    }
  }, [isLoggedIn, loadTokens, loadBrowsers]);

  const signOutBrowser = async (id: string) => {
    setBrowsersError(null);
    try {
      const res = await authFetch(`/api/oauth/apps/${encodeURIComponent(id)}`, {
        method: "DELETE",
        credentials: "include",
      });
      if (!res.ok) throw new Error("failed");
      setPendingSignOutId(null);
      void loadBrowsers();
    } catch {
      setBrowsersError("Could not sign that browser out.");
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

  /* Keys: the Word add-in's, and setup keys pasted into earlier versions of
     the extension, which are no longer issued. Shown only while there are
     any, so they can be revoked. */
  const tokensTable = loading ? (
    <p className="mcp-client-note">Loading…</p>
  ) : loadError ? (
    <div className="ext-error" role="alert">
      <span>{loadError}</span>
      <button className="ext-error-retry" onClick={loadTokens}>Retry</button>
    </div>
  ) : tokens.length === 0 ? (
    <p className="mcp-client-note">No keys.</p>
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

  /* How the extension signs in: the person types this library's address in
     its Options and allows it here, in the browser. */
  const signInHelp =
    `In the extension's Options, enter ${serverUrl} and click Sign in, then allow it in the window that opens. ` +
    `It stays signed in until you sign it out here, sign out everywhere, or leave it unused for ${TOKEN_IDLE_DAYS} days; ` +
    `after ${TOKEN_LIFETIME_DAYS} days it asks once more.`;

  const browsersList = browsersError ? (
    <div className="ext-error" role="alert">
      <span>{browsersError}</span>
      <button className="ext-error-retry" onClick={() => void loadBrowsers()}>Retry</button>
    </div>
  ) : browsers === null ? null : browsers.length === 0 ? (
    <p className="mcp-client-note">No browser has signed in yet.</p>
  ) : (
    <table className="ext-tokens-table">
      <thead>
        <tr>
          <th>Extension</th>
          <th>Signed in</th>
          <th>Last active</th>
          <th aria-label="actions" />
        </tr>
      </thead>
      <tbody>
        {browsers.map((b) => (
          <tr key={b.id}>
            <td>{b.client_name}</td>
            <td className="ext-tokens-meta">{new Date(b.created_at).toLocaleDateString()}</td>
            <td className="ext-tokens-meta">{timeAgo(b.last_used_at)}</td>
            <td className="ext-tokens-actions">
              {pendingSignOutId === b.id ? (
                <span className="ext-revoke-confirm">
                  <button className="ext-revoke-confirm-btn" onClick={() => signOutBrowser(b.id)}>Sign out</button>
                  <button className="ext-revoke-cancel-btn" onClick={() => setPendingSignOutId(null)}>Cancel</button>
                </span>
              ) : (
                <button className="ext-revoke-btn" onClick={() => setPendingSignOutId(b.id)}>Sign out</button>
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
  const copyInstallLink = () => {
    navigator.clipboard.writeText(`${serverUrl}/extension`).then(() => {
      setLinkCopied(true);
      setTimeout(() => setLinkCopied(false), 2000);
    });
  };
  // Neither store installs it in a phone's browser, so a phone gets the link
  // to open on a computer instead.
  const storeLink = isPhone ? (
    <button type="button" className="settings-btn" onClick={copyInstallLink}>
      {linkCopied ? "Copied" : "Copy link"}
    </button>
  ) : (
    <div className="ext-install-links">
      {!firefoxLink ? chromeLink : isFirefox() ? [firefoxLink, chromeLink] : [chromeLink, firefoxLink]}
    </div>
  );
  const installNote = isPhone
    ? `The extension is for a browser on a computer. Open ${serverUrl}/extension there to install it.`
    : "Chrome, Edge, Brave and other Chromium browsers install it from the Chrome Web Store." +
    (firefoxLink ? " Firefox on desktop (version 140 or later) installs it from here and keeps it up to date." : "");

  /* Inside the overlay this is a settings panel: the install links, how to
     sign in, the browsers signed in, and any keys still live. It is drawn with the parts
     every other settings tab uses, so the controls sit on a card under their
     heading rather than loose on the canvas. */
  if (embedded) {
    return (
      <div className="setup-panel">
        <Section title="Install">
          <Card>
            <Row label="Browser extension" help={installNote} control={storeLink} />
          </Card>
        </Section>

        <Section title="Sign in from the extension" description={signInHelp}>
          <Card>
            <Row label="Library address" control={<code className="setup-secret__value">{serverUrl}</code>} />
          </Card>
        </Section>

        {isLoggedIn && (
          <Section title="Signed-in browsers" description="Sign a browser out to stop its extension saving to your library.">
            <Card>
              {browsersError ? (
                <Row
                  label={browsersError}
                  control={<button type="button" className="settings-btn" onClick={() => void loadBrowsers()}>Retry</button>}
                />
              ) : browsers === null ? (
                <Row label="Loading…" />
              ) : browsers.length === 0 ? (
                <EmptyRow label="No signed-in browsers yet" help="Sign in from the extension, and the browser is listed here." />
              ) : (
                browsers.map((b) => (
                  <Row
                    key={b.id}
                    label={b.client_name}
                    help={`Signed in ${new Date(b.created_at).toLocaleDateString()} · last active ${timeAgo(b.last_used_at)}`}
                    control={pendingSignOutId === b.id ? (
                      <span className="setup-actions">
                        <button type="button" className="settings-btn" onClick={() => setPendingSignOutId(null)}>Cancel</button>
                        <button type="button" className="settings-btn settings-btn--danger" onClick={() => signOutBrowser(b.id)}>Sign out</button>
                      </span>
                    ) : (
                      <button type="button" className="settings-btn" onClick={() => setPendingSignOutId(b.id)}>Sign out</button>
                    )}
                  />
                ))
              )}
            </Card>
          </Section>
        )}

        {isLoggedIn && !loading && (loadError || tokens.length > 0) && (
          <Section
            title="Keys"
            description="The Word add-in's keys, and setup keys pasted into earlier versions of the extension, which keep working until they expire. Revoke one to sign it out."
          >
            <Card>
              {loadError ? (
                <Row
                  label="Could not load keys."
                  control={<button type="button" className="settings-btn" onClick={loadTokens}>Retry</button>}
                />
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
              {actionError && <Status tone="error">{actionError}</Status>}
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
        <h1 className="mcp-headline">Browser extension</h1>
        <p className="mcp-subtitle">
          Save the paper you're reading to your library, including paywalled
          or VPN-gated papers your browser can already open.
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
        <h2><span className="mcp-step-number">2</span>Sign in from the extension</h2>
        <p className="mcp-step-desc">{signInHelp}</p>
        <div className="ext-options-sketch" aria-hidden="true">
          <span className="ext-options-sketch-title">Extension · Options</span>
          <div className="ext-options-sketch-field">
            <span>Library address</span>
            <span className="ext-options-sketch-caret">{serverUrl}</span>
          </div>
        </div>
        {isLoggedIn && (
          <div className="mcp-token-area">
            <h3 className="ext-tokens-heading">Signed-in browsers</h3>
            {browsersList}
          </div>
        )}
        <p className="mcp-step-desc">
          Then open any PDF in a tab, click the extension icon and pick a
          collection to add it to your library.
        </p>
      </section>

      {isLoggedIn && !loading && (loadError || tokens.length > 0) && (
        <section className="mcp-step">
          <h2>Keys</h2>
          <p className="mcp-step-desc">
            The Word add-in's keys, and setup keys pasted into earlier versions
            of the extension, which keep working until they expire. Revoke one
            to sign it out.
          </p>
          <div className="mcp-token-area">
            {tokensTable}
            {actionError && (
              <div className="ext-error" role="alert">
                <span>{actionError}</span>
              </div>
            )}
          </div>
        </section>
      )}
    </div>
  );
}
