/** Setup snippets for the MCP clients people actually connect this library to.
 *
 *  The server is one thing (Streamable HTTP at /mcp), but every harness spells
 *  it out differently. Getting that wrong is a silent failure: the client
 *  starts, lists no tools, and says nothing about why. So each client gets the
 *  exact text to paste, built from the running server's own URL.
 *
 *  Two ways in. The default: the client signs in by itself through OAuth (the
 *  server's 401 points it at the sign-in, the person approves it once in the
 *  browser, and it renews its access from then on), so the snippet is just
 *  the URL. The fallback, for a client that cannot do that: a token generated
 *  on this page and pasted into an `Authorization: Bearer` header, which runs
 *  out after seven days.
 */

/** Stands in for the token before one has been generated, so the snippet is
 *  still copyable and obviously incomplete. */
export const TOKEN_PLACEHOLDER = "<your-token>";

interface McpClient {
  /** Stable id, used as the tab key. */
  id: string;
  /** The client's own name for itself. */
  name: string;
  /** Where the snippet goes: a shell, or the file to paste it into. */
  target: string;
  /** Syntax of the snippet, for the code block's label. */
  language: "shell" | "json" | "toml";
  /** The one thing the token snippet cannot say for itself. */
  note?: string;
  /** Builds the snippet for this server and token. */
  snippet(serverUrl: string, token: string): string;
  /** Where the sign-in snippet goes, when not where the token one does. */
  signInTarget?: string;
  /** How the client asks the person to approve it, after the snippet. */
  signInNote: string;
  /** Builds the snippet for a client that signs in by itself. */
  signIn(serverUrl: string): string;
}

/** The bridge for clients that speak stdio only. mcp-remote is run through
 *  npx, so there is nothing to install first.
 *
 *  The header is passed without a space after the colon, and the "Bearer "
 *  prefix lives in the environment instead: several clients fail to escape
 *  spaces inside `args` when they invoke npx, which mangles the header. Going
 *  through the environment also keeps the token out of the process list. */
function stdioBridge(serverUrl: string, token?: string): string {
  if (token === undefined) {
    // mcp-remote signs in by itself: it opens the browser to approve the
    // connection and keeps the tokens it gets.
    return JSON.stringify({ mcpServers: { "amberglow": { command: "npx", args: ["-y", "mcp-remote", serverUrl] } } }, null, 2);
  }
  const config = {
    mcpServers: {
      "amberglow": {
        command: "npx",
        args: ["-y", "mcp-remote", serverUrl, "--header", "Authorization:${AUTH_HEADER}"],
        env: { AUTH_HEADER: `Bearer ${token}` },
      },
    },
  };
  return JSON.stringify(config, null, 2);
}

