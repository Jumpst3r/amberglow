import { useState } from "react";
import { adminSend } from "./useAdminData";
import { emitPendingUsersChanged } from "../../hooks/usePendingApprovals";

export type UserAction = "approve" | "reject" | "suspend" | "unsuspend" | "revoke-sessions" | "delete";

export const ACTION_LABEL: Record<UserAction, { verb: string; busy: string }> = {
  approve: { verb: "Approve", busy: "Approving…" },
  reject: { verb: "Deny", busy: "Denying…" },
  suspend: { verb: "Suspend", busy: "Suspending…" },
  unsuspend: { verb: "Unsuspend", busy: "Unsuspending…" },
  "revoke-sessions": { verb: "Sign out everywhere", busy: "Signing out…" },
  delete: { verb: "Delete", busy: "Deleting…" },
};

/** The request behind one account action. Deleting repeats the id in
 *  ?confirm=, which the API requires so a stray request cannot do it. */
function send(id: string, action: UserAction, body?: unknown) {
  const base = `/api/admin/users/${encodeURIComponent(id)}`;
  if (action === "delete") return adminSend(`${base}?confirm=${encodeURIComponent(id)}`, "DELETE");
  return adminSend(`${base}/${action}`, "POST", body);
}

/** Which actions make sense for an account in a given status. */
export function actionsFor(status: string): UserAction[] {
  switch (status) {
    case "pending":
      return ["approve", "reject"];
    case "rejected":
      return ["approve"];
    case "approved":
      return ["suspend"];
    case "suspended":
      return ["unsuspend"];
    default:
      return [];
  }
}

/**
 * Runs account actions, one request per account, and tells every badge and
 * list to re-read afterwards. Partial failures are reported, and the reload
 * still happens so the list shows what did land.
 */
export function useUserActions(onDone: () => void) {
  const [busy, setBusy] = useState<Map<string, UserAction>>(new Map());
  const [error, setError] = useState<string | null>(null);

  const run = (allIds: string[], action: UserAction, body?: unknown) => {
    // An empty id has no URL to act on (it would hit /users//action).
    const ids = allIds.filter((id) => id !== "");
    if (ids.length === 0) return Promise.resolve();
    setError(null);
    setBusy((prev) => {
      const next = new Map(prev);
      ids.forEach((id) => next.set(id, action));
      return next;
    });
    return Promise.allSettled(ids.map((id) => send(id, action, body)))
      .then((results) => {
        const failed = results.filter((r): r is PromiseRejectedResult => r.status === "rejected");
        if (failed.length > 0) {
          const reason = failed[0].reason instanceof Error ? failed[0].reason.message : String(failed[0].reason);
          setError(failed.length === 1 && ids.length === 1 ? reason : `${failed.length} of ${ids.length} failed: ${reason}`);
        }
        emitPendingUsersChanged();
        onDone();
      })
      .finally(() =>
        setBusy((prev) => {
          const next = new Map(prev);
          ids.forEach((id) => next.delete(id));
          return next;
        }),
      );
  };

  return { busy, error, run, clearError: () => setError(null) };
}
