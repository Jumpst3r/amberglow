import { useCallback, useEffect, useRef, useState } from "react";
import { authFetch } from "../lib/authFetch";
import { useDocumentVisible, useInterval } from "./usePolling";
import type { Attention } from "../components/admin/types";
import { setCostCurrency } from "../components/admin/format";
import { afterBoot } from "../lib/afterBoot";

/**
 * What the admin should act on: accounts waiting for approval, plus the
 * console's other attention counts (failed jobs, stalled queues, open
 * breakers, budget, quota). Drives the badges on the rail and on the Admin
 * panel's rows.
 *
 * Polling, rather than pushing: most of these counts are derived state
 * (a queue's oldest item ageing, a breaker opening, projected spend) with no
 * write to hang an event on, and admins are configured by name rather than
 * stored, so the live stream has no cheap way to address them. The payload is
 * a handful of integers and the interval is a minute, paused while hidden.
 *
 * When the waiting count goes up while the tab is in the background and the
 * admin has allowed browser notifications, a system notification says so.
 */

/** Slow on purpose: this is a background signal, not a live feed. */
export const PENDING_POLL_MS = 60_000;

export const EMPTY_ATTENTION: Attention = {
  pending_users: 0,
  overdue_users: 0,
  failed_jobs_24h: 0,
  stalled_queues: 0,
  open_breakers: 0,
  over_budget: false,
  users_over_quota: 0,
};

interface UsePendingApprovalsResult {
  /** Accounts awaiting approval, or 0 while unknown. */
  count: number;
  /** Every attention count, zeros while unknown. */
  attention: Attention;
  /** Re-reads now — used after approving someone. */
  refresh: () => void;
}

function notifyNewSignups(added: number) {
  try {
    if (typeof Notification === "undefined" || Notification.permission !== "granted" || !document.hidden) return;
    new Notification("Amberglow", {
      body: added === 1 ? "Someone is waiting for approval." : `${added} new accounts are waiting for approval.`,
      tag: "pending-approvals",
    });
  } catch {
    /* notifications unavailable: the badge still shows */
  }
}

export function usePendingApprovals(isAdmin: boolean): UsePendingApprovalsResult {
  const [attention, setAttention] = useState<Attention>(EMPTY_ATTENTION);
  const lastCount = useRef<number | null>(null);

  const refresh = useCallback(() => {
    if (!isAdmin) return;
    authFetch("/api/admin/attention", { credentials: "include" })
      .then((res) => (res.ok ? res.json() : null))
      .then((data: Attention | null) => {
        if (!data || typeof data.pending_users !== "number") return;
        const prev = lastCount.current;
        if (prev !== null && data.pending_users > prev) notifyNewSignups(data.pending_users - prev);
        lastCount.current = data.pending_users;
        setCostCurrency(data.cost_currency);
        setAttention(data);
      })
      .catch(() => {
        // A background badge must never interrupt the work in front of the
        // admin. A failed poll keeps the last known counts and tries again.
      });
  }, [isAdmin]);

  useEffect(() => {
    if (!isAdmin) {
      // Losing admin (a role change, a sign-out) must clear the badge rather
      // than leaving a stale count pinned to the rail.
      setAttention(EMPTY_ATTENTION);
      lastCount.current = null;
      return;
    }
    // A badge: read once the library is up rather than racing it.
    return afterBoot(refresh);
  }, [isAdmin, refresh]);

  // Poll while the tab is visible, and read once on re-show. A hidden tab
  // keeps polling only for an admin who allowed browser notifications: that
  // is the one case where a hidden tab does anything with the answer (it
  // says someone is waiting). Everyone else's background tabs cost nothing.
  const visible = useDocumentVisible();
  const pollHidden = typeof Notification !== "undefined" && Notification.permission === "granted";
  const wasVisible = useRef(visible);
  useEffect(() => {
    if (isAdmin && visible && !wasVisible.current) refresh();
    wasVisible.current = visible;
  }, [isAdmin, visible, refresh]);
  useInterval(refresh, isAdmin && (visible || pollHidden) ? PENDING_POLL_MS : null);

  // Acting from the console should update the badges without waiting out the
  // interval; the console fires this event as each action lands.
  useEffect(() => {
    if (!isAdmin) return;
    const handler = () => refresh();
    window.addEventListener("admin:pending-users-changed", handler);
    return () => window.removeEventListener("admin:pending-users-changed", handler);
  }, [isAdmin, refresh]);

  return { count: attention.pending_users, attention, refresh };
}

/** Tells the badges to re-read (a window event). */
export function emitPendingUsersChanged(): void {
  window.dispatchEvent(new Event("admin:pending-users-changed"));
}
