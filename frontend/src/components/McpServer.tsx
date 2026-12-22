import { useCallback, useEffect, useState, type ReactNode } from "react";
// Settings styles ride with the pages that use them (see styles/README.md).
import "../styles/23-settings.css";
import { authFetch } from "../lib/authFetch";
import { useIsPhone } from "../hooks/useMediaQuery";
import { MCP_CLIENTS, TOKEN_PLACEHOLDER } from "../lib/mcpClients";
import { timeAgo } from "../lib/timeAgo";
import { Card, Disclosure, EmptyRow, Row, Section, Segmented, Status } from "./settings/ui";

const CopyIcon = () => (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <rect x="9" y="9" width="13" height="13" rx="2" ry="2" />
    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
  </svg>
);

const CheckIcon = () => (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <polyline points="20 6 9 17 4 12" />
  </svg>
);

/* The tools the server actually advertises, by their wire names — what a
 * client will list once connected, and what you name when telling an agent
 * which one to use. Kept in the order the server registers them. */
const TOOLS: { name: string; summary: string }[] = [
  { name: "list_collections", summary: "Collections you own and ones shared with you." },
  { name: "list_documents", summary: "Documents with metadata, collection and tags; paged, filterable by collection or tag." },
  { name: "query_rag", summary: "Semantic search over your papers' text; returns matching passages, not an answer." },
  { name: "present_answer", summary: "Publish a synthesized answer as a citable page, after checking every citation." },
  { name: "find_related_work", summary: "Most-cited papers your library references but does not hold." },
  { name: "upload_document", summary: "Add a PDF sent as base64 bytes; returns a job id." },
  { name: "get_job_status", summary: "Follow an upload until its paper is searchable." },
  { name: "search_library", summary: "Keyword search across titles, authors, abstracts, notes, highlights, tags." },
  { name: "set_tags", summary: "Add, remove or replace the tags on one of your documents." },
  { name: "add_to_collection", summary: "File documents into a collection, creating it if needed." },
  { name: "list_tags", summary: "Every tag you have, with how many papers carry it." },
  { name: "rename_tag", summary: "Rename a tag everywhere, merging it into one of the same name." },
  { name: "delete_tag", summary: "Remove a tag from every paper and delete it." },
  { name: "create_collection", summary: "Create a collection, or a whole nested path of them." },
  { name: "rename_collection", summary: "Rename a collection; everything inside comes with it." },
  { name: "move_collection", summary: "Re-nest a collection, or move it back to the top level." },
  { name: "delete_collection", summary: "Remove a level of the tree, keeping what was inside it." },
  { name: "update_document_metadata", summary: "Correct a paper's title, authors, venue, year, DOI." },
  { name: "trash_documents", summary: "Move papers to the trash, recoverably." },
  { name: "restore_documents", summary: "Bring papers back out of the trash." },
  { name: "list_trash", summary: "What is in the trash, and how long it has left." },
  { name: "get_document", summary: "One paper in full: record, abstract, notes, highlights, page text." },
  { name: "export_citations", summary: "BibTeX, RIS or CSL-JSON for papers, a collection or a tag." },
  { name: "find_duplicates", summary: "Copies of the same paper, by DOI, title or the import check." },
  { name: "merge_documents", summary: "Fold duplicate copies into one, keeping tags and metadata." },
];

interface McpServerProps {
  isLoggedIn: boolean;
  /** Rendered inside the desktop overlay rather than as its own route: the
   *  dialog runs its own entrance animation, so the page skips its. */
  embedded?: boolean;
}

/** An agent the person approved in the browser (GET /api/oauth/apps). */
interface ConnectedApp {
  id: string;
  client_name: string;
  created_at: string;
  last_used_at: string;
}

/** How the agent gets in: it signs in by itself (OAuth, the default), or
 *  carries a token pasted from this page. */
type AuthMode = "signin" | "token";

const AUTH_MODES: { key: AuthMode; label: string }[] = [
  { key: "signin", label: "Sign in from the agent" },
  { key: "token", label: "Paste a token" },
];

