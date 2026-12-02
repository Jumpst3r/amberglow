import ExtensionPage from "../ExtensionPage";

/**
 * The browser extension, as its own settings section. See McpTab — the two
 * were one tab, and neither was findable under the name it shared.
 */
export default function ExtensionTab() {
  return (
    <div className="settings-stack">
      <ExtensionPage isLoggedIn embedded />
    </div>
  );
}
