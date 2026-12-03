import ExtensionPage from "../ExtensionPage";

/** The browser extension setup page, embedded as a settings section. */
export default function ExtensionTab() {
  return (
    <div className="settings-stack">
      <ExtensionPage isLoggedIn embedded />
    </div>
  );
}
