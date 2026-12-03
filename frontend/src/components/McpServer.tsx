import { useState } from "react";
// Settings styles ride with the pages that use them (see styles/README.md).
import "../styles/23-settings.css";
import { authFetch } from "../lib/authFetch";
import { useIsPhone } from "../hooks/useMediaQuery";
import { MCP_CLIENTS, TOKEN_PLACEHOLDER } from "../lib/mcpClients";
import { Card, Row, Section, Status } from "./settings/ui";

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
  { name: "query_rag", summary: "Semantic search over indexed text; returns source chunks, not an answer." },
  { name: "present_answer", summary: "Publish a synthesised answer as a citable page, after checking every citation." },
  { name: "find_related_work", summary: "Most-cited papers your library references but does not hold." },
  { name: "upload_document", summary: "Index a PDF sent as base64 bytes; returns a job id." },
  { name: "get_job_status", summary: "Follow an ingestion job until its paper is searchable." },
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

export default function McpServer({ isLoggedIn, embedded = false }: McpServerProps) {
  const isPhone = useIsPhone();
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
  const snippet = selected.snippet(serverUrl, token ?? TOKEN_PLACEHOLDER);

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
          <span>{selected.target}</span>
          <button className="mcp-copy-btn" onClick={() => copyToClipboard(snippet)}>
            <CopyIcon />
            Copy
          </button>
        </div>
        <pre><code>{snippet}</code></pre>
      </div>
      {selected.note && <p className="mcp-client-note">{selected.note}</p>}
    </div>
  );

  /* Inside the overlay this is a settings panel, not a page: labelled
     sections and the controls themselves, no hero and no pitch. Someone who
     opened it came to fetch a token and a command. It is drawn with the same
     parts as every other settings tab — a section heading, then a card with
     the controls on it — so it reads as one of them. */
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
        <Section title="Authentication token" description="Same access to your library as this browser. Treat it like a password.">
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
                help={token ? "Copy it into your agent's configuration below." : "Generates a token tied to your account."}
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

        <Section title="Connection" description="Any MCP client connects with these three values.">
          <Card>
            <Row label="Server URL" control={<span className="setup-value"><code>{serverUrl}</code>{copyValue(serverUrl, "server URL")}</span>} />
            <Row label="Transport" control={<span className="setup-value"><code>http</code></span>} />
            <Row label="Auth header" control={<span className="setup-value"><code>Authorization: Bearer &lt;token&gt;</code></span>} />
          </Card>
        </Section>

        <Section title="Connect your agent" description="Pick your agent and paste what it expects.">
          <Card padded>{commandBlock}</Card>
        </Section>

        <Section title="Tools">
          <Card padded>
            <details className="setup-tools-disclosure">
              <summary className="settings-row__label">{TOOLS.length} tools exposed to your agent</summary>
              <ul className="setup-tools">
                {TOOLS.map((t) => (
                  <li key={t.name} className="setup-tool">
                    <code className="setup-tool__name">{t.name}</code>
                    <span className="setup-tool__summary">{t.summary}</span>
                  </li>
                ))}
              </ul>
            </details>
          </Card>
        </Section>
      </div>
    );
  }

  return (
    <div className={`mcp-page${embedded ? "" : " page-enter"}`}>
      {/* ── Hero ──────────────────────────────────────────────── */}
      <section className="mcp-hero">
        <p className="mcp-greeting">MCP server</p>
        <h1 className="mcp-headline">
          Your library, inside <span className="mcp-headline-accent">your agent</span>
        </h1>
        <p className="mcp-subtitle">
          Connect Claude Code, Codex, Cursor or any MCP client to your
          library. It can search and file your papers, add new ones and write
          answers that cite them, without leaving your terminal.
        </p>
      </section>

      {/* ── Step 1: Get token ─────────────────────────────────── */}
      <section className="mcp-step">
        <h2>
          <span className="mcp-step-number">1</span>
          Get an authentication token
        </h2>
        <p className="mcp-step-desc">
          Generate a personal token so your AI agent can access your library
          securely.
        </p>
        {tokenControl}
      </section>

      {/* ── Step 2: Connect ───────────────────────────────────── */}
      <section className="mcp-step">
        <h2>
          <span className="mcp-step-number">2</span>
          Connect your agent
        </h2>
        <p className="mcp-step-desc">
          Pick the harness you use and paste in what it expects. Underneath,
          they all do the same thing: talk Streamable HTTP to{" "}
          <code>{serverUrl}</code> with your token in an{" "}
          <code>Authorization: Bearer</code> header, so any MCP client not
          listed here connects on those three facts alone.
        </p>
        {commandBlock}
      </section>

      {/* ── Step 3: Available tools ───────────────────────────── */}
      <section className="mcp-step">
        <h2>
          <span className="mcp-step-number">3</span>
          What your agent can do
        </h2>
        <p className="mcp-step-desc">
          Once connected, your AI agent gains these capabilities:
        </p>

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
            <p>Give it a link to a PDF and it downloads, reads and indexes the document. Title, authors and other metadata are filled in for you.</p>
          </div>

          <div className="mcp-tool-card">
            <div className="mcp-tool-header">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="var(--accent)" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <path d="M12 20h9" />
                <path d="M16.5 3.5a2.121 2.121 0 0 1 3 3L7 19l-4 1 1-4L16.5 3.5z" />
              </svg>
              <h3>Write cited answers</h3>
            </div>
            <p>After researching your question, the agent produces a polished, shareable answer page with inline citations linking back to the original sources.</p>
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
