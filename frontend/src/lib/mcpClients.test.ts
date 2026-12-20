import { describe, it, expect } from "vitest";
import { MCP_CLIENTS, TOKEN_PLACEHOLDER } from "./mcpClients";

// A setup snippet is copied and pasted unread. One that is malformed, points
// at the wrong host, or quietly drops the token fails at the far end of
// someone else's terminal, where this project never hears about it.

const SERVER = "https://papers.example.com/mcp";
const TOKEN = "tok_abc123";

describe("MCP client snippets", () => {
  it("names this server and carries the token", () => {
    for (const client of MCP_CLIENTS) {
      const snippet = client.snippet(SERVER, TOKEN);
      expect(snippet, client.name).toContain(SERVER);
      expect(snippet, client.name).toContain(TOKEN);
    }
  });

  it("says where it goes", () => {
    for (const client of MCP_CLIENTS) {
      expect(client.target, client.name).not.toBe("");
    }
  });

  it("stays copyable before a token exists", () => {
    for (const client of MCP_CLIENTS) {
      expect(client.snippet(SERVER, TOKEN_PLACEHOLDER), client.name).toContain(TOKEN_PLACEHOLDER);
    }
  });

  it("emits JSON that parses", () => {
    // The catch-all tab shows two alternatives with comments between them, so
    // it is a document about JSON rather than a JSON document.
    for (const client of MCP_CLIENTS.filter((c) => c.language === "json" && c.id !== "other")) {
      expect(() => JSON.parse(client.snippet(SERVER, TOKEN)), client.name).not.toThrow();
    }
  });

  it("hands the token over as a bearer credential", () => {
    for (const client of MCP_CLIENTS) {
      const snippet = client.snippet(SERVER, TOKEN);
      const sendsHeader =
        snippet.toLowerCase().includes("authorization") && snippet.includes(`Bearer ${TOKEN}`);
      // Codex is the exception: it takes the raw token out of a named
      // environment variable and writes the Authorization header itself, so
      // the snippet has to name the same variable it tells you to export.
      const envVar = /bearer_token_env_var = "(\w+)"/.exec(snippet);
      const delegates = envVar !== null && snippet.includes(`export ${envVar[1]}="${TOKEN}"`);
      expect(sendsHeader || delegates, client.name).toBe(true);
    }
  });

  it("keeps spaces out of the bridge's npx arguments", () => {
    // Several clients fail to escape spaces inside args when they invoke npx,
    // which mangles the header — the value has to reach it through the
    // environment instead.
    for (const client of MCP_CLIENTS) {
      const snippet = client.snippet(SERVER, TOKEN);
      if (!snippet.includes("mcp-remote")) continue;
      expect(snippet, client.name).toContain("Authorization:${AUTH_HEADER}");
      expect(snippet, client.name).not.toContain('"Authorization: Bearer');
    }
  });

  it("has a unique id per client", () => {
    const ids = MCP_CLIENTS.map((c) => c.id);
    expect(new Set(ids).size).toBe(ids.length);
  });
});

describe("MCP client sign-in snippets", () => {
  it("name this server and carry no credential", () => {
    // The client signs in by itself: anything token-like in the snippet
    // would be a leftover that points the client at the wrong way in.
    for (const client of MCP_CLIENTS) {
      const snippet = client.signIn(SERVER);
      expect(snippet, client.name).toContain(SERVER);
      expect(snippet.toLowerCase(), client.name).not.toContain("authorization");
      expect(snippet, client.name).not.toContain("Bearer");
      expect(snippet, client.name).not.toContain(TOKEN_PLACEHOLDER);
    }
  });

  it("say how the person approves the client", () => {
    for (const client of MCP_CLIENTS) {
      expect(client.signInNote, client.name).not.toBe("");
    }
  });

  it("emit JSON that parses", () => {
    for (const client of MCP_CLIENTS.filter((c) => c.language === "json" && c.id !== "other")) {
      expect(() => JSON.parse(client.signIn(SERVER)), client.name).not.toThrow();
    }
  });
});
