// Status polling for the maintenance jobs.

import { useCallback, useEffect, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { adminSend } from "./useAdminData";
import { fmtRelative } from "./format";

// ── Job status polling ────────────────────────────────────────

export interface JobSchedule {
  kind: string;
  enabled: boolean;
  interval_days: number;
  updated_by: string;
  updated_at: string;
  last_run_at?: string;
  next_run_at?: string;
}

export interface RunState {
  running: boolean;
  /** "" before the first run; then running, finished, cancelled or interrupted. */
  status?: "" | "running" | "finished" | "cancelled" | "interrupted";
  trigger?: "manual" | "scheduled";
  started_by?: string;
  started_at?: string;
  finished_at?: string;
  cancel_requested?: boolean;
  schedule?: JobSchedule | null;
}

/**
 * Status of one server-side batch job: fetched once on mount (so a run started
 * in another tab shows up), polled every 2 s while it runs, and started with
 * a POST to the same URL.
 */
export function useJob<S extends RunState>(url: string) {
  const [status, setStatus] = useState<S | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [starting, setStarting] = useState(false);

  const load = useCallback(
    () =>
      authFetch(url, { credentials: "include" })
        .then(async (r) => {
          const body = await r.json().catch(() => ({}));
          if (!r.ok) throw new Error(body?.error || `HTTP ${r.status}`);
          setStatus(body as S);
        })
        .catch((e: Error) => setError(e.message)),
    [url],
  );

  useEffect(() => {
    load();
  }, [load]);

  const running = status?.running ?? false;
  useEffect(() => {
    if (!running) return;
    const iv = setInterval(load, 2000);
    return () => clearInterval(iv);
  }, [running, load]);

  const start = (query?: Record<string, string>) => {
    setStarting(true);
    setError(null);
    const q = query ? `?${new URLSearchParams(query)}` : "";
    adminSend(`${url}${q}`)
      .then(() => load())
      .catch((e: Error) => setError(e.message))
      .finally(() => setStarting(false));
  };

  const [cancelling, setCancelling] = useState(false);
  const cancel = () => {
    setCancelling(true);
    setError(null);
    adminSend(`${url}/cancel`)
      .then(() => load())
      .catch((e: Error) => setError(e.message))
      .finally(() => setCancelling(false));
  };

  return { status, error, starting, running, start, cancel, cancelling: cancelling || !!status?.cancel_requested, reload: load };
}

const ENDED: Record<string, string> = {
  finished: "finished",
  cancelled: "was cancelled",
  interrupted: "was interrupted",
};

/** "Started 3 minutes ago by …", "Last run finished yesterday (scheduled)". */
export function lastRun(s: RunState | null): string | null {
  if (!s) return null;
  const who = s.trigger === "scheduled" ? " (scheduled)" : s.started_by ? ` by ${s.started_by}` : "";
  if (s.running) return s.started_at ? `Started ${fmtRelative(s.started_at)}${who}` : "Running";
  if (s.finished_at) return `Last run ${ENDED[s.status ?? "finished"] ?? "finished"} ${fmtRelative(s.finished_at)}${who}`;
  return null;
}