/**
 * A command as shown. A line that goes on with a trailing backslash keeps it
 * beside the character before it, so a narrow block wraps earlier instead of
 * leaving the backslash alone on a line. The text itself is unchanged.
 */
function commandText(snippet: string): ReactNode {
  return snippet.split(/(\S \\(?=\n))/).map((part, i) =>
    i % 2 ? <span key={i} className="mcp-code-block__continue">{part}</span> : part);
}

/** Days a hand-made token lasts (backend auth.mcpTokenTTL). */
const TOKEN_DAYS = 7;

export default function McpServer({ isLoggedIn, embedded = false }: McpServerProps) {
  const isPhone = useIsPhone();
  const [authMode, setAuthMode] = useState<AuthMode>("signin");
  const [apps, setApps] = useState<ConnectedApp[] | null>(null);
  const [appsError, setAppsError] = useState<string | null>(null);
  const [pendingRevokeId, setPendingRevokeId] = useState<string | null>(null);
  const [token, setToken] = useState<string | null>(null);
  const [client, setClient] = useState(MCP_CLIENTS[0].id);
  const [copied, setCopied] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const fetchToken = async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await authFetch("/api/auth/token", { credentials: "include" });
      if (!res.ok) throw new Error("Failed to fetch token");
      const data = await res.json();
      setToken(data.token);
    } catch {
      setError("Could not generate token. Please try again.");
    } finally {
      setLoading(false);
    }
  };

  const loadApps = useCallback(async () => {
    setAppsError(null);
    try {
      const res = await authFetch("/api/oauth/apps?scope=mcp", { credentials: "include" });
      if (!res.ok) throw new Error("failed");
      const data = await res.json();
      setApps(Array.isArray(data.apps) ? data.apps : []);
    } catch {
      setAppsError("Could not load connected apps.");
    }
  }, []);

  useEffect(() => {
    if (isLoggedIn) void loadApps();
  }, [isLoggedIn, loadApps]);

  const revokeApp = async (id: string) => {
    setAppsError(null);
    try {
      const res = await authFetch(`/api/oauth/apps/${encodeURIComponent(id)}`, {
        method: "DELETE",
        credentials: "include",
      });
      if (!res.ok) throw new Error("failed");
      setPendingRevokeId(null);
      void loadApps();
    } catch {
      setAppsError("Could not disconnect the app.");
    }
  };

  const copyToClipboard = (text: string) => {
    navigator.clipboard.writeText(text).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    });
  };

  const serverUrl = typeof window !== "undefined"
    ? `${window.location.protocol}//${window.location.host}/mcp`
    : "https://your-server.com/mcp";

  /* Every client reaches the same server over the same transport with the
     same header; what differs is where that goes and how it is spelled. The
     snippet is built from this server's own URL so a self-hosted instance
     hands out its own address, not the one this page was written against. */
  const selected = MCP_CLIENTS.find((c) => c.id === client) ?? MCP_CLIENTS[0];
  const signIn = authMode === "signin";
  const snippet = signIn ? selected.signIn(serverUrl) : selected.snippet(serverUrl, token ?? TOKEN_PLACEHOLDER);
  const snippetTarget = signIn ? selected.signInTarget ?? selected.target : selected.target;
  const snippetNote = signIn ? selected.signInNote : selected.note;

  /* The token control and the command block are the working parts of this
     screen; the page and the dialog frame them differently but operate the
     same state, so they are written once here. */
  const tokenControl = !isLoggedIn ? (
    <div className="mcp-login-prompt">
      <p>You need to be logged in to generate a token.</p>
      <a href="/api/auth/login" className="mcp-login-btn">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <path d="M15 3h4a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-4" />
          <polyline points="10 17 15 12 10 7" />
          <line x1="15" y1="12" x2="3" y2="12" />
        </svg>
        Log in
      </a>
    </div>
  ) : (
    <div className="mcp-token-area">
      {!token ? (
        <button className="mcp-generate-btn" onClick={fetchToken} disabled={loading}>
          {loading ? "Generating…" : "Generate token"}
        </button>
      ) : (
        <div className="mcp-token-display">
          <code className="mcp-token-value">{token}</code>
          <button className="mcp-copy-btn" onClick={() => copyToClipboard(token)}>
            {copied ? <CheckIcon /> : <CopyIcon />}
            {copied ? "Copied" : "Copy"}
          </button>
        </div>
      )}
      {error && <p className="mcp-error">{error}</p>}
    </div>
  );

  const authToggle = (
    <Segmented options={AUTH_MODES} value={authMode} onChange={setAuthMode} label="How your agent signs in" />
  );

  const commandBlock = (
    <div className="mcp-clients">
      <div className="mcp-client-tabs" role="tablist" aria-label="MCP client">
        {MCP_CLIENTS.map((c) => (
          <button
            key={c.id}
            role="tab"
            type="button"
            aria-selected={c.id === selected.id}
            className={`mcp-client-tab${c.id === selected.id ? " is-active" : ""}`}
            onClick={() => setClient(c.id)}
          >
            {c.name}
          </button>
        ))}
      </div>
      <div className="mcp-code-block">
        <div className="mcp-code-header">
          <span>{snippetTarget}</span>
          <button className="mcp-copy-btn" onClick={() => copyToClipboard(snippet)}>
            <CopyIcon />
            Copy
          </button>
        </div>
        <pre><code>{commandText(snippet)}</code></pre>
      </div>
      {snippetNote && <p className="mcp-client-note">{snippetNote}</p>}
    </div>
  );

  /* The agents the person approved in the browser. Each keeps itself signed
     in until it is disconnected here, goes unused for two months, or reaches
     three; then it asks for approval again. */
  const appsBlock = !isLoggedIn ? null : appsError ? (
    <p className="mcp-error">{appsError}</p>
  ) : apps === null ? null : apps.length === 0 ? (
    <p className="mcp-client-note">No agent has connected yet. Once you approve one, it is listed here.</p>
  ) : (
    <table className="ext-tokens-table">
      <thead>
        <tr>
          <th>App</th>
          <th>Connected</th>
          <th>Last active</th>
          <th aria-label="actions" />
        </tr>
      </thead>
      <tbody>
        {apps.map((a) => (
          <tr key={a.id}>
            <td>{a.client_name}</td>
            <td className="ext-tokens-meta">{new Date(a.created_at).toLocaleDateString()}</td>
            <td className="ext-tokens-meta">{timeAgo(a.last_used_at)}</td>
            <td className="ext-tokens-actions">
              {pendingRevokeId === a.id ? (
                <span className="ext-revoke-confirm">
                  <button className="ext-revoke-confirm-btn" onClick={() => revokeApp(a.id)}>
                    Disconnect {a.client_name}
                  </button>
                  <button className="ext-revoke-cancel-btn" onClick={() => setPendingRevokeId(null)}>
                    Cancel
                  </button>
                </span>
              ) : (
                <button className="ext-revoke-btn" onClick={() => setPendingRevokeId(a.id)}>
                  Disconnect
                </button>
              )}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );

  /* Inside the overlay this is a settings panel: labelled sections and the
     controls themselves, since whoever opened it came to fetch a token and a
     command. It is drawn with the same parts as every other settings tab (a
     section heading, then a card with the controls on it). */
  if (embedded || isPhone) {
    const copyValue = (value: string, label: string) => (
      <button
        type="button"
        className="settings-btn settings-btn--icon"
        onClick={() => copyToClipboard(value)}
        aria-label={`Copy ${label}`}
        title={`Copy ${label}`}
      >
        <CopyIcon />
      </button>
    );
    return (
      <div className={`setup-panel${embedded ? "" : " setup-panel--page"}`}>
        {!embedded && <h1 className="setup-panel__title">MCP server</h1>}
        <Section
          title="Connect your agent"
          description="Add the server to your agent. The first time it connects, it opens your browser to ask for access; approve it, and it keeps itself signed in."
        >
          <Card>
            <Row label="How it signs in" control={authToggle} />
            <Row label="Your agent">{commandBlock}</Row>
          </Card>
        </Section>

        {!signIn && (
          <Section
            title="Token"
            description={`For an agent that cannot sign in by itself. Same access to your library as this browser, for ${TOKEN_DAYS} days; then generate a new one. Treat it like a password.`}
          >
            <Card>
              {!isLoggedIn ? (
                <Row
                  label="Personal token"
                  help="Log in to generate a token."
                  control={<a href="/api/auth/login" className="settings-btn settings-btn--primary">Log in</a>}
                />
              ) : (
                <Row
                  label="Personal token"
                  help={token ? "Copy it into your agent's configuration above." : undefined}
                  control={!token && (
                    <button type="button" className="settings-btn settings-btn--primary" onClick={fetchToken} disabled={loading}>
                      {loading ? "Generating…" : "Generate token"}
                    </button>
                  )}
                >
                  {token && (
                    <div className="setup-secret">
                      <code className="setup-secret__value">{token}</code>
                      <button type="button" className="settings-btn" onClick={() => copyToClipboard(token)}>
                        {copied ? <CheckIcon /> : <CopyIcon />}
                        {copied ? "Copied" : "Copy"}
                      </button>
                    </div>
                  )}
                  {error && <Status tone="error">{error}</Status>}
                </Row>
              )}
            </Card>
          </Section>
        )}

        {isLoggedIn && (
          <Section
            title="Connected apps"
            description="Agents you approved in the browser. Disconnecting one signs it out at once."
          >
            <Card>
              {appsError ? (
                <Row
                  label={appsError}
                  control={<button type="button" className="settings-btn" onClick={() => void loadApps()}>Retry</button>}
                />
              ) : apps === null ? (
                <Row label="Loading…" />
              ) : apps.length === 0 ? (
                <EmptyRow label="No connected apps yet" help="Once you approve an agent, it is listed here." />
              ) : (
                apps.map((a) => (
                  <Row
                    key={a.id}
                    label={a.client_name}
                    help={`Connected ${new Date(a.created_at).toLocaleDateString()} · last active ${timeAgo(a.last_used_at)}`}
                    control={pendingRevokeId === a.id ? (
                      <span className="setup-actions">
                        <button type="button" className="settings-btn" onClick={() => setPendingRevokeId(null)}>Cancel</button>
                        <button type="button" className="settings-btn settings-btn--danger" onClick={() => revokeApp(a.id)}>Disconnect</button>
                      </span>
                    ) : (
                      <button type="button" className="settings-btn" onClick={() => setPendingRevokeId(a.id)}>Disconnect</button>
                    )}
                  />
                ))
              )}
            </Card>
          </Section>
        )}

        <Section title="Connection" description="What any MCP client needs.">
          <Card>
            <Row label="Server URL" control={<span className="setup-value"><code>{serverUrl}</code>{copyValue(serverUrl, "server URL")}</span>} />
            <Row label="Transport" control={<span className="setup-value"><code>http</code></span>} />
            <Row label="Sign-in" control={<span className="setup-value">OAuth, or <code>Authorization: Bearer &lt;token&gt;</code></span>} />
          </Card>
        </Section>

        <Section title="Tools">
          <Card>
            <Row label={`${TOOLS.length} tools`} help="What your agent can use once it is connected.">
              <Disclosure summary="List the tools">
                <ul className="setup-tools">
                  {TOOLS.map((t) => (
                    <li key={t.name} className="setup-tool">
                      <code className="setup-tool__name">{t.name}</code>
                      <span className="setup-tool__summary">{t.summary}</span>
                    </li>
                  ))}
                </ul>
              </Disclosure>
            </Row>
          </Card>
        </Section>
      </div>
    );
  }

  return (
    <div className={`mcp-page${embedded ? "" : " page-enter"}`}>
      {/* ── Hero ──────────────────────────────────────────────── */}
      <section className="mcp-hero">
        <h1 className="mcp-headline">MCP server</h1>
        <p className="mcp-subtitle">
          Connect Claude Code, Codex, Cursor or any MCP client to your
          library. It can search and file your papers, add new ones and write
          answers that cite them.
        </p>
      </section>

      {/* ── Step 1: Connect ──────────────────────────────────── */}
      <section className="mcp-step">
        <h2>
          <span className="mcp-step-number">1</span>
          Add the server to your agent
        </h2>
        <p className="mcp-step-desc">
          Pick the client you use and paste in what it expects. A client not
          listed here connects to <code>{serverUrl}</code> over HTTP.
        </p>
        <div className="mcp-auth-mode">{authToggle}</div>
        {!signIn && (
          <>
            <p className="mcp-step-desc">
              For an agent that cannot sign in by itself: the token gives it
              the same access to your library as this browser, for {TOKEN_DAYS} days.
              Treat it like a password.
            </p>
            {tokenControl}
          </>
        )}
        {commandBlock}
      </section>

      {/* ── Step 2: Approve ───────────────────────────────────── */}
      <section className="mcp-step">
        <h2>
          <span className="mcp-step-number">2</span>
          {signIn ? "Approve it in your browser" : "Connected apps"}
        </h2>
        <p className="mcp-step-desc">
          {signIn
            ? "The first time your agent connects, it opens this site and asks for access. Approve it, and it keeps itself signed in from then on. Disconnect it here at any time."
            : "Agents you approved in the browser are listed here; a pasted token is not."}
        </p>
        {appsBlock}
      </section>

      {/* ── Step 3: Available tools ───────────────────────────── */}
      <section className="mcp-step">
        <h2>
          <span className="mcp-step-number">3</span>
          What your agent can do
        </h2>
        <div className="mcp-tools-grid">
          <div className="mcp-tool-card">
            <div className="mcp-tool-header">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="var(--accent)" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <circle cx="11" cy="11" r="8" />
                <line x1="21" y1="21" x2="16.65" y2="16.65" />
              </svg>
              <h3>Search your documents</h3>
            </div>
            <p>Ask a question in plain language and get back the most relevant passages from your library, with exact page numbers and sources.</p>
          </div>

          <div className="mcp-tool-card">
            <div className="mcp-tool-header">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="var(--accent)" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
                <polyline points="14 2 14 8 20 8" />
                <line x1="16" y1="13" x2="8" y2="13" />
                <line x1="16" y1="17" x2="8" y2="17" />
              </svg>
              <h3>Browse the library</h3>
            </div>
            <p>List the papers in your library with their titles, authors and page counts, so the agent knows what is there before it searches.</p>
          </div>

          <div className="mcp-tool-card">
            <div className="mcp-tool-header">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="var(--accent)" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                <polyline points="17 8 12 3 7 8" />
                <line x1="12" y1="3" x2="12" y2="15" />
              </svg>
              <h3>Add new papers</h3>
            </div>
            <p>Give it a link to a PDF and it adds the paper to your library, with title, authors and other metadata filled in.</p>
          </div>

          <div className="mcp-tool-card">
            <div className="mcp-tool-header">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="var(--accent)" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <path d="M12 20h9" />
                <path d="M16.5 3.5a2.121 2.121 0 0 1 3 3L7 19l-4 1 1-4L16.5 3.5z" />
              </svg>
              <h3>Write cited answers</h3>
            </div>
            <p>After researching your question, the agent produces a shareable answer page with inline citations linking back to the original sources.</p>
          </div>

          <div className="mcp-tool-card">
            <div className="mcp-tool-header">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="var(--accent)" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
              </svg>
              <h3>Organize the library</h3>
            </div>
            <p>Ask it to tidy up: it can create collections and sub-collections, rename and re-nest them, move papers between them, fix a wrong title or year, and put duplicates in the trash, where you can still get them back.</p>
          </div>

          <div className="mcp-tool-card">
            <div className="mcp-tool-header">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="var(--accent)" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <circle cx="12" cy="12" r="10" />
                <path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z" />
                <line x1="2" y1="12" x2="22" y2="12" />
              </svg>
              <h3>Discover related work</h3>
            </div>
            <p>Lists papers your library cites often but does not contain yet, with Google Scholar links the agent can use to fetch and add them.</p>
          </div>
        </div>
      </section>
    </div>
  );
}
