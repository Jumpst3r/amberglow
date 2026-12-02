import McpServer from "../McpServer";

/**
 * The MCP server, as its own settings section.
 *
 * It shared a "Connected apps" tab with the browser extension, which put two
 * unrelated setup flows under one heading that named neither. The page renders
 * embedded already — this is composition, not a rewrite, and /mcp still works
 * as its own route.
 */
export default function McpTab() {
  return (
    <div className="settings-stack">
      <McpServer isLoggedIn embedded />
    </div>
  );
}