export const MCP_CLIENTS: McpClient[] = [
  {
    id: "claude-code",
    name: "Claude Code",
    target: "Terminal",
    language: "shell",
    note: "Run it in the project you want the library available in, or add --scope user to have it everywhere.",
    snippet: (serverUrl, token) =>
      `claude mcp add --transport http amberglow ${serverUrl} \\\n  --header "Authorization: Bearer ${token}"`,
    signInNote: "Then run /mcp in Claude Code, pick amberglow and choose Authenticate: your browser opens to approve it. Add --scope user to have it in every project.",
    signIn: (serverUrl) => `claude mcp add --transport http amberglow ${serverUrl}`,
  },
  {
    id: "claude-desktop",
    name: "Claude Desktop",
    target: "claude_desktop_config.json",
    language: "json",
    note: "Claude Desktop runs MCP servers as local processes, so it reaches this one through the mcp-remote bridge. Restart the app after saving.",
    snippet: (serverUrl, token) => stdioBridge(serverUrl, token),
    signInNote: "Restart Claude Desktop after saving. The first time it starts the server, mcp-remote opens your browser to approve it.",
    signIn: (serverUrl) => stdioBridge(serverUrl),
  },
  {
    id: "codex",
    name: "Codex CLI",
    target: "~/.codex/config.toml",
    language: "toml",
    note: "Codex reads the token from the environment at connect time, so export AMBERGLOW_TOKEN in your shell profile as well.",
    snippet: (serverUrl, token) =>
      `[mcp_servers.amberglow]\nurl = "${serverUrl}"\nbearer_token_env_var = "AMBERGLOW_TOKEN"\n\n# and in your shell:\n# export AMBERGLOW_TOKEN="${token}"`,
    signInTarget: "Terminal",
    signInNote: "The login command opens your browser to approve Codex.",
    signIn: (serverUrl) => `codex mcp add amberglow --url ${serverUrl}\ncodex mcp login amberglow`,
  },
  {
    id: "cursor",
    name: "Cursor",
    target: "~/.cursor/mcp.json  (or .cursor/mcp.json in a project)",
    language: "json",
    snippet: (serverUrl, token) =>
      JSON.stringify(
        {
          mcpServers: {
            "amberglow": {
              url: serverUrl,
              headers: { Authorization: `Bearer ${token}` },
            },
          },
        },
        null,
        2,
      ),
    signInNote: "Cursor asks you to sign in to the server the first time it connects; approve it in the browser.",
    signIn: (serverUrl) => JSON.stringify({ mcpServers: { "amberglow": { url: serverUrl } } }, null, 2),
  },
  {
    id: "vscode",
    name: "VS Code",
    target: ".vscode/mcp.json",
    language: "json",
    note: "For GitHub Copilot's agent mode. Note the root key is \"servers\", not \"mcpServers\".",
    snippet: (serverUrl, token) =>
      JSON.stringify(
        {
          servers: {
            "amberglow": {
              type: "http",
              url: serverUrl,
              headers: { Authorization: `Bearer ${token}` },
            },
          },
        },
        null,
        2,
      ),
    signInNote: "For GitHub Copilot's agent mode. VS Code asks you to sign in the first time it starts the server; approve it in the browser.",
    signIn: (serverUrl) => JSON.stringify({ servers: { "amberglow": { type: "http", url: serverUrl } } }, null, 2),
  },
  {
    id: "gemini-cli",
    name: "Gemini CLI",
    target: "~/.gemini/settings.json",
    language: "json",
    note: "httpUrl is what selects the Streamable HTTP transport; url would be read as SSE.",
    snippet: (serverUrl, token) =>
      JSON.stringify(
        {
          mcpServers: {
            "amberglow": {
              httpUrl: serverUrl,
              headers: { Authorization: `Bearer ${token}` },
            },
          },
        },
        null,
        2,
      ),
    signInNote: "httpUrl is what selects the Streamable HTTP transport. Gemini CLI opens your browser to approve it when it first connects; if it doesn't, run /mcp auth amberglow.",
    signIn: (serverUrl) => JSON.stringify({ mcpServers: { "amberglow": { httpUrl: serverUrl } } }, null, 2),
  },
  {
    id: "other",
    name: "Anything else",
    target: "Your client's MCP config",
    language: "json",
    note: "Any MCP client can reach the server: transport Streamable HTTP, the URL above, and an Authorization: Bearer header. If yours only speaks stdio, run it through the mcp-remote bridge shown here.",
    snippet: (serverUrl, token) =>
      `// Streamable HTTP, if your client supports it:\n${JSON.stringify(
        {
          url: serverUrl,
          headers: { Authorization: `Bearer ${token}` },
        },
        null,
        2,
      )}\n\n// stdio only:\n${stdioBridge(serverUrl, token)}`,
    signInNote: "A client that supports MCP's OAuth sign-in finds it by itself: give it the URL, and approve it in the browser when it asks. If yours only speaks stdio, mcp-remote signs in for it.",
    signIn: (serverUrl) =>
      `// Streamable HTTP, if your client supports it:\n${JSON.stringify({ url: serverUrl }, null, 2)}\n\n// stdio only:\n${stdioBridge(serverUrl)}`,
  },
];
