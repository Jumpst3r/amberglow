/* Install-to-home-screen state.
 *
 * Chromium fires `beforeinstallprompt` once, early, often before React has
 * mounted, so the listener is attached at module load (imported from main.tsx)
 * and the event is held here until a component asks for it. Safari has no such
 * event: iOS only offers Share → Add to Home Screen, so there the banner shows
 * instructions instead of a button.
 */

interface BeforeInstallPromptEvent extends Event {
  prompt: () => Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
}

export type InstallMode = "prompt" | "ios" | "none";

const DISMISS_KEY = "install-banner-dismissed";
/** A reader who closed the banner is not asked again for this long. */
export const DISMISS_MS = 30 * 24 * 60 * 60 * 1000;

let deferred: BeforeInstallPromptEvent | null = null;
let installed = false;
const listeners = new Set<() => void>();
const emit = () => listeners.forEach((l) => l());

export function isStandalone(): boolean {
  if (typeof window === "undefined") return false;
  const nav = navigator as Navigator & { standalone?: boolean };
  return (
    nav.standalone === true ||
    (typeof window.matchMedia === "function" && window.matchMedia("(display-mode: standalone)").matches)
  );
}

/** iPhone/iPad Safari (iPadOS reports as a Mac with a touch screen). Other iOS
 *  browsers are excluded: before iOS 16.4 they could not add to the home screen. */
export function isIosSafari(ua = navigator.userAgent, maxTouchPoints = navigator.maxTouchPoints): boolean {
  const ios = /iPad|iPhone|iPod/.test(ua) || (/Macintosh/.test(ua) && maxTouchPoints > 1);
  return ios && /Safari/.test(ua) && !/CriOS|FxiOS|EdgiOS|OPiOS|GSA/.test(ua);
}

export function installMode(): InstallMode {
  if (installed || isStandalone()) return "none";
  if (deferred) return "prompt";
  return isIosSafari() ? "ios" : "none";
}

export function startInstallCapture(): void {
  if (typeof window === "undefined") return;
  window.addEventListener("beforeinstallprompt", (e) => {
    e.preventDefault();
    deferred = e as BeforeInstallPromptEvent;
    emit();
  });
  window.addEventListener("appinstalled", () => {
    installed = true;
    deferred = null;
    emit();
  });
}

export function subscribeInstall(fn: () => void): () => void {
  listeners.add(fn);
  return () => { listeners.delete(fn); };
}

/** Opens the browser's own install dialog. Resolves to whether they accepted. */
export async function promptInstall(): Promise<boolean> {
  if (!deferred) return false;
  const ev = deferred;
  // The event can be used once; a declined prompt fires it again later.
  deferred = null;
  emit();
  await ev.prompt();
  const { outcome } = await ev.userChoice;
  return outcome === "accepted";
}

export function installDismissed(now = Date.now()): boolean {
  try {
    const at = Number(localStorage.getItem(DISMISS_KEY));
    return at > 0 && now - at < DISMISS_MS;
  } catch {
    return false;
  }
}

export function rememberInstallDismissed(now = Date.now()): void {
  try { localStorage.setItem(DISMISS_KEY, String(now)); } catch { /* private mode */ }
}
