/**
 * Shared PDF reading display preferences.
 *
 * Keep this small wrapper around uiPrefs rather than letting every PDF surface
 * read localStorage independently. `writeSyncedPref` notifies other mounted
 * viewers in this tab immediately, and mirrors the setting to the account for
 * the next device/session.
 */
import { onSyncedPref, readSyncedPref, writeSyncedPref } from "./uiPrefs";

export type PdfReadingTheme = "light" | "sepia" | "night";

const KEY = "pdf-reading-theme";

export function readPdfReadingTheme(): PdfReadingTheme {
  const value = readSyncedPref(KEY);
  // "default" was the old persisted spelling for Light. Keep that explicit
  // legacy choice intact. With no explicit choice, the page follows the app
  // theme: white in light mode, the warmer sepia page in dark mode.
  if (value === "default" || value === "light") return "light";
  if (value === "night" || value === "sepia") return value;
  return appIsDark() ? "sepia" : "light";
}

function appIsDark(): boolean {
  return typeof document !== "undefined" && document.documentElement.classList.contains("theme-dark");
}

export function writePdfReadingTheme(theme: PdfReadingTheme): void {
  writeSyncedPref(KEY, theme);
}

export function onPdfReadingThemeChange(listener: (theme: PdfReadingTheme) => void): () => void {
  const off = onSyncedPref(KEY, () => listener(readPdfReadingTheme()));
  // The unset default depends on the app theme, so re-resolve when it toggles.
  let observer: MutationObserver | null = null;
  if (typeof MutationObserver !== "undefined" && typeof document !== "undefined") {
    observer = new MutationObserver(() => listener(readPdfReadingTheme()));
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
  }
  return () => {
    off();
    observer?.disconnect();
  };
}
