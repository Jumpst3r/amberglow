import { useEffect, useState } from "react";
import { authFetch } from "../lib/authFetch";
import { afterBoot } from "../lib/afterBoot";

/**
 * Whether the reader has connected the Amberglow browser extension.
 *
 * The extension has no channel to the web app: it saves only what the reader
 * clicks on in their browser, and the app never asks it to fetch anything.
 * So "connected" is read from the account instead of the page: an unexpired
 * extension key that has been used at least once. It drives the "add the
 * browser extension" hints and nothing else.
 */
export interface ExtensionState {
  detected: boolean;
}

interface KeyRow {
  scopes?: string[];
  expires_at?: string;
  last_used_at?: string | null;
}

// One lookup per page load, shared by every component that asks.
let connected: Promise<boolean> | null = null;

function lookupConnected(): Promise<boolean> {
  connected ??= authFetch("/api/user/extension-tokens", { credentials: "include" })
    .then((res) => (res.ok ? res.json() : []))
    .then((rows: unknown) => Array.isArray(rows) && (rows as KeyRow[]).some((row) =>
      // Keys for the Word and Google Docs add-ins share the table.
      !row.scopes?.includes("citations:read") &&
      !!row.last_used_at &&
      (!row.expires_at || new Date(row.expires_at).getTime() > Date.now())))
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
