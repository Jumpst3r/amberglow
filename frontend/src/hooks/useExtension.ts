import { useEffect, useState } from "react";
import { authFetch } from "../lib/authFetch";
import { afterBoot } from "../lib/afterBoot";

/**
 * Whether the reader has connected the Amberglow browser extension.
 *
 * The extension has no channel to the web app: it saves only what the reader
 * clicks on in their browser, and the app never asks it to fetch anything.
 * So "connected" is read from the account instead of the page: a browser the
 * extension signed in from, or an unexpired setup key from an earlier version
 * that has been used at least once. It drives the "add the browser extension"
 * hints and nothing else.
 */
interface ExtensionState {
  detected: boolean;
}

interface KeyRow {
  scopes?: string[];
  expires_at?: string;
  last_used_at?: string | null;
}

// One lookup per page load, shared by every component that asks.
let connected: Promise<boolean> | null = null;

/** A browser the extension signed in from: it renews itself while in use. */
function signedIn(): Promise<boolean> {
  return authFetch("/api/oauth/apps?scope=extension", { credentials: "include" })
    .then((res) => (res.ok ? res.json() : { apps: [] }))
    .then((data: { apps?: unknown }) => Array.isArray(data.apps) && data.apps.length > 0);
}

/** A setup key pasted into an earlier version, used and still live. */
function hasLiveKey(): Promise<boolean> {
  return authFetch("/api/user/extension-tokens", { credentials: "include" })
    .then((res) => (res.ok ? res.json() : []))
    .then((rows: unknown) => Array.isArray(rows) && (rows as KeyRow[]).some((row) =>
      // Keys for the Word add-in share the table.
      !row.scopes?.includes("citations:read") &&
      !!row.last_used_at &&
      (!row.expires_at || new Date(row.expires_at).getTime() > Date.now())));
}

function lookupConnected(): Promise<boolean> {
  connected ??= Promise.all([signedIn(), hasLiveKey()])
    .then(([a, b]) => a || b)
    .catch(() => {
      connected = null; // try again on the next mount
      return false;
    });
  return connected;
}

export function useExtension(): ExtensionState {
  const [detected, setDetected] = useState(false);
  useEffect(() => {
    let live = true;
    // Only changes a hint on screen; looked up after the library has loaded.
    const cancel = afterBoot(() => {
      lookupConnected().then((value) => { if (live) setDetected(value); });
    });
    return () => { live = false; cancel(); };
  }, []);
  return { detected };
}
