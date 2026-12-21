import { useCallback, useEffect, useState } from "react";
import { onSyncedPref, readSyncedPref, writeSyncedPref } from "../lib/uiPrefs";

// The user's stored preference. With none stored, signed-in readers begin in
// dark mode and a signed-out visitor follows the OS (public/theme-init.js
// resolves the same way before first paint); "system" follows the OS while
// the app is open.
export type ThemePref = "light" | "dark" | "system";

const DARK_QUERY = "(prefers-color-scheme: dark)";

function prefersDark(): boolean {
  return typeof window !== "undefined"
    && typeof window.matchMedia === "function"
    && window.matchMedia(DARK_QUERY).matches;
}

function asThemePref(stored: string | null): ThemePref | null {
  // "light"/"dark" were the only values written before the system option
  // existed, so an explicit choice made then is still honoured.
  if (stored === "dark" || stored === "light" || stored === "system") return stored;
  return null;
}

/** Signed in, by the server's readable cookie (see public/theme-init.js). */
function signedIn(): boolean {
  return typeof document !== "undefined" && /(?:^|;\s*)signed_in=1(?:;|$)/.test(document.cookie);
}

/** The theme of someone who has not chosen one: the app's dark for a reader,
 *  the OS's for a visitor meeting the public pages. Never stored, so a
 *  visitor's first look at the sign-in page does not decide their theme. */
function defaultPref(): ThemePref {
  return signedIn() ? "dark" : "system";
}

function getStoredPref(): ThemePref {
  // Private mode / blocked site data reads as null, and falls through to the
  // default rather than to whatever was last applied.
  return asThemePref(readSyncedPref("theme")) ?? defaultPref();
}

/**
 * The reader's theme preference, applied to the document and kept in step
 * with the account and with every other control that sets it.
 *
 * Shared by the sidebar's cycling button and the three-way choice in
 * Settings, so both are the same preference rather than two that agree.
 */
export function useThemePref(): [ThemePref, (next: ThemePref) => void] {
  const [pref, setPref] = useState<ThemePref>(getStoredPref);

  // Apply the resolved theme, and keep tracking the OS while on "system".
  useEffect(() => {
    const root = document.documentElement;
    const apply = () => {
      const dark = pref === "dark" || (pref === "system" && prefersDark());
      root.classList.toggle("theme-dark", dark);
    };
    apply();

    if (pref !== "system" || typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia(DARK_QUERY);
    mq.addEventListener("change", apply);
    return () => mq.removeEventListener("change", apply);
  }, [pref]);

  // The account's theme lands once the session is known, which on a second
  // machine is a different theme from the one this browser defaulted to.
  useEffect(() => onSyncedPref("theme", (value) => {
    setPref(asThemePref(value) ?? defaultPref());
  }), []);

  const choose = useCallback((next: ThemePref) => {
    const root = document.documentElement;
    root.classList.add("theme-transitioning");
    setPref(next);
    // Only a choice is saved, to the account as well as this browser, so the
    // reader does not arrive on their laptop in a theme they turned off on
    // their desktop.
    writeSyncedPref("theme", next);
    // Remove after transitions complete (must outlast the 0.18s cross-fade)
    setTimeout(() => root.classList.remove("theme-transitioning"), 220);
  }, []);

  return [pref, choose];
}
