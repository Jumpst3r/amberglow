import { useCallback, useEffect, type ReactElement } from "react";
import type { AccountGateContext, AccountInfo } from "../ext";
import { AccountPending } from "./AccountGate";

/* The screens an account is held at before the app (lib/accountGateFor.tsx). */

/* How often a pending account re-checks whether it has been approved. Approval
 * is a human action promised "within 30 minutes", so this only has to be fast
 * enough that the tab turns over while the user is still looking at it. */
const APPROVAL_POLL_MS = 20_000;

/** The account fields the gate screens read from /api/auth/me. */
export interface HeldAccount extends AccountInfo {
  /** Set when an admin denied the signup with a reason. */
  deny_reason?: string;
}

export function TitledScreen({ title, children }: { title: string; children: ReactElement }) {
  useEffect(() => {
    document.title = `${title} · Amberglow`;
  }, [title]);
  return <div className="app">{children}</div>;
}

export function PendingScreen({ user, setUser, admit }: {
  user: HeldAccount;
  setUser: AccountGateContext["setUser"];
  admit: AccountGateContext["admit"];
}) {
  useEffect(() => {
    document.title = "Awaiting approval · Amberglow";
  }, []);

  // Ask the server whether a pending account has been approved yet, and adopt
  // the approved session if so. Returns true once the account is through, so
  // the poll below can stop. Shared with the manual "check status" button.
  const check = useCallback(async (): Promise<boolean> => {
    try {
      const res = await fetch("/api/auth/refresh-status", { credentials: "include" });
      const data = res.ok ? await res.json() : null;
      // Denied while waiting: show the "not approved" screen and stop polling.
      if (data?.status === "rejected") {
        setUser((prev) => ({ ...prev, status: "rejected" }));
        return true;
      }
      if (data?.status !== "approved") return false;
      // Re-fetch the profile so the app re-renders as a normal approved user.
      const meRes = await fetch("/api/auth/me", { credentials: "include" });
      const me = meRes.ok ? await meRes.json() : null;
      if (me) admit(me);
      // The wait is the likeliest point to lose someone: they leave the tab
      // for another one and never come back. If they asked to be told, tell them.
      notifyApproved();
      return true;
    } catch {
      return false;
    }
  }, [setUser, admit]);

  // Approval is granted out of band by an admin, and nothing pushes it to the
  // waiting tab. Without this the pending screen is a dead end that only moves
  // when the user happens to guess right and click "check status" — so poll it,
  // and let the wait end on its own.
  useEffect(() => {
    let cancelled = false;
    const id = window.setInterval(() => {
      void check().then((approved) => {
        // Unmounting tears this down when the account is let in; clearing
        // here too stops a second poll landing in the same tick.
        if (approved && !cancelled) window.clearInterval(id);
      });
    }, APPROVAL_POLL_MS);
    return () => { cancelled = true; window.clearInterval(id); };
  }, [check]);

  return (
    <div className="app">
      <AccountPending name={user.name} email={user.account_email} onCheck={check} />
    </div>
  );
}

/** Tells a reader waiting in a background tab that their account is through.
 *  Only fires with permission they granted from the pending screen. */
function notifyApproved() {
  if (typeof Notification === "undefined" || Notification.permission !== "granted") return;
  if (!document.hidden) return;
  try {
    const n = new Notification("Your Amberglow account is approved", {
      body: "Your account is approved. Add your first papers and ask a question.",
      tag: "account-approved",
    });
    n.onclick = () => { window.focus(); n.close(); };
  } catch {
    // Some browsers only allow notifications from a service worker; the tab
    // still lets the reader in by itself.
  }
}
