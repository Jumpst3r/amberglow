import McpServer from "../McpServer";

/** The MCP server setup page, embedded as a settings section (/mcp is its own route too). */
export default function McpTab() {
  return (
    <div className="settings-stack">
      <McpServer isLoggedIn embedded />
    </div>
  );
}
