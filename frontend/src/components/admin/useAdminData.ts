import { useCallback, useEffect, useRef, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { useDocumentVisible } from "../../hooks/usePolling";

export interface AdminData<T> {
  data: T | null;
  error: string | null;
  loading: boolean;
  /** When the data on screen was fetched, or null before the first load. */
  updatedAt: Date | null;
  /** Re-fetches; the previous data stays on screen until the new data lands. */
  reload: () => void;
}

async function readError(r: Response): Promise<string> {
  const body = await r.json().catch(() => null);
  return (body && typeof body.error === "string" && body.error) || `HTTP ${r.status}`;
}

/**
 * Loads one admin endpoint. Changing `url` refetches and aborts the request
 * for the old URL, so switching a window quickly cannot
 * paint stale numbers over fresh ones. Pass null to skip loading.
 */
export function useAdminData<T>(url: string | null, opts?: { pollMs?: number }): AdminData<T> {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(url != null);
  const [tick, setTick] = useState(0);
  const [updatedAt, setUpdatedAt] = useState<Date | null>(null);

  useEffect(() => {
    if (url == null) return;
    const ctrl = new AbortController();
    setLoading(true);
    authFetch(url, { credentials: "include", signal: ctrl.signal })
      .then(async (r) => {
        if (!r.ok) throw new Error(await readError(r));
        return (await r.json()) as T;
      })
      .then((d) => {
        if (ctrl.signal.aborted) return;
        setData(d);
        setError(null);
        setUpdatedAt(new Date());
      })
      .catch((e: unknown) => {
        if (ctrl.signal.aborted) return;
        setError(e instanceof Error ? e.message : String(e));
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setLoading(false);
      });
    return () => ctrl.abort();
  }, [url, tick]);

  // Polls only while the tab is visible. Coming back re-reads at once if a
  // poll was due in the meantime, so the console never shows a figure older
  // than its interval for longer than a render.
  const pollMs = opts?.pollMs;
  const visible = useDocumentVisible();
  const updatedAtRef = useRef<Date | null>(null);
  updatedAtRef.current = updatedAt;
  useEffect(() => {
    if (!pollMs || url == null || !visible) return;
    const last = updatedAtRef.current?.getTime() ?? 0;
    if (last && Date.now() - last >= pollMs) setTick((t) => t + 1);
    const iv = setInterval(() => setTick((t) => t + 1), pollMs);
    return () => clearInterval(iv);
  }, [pollMs, url, visible]);

  const reload = useCallback(() => setTick((t) => t + 1), []);
  return { data, error, loading, updatedAt, reload };
}

/** POST/DELETE helper that surfaces the server's error message. */
export async function adminSend<T = unknown>(url: string, method: "POST" | "PUT" | "DELETE" = "POST", body?: unknown): Promise<T> {
  const r = await authFetch(url, {
    method,
    credentials: "include",
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!r.ok) throw new Error(await readError(r));
  if (r.status === 204) return undefined as T;
  return (await r.json().catch(() => undefined)) as T;
}
