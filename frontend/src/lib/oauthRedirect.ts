/** Schemes the consent page never sends the browser to, whatever the server
 *  says: they would run in this page or read from this site. The server
 *  refuses them when an app registers (backend/mcpauth); this is the second
 *  check. */
const BLOCKED_PROTOCOLS = new Set(["javascript:", "data:", "vbscript:", "file:", "blob:", "about:", "filesystem:"]);

/** The redirect URL if it is safe to send the browser to, else null. */
export function safeExternalRedirect(raw: string): string | null {
  try {
    const u = new URL(raw);
    return BLOCKED_PROTOCOLS.has(u.protocol) ? null : u.toString();
  } catch {
    return null;
  }
}

/** Hands the browser to the agent's redirect URI. */
export function leaveFor(url: string): void {
  window.location.assign(url);
}
