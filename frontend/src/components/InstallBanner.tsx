import { useEffect, useState, useSyncExternalStore } from "react";
import {
  installDismissed, installMode, promptInstall, rememberInstallDismissed, subscribeInstall,
} from "../lib/pwaInstall";
import { hosted } from "../ext";

/** Wait this long after the app is on screen before asking: the reader should
 *  see their library first. */
const SHOW_DELAY_MS = 6000;

/**
 * "Install the app" strip, shown once a reader is signed in and in the app.
 *
 * It borrows the cookie banner's chrome (same dock, same phone-layout hiding).
 * When a deployment renders its own banner beside the app (hosted.Chrome, a
 * cookie notice that fires "cookie-consent" when settled), it waits for that
 * one to be dismissed so the two never stack. Chromium
 * gets a button that opens the browser's install dialog; iOS Safari has no
 * such API, so it gets the Share → Add to Home Screen steps.
 */
export default function InstallBanner({ enabled }: { enabled: boolean }) {
  const mode = useSyncExternalStore(subscribeInstall, installMode, () => "none" as const);
  const [cookiesSettled, setCookiesSettled] = useState(
    () => {
      if (!hosted.Chrome) return true;
      try { return !!localStorage.getItem("cookie-consent"); } catch { return true; }
    },
  );
  const [ready, setReady] = useState(false);
  const [dismissed, setDismissed] = useState(installDismissed);

  useEffect(() => {
    const onConsent = () => setCookiesSettled(true);
    window.addEventListener("cookie-consent", onConsent);
    return () => window.removeEventListener("cookie-consent", onConsent);
  }, []);

  const eligible = enabled && cookiesSettled && !dismissed && mode !== "none";
  useEffect(() => {
    if (!eligible) { setReady(false); return; }
    const t = setTimeout(() => setReady(true), SHOW_DELAY_MS);
    return () => clearTimeout(t);
  }, [eligible]);

  if (!eligible || !ready) return null;

  const dismiss = () => {
    rememberInstallDismissed();
    setDismissed(true);
  };
  const install = async () => {
    const accepted = await promptInstall();
    // Declined: don't re-ask for a month. Accepted: `appinstalled` hides it.
    if (!accepted) dismiss();
  };

  return (
    <div className="cookie-banner install-banner" role="region" aria-label="Install app">
      <svg className="cookie-banner-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M12 3v12" />
        <path d="m7 10 5 5 5-5" />
        <path d="M5 21h14" />
      </svg>
      <p className="cookie-banner-text">
        {mode === "ios" ? (
          <>Install Amberglow: tap <strong>Share</strong>, then <strong>Add to Home Screen</strong>.</>
        ) : (
          <>Install Amberglow for quick access from your home screen or dock.</>
        )}
      </p>
      {mode === "prompt" && (
        <button className="cookie-banner-accept" onClick={() => void install()}>Install</button>
      )}
      <button className="install-banner__close" onClick={dismiss} aria-label="Dismiss install prompt">
        <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
          <path d="M6 6l12 12M18 6 6 18" />
        </svg>
      </button>
    </div>
  );
}
