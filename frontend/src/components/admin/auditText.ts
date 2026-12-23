// Words for the action log's entries, shared by the log and the user sheet.

import { fmtBytes } from "./format";

const ACTION_TEXT: Record<string, string> = {
  "user.approve": "Approved account",
  "user.reject": "Denied account",
  "user.suspend": "Suspended account",
  "user.unsuspend": "Lifted suspension",
  "user.revoke_sessions": "Signed account out everywhere",
  "user.limits": "Changed limits",
  "user.export": "Exported account data",
  "user.delete": "Deleted account",
  "invite.create": "Created invite link",
  "invite.revoke": "Revoked invite link",
  "POST /backfill-metadata": "Started metadata backfill",
  "POST /backfill-metadata/cancel": "Stopped metadata backfill",
  "POST /refresh-metadata": "Started citation refresh",
  "POST /backfill-figures": "Started reading figures and tables",
  "POST /backfill-figures/cancel": "Stopped reading figures and tables",
  "POST /refresh-metadata/cancel": "Stopped citation refresh",
  "PUT /job-schedules/:kind": "Changed a job schedule",
  "POST /failed-jobs/:id/retry": "Retried a failed upload",
  "POST /failed-jobs/dismiss": "Dismissed failed jobs",
  "POST /reembed-all": "Re-embedded every PDF",
  "POST /model-status/check": "Re-checked the model setup",
  "POST /tracing": "Toggled LangSmith tracing",
  "PUT /documents/:id/license": "Changed a document’s license",
  "POST /taxonomy/fields": "Added a field",
  "PUT /taxonomy/fields/:id": "Renamed a field",
  "DELETE /taxonomy/fields/:id": "Deleted a field",
  "POST /taxonomy/fields/:id/subcategories": "Added a subcategory",
  "PUT /taxonomy/subcategories/:id": "Renamed a subcategory",
  "DELETE /taxonomy/subcategories/:id": "Deleted a subcategory",
  "POST /taxonomy/subcategories/:id/venues": "Added a venue",
  "PUT /taxonomy/venues/:id": "Changed a venue",
  "DELETE /taxonomy/venues/:id": "Deleted a venue",
};

const VERBS: Record<string, string> = { POST: "Set", PUT: "Changed", PATCH: "Changed", DELETE: "Removed" };

/**
 * An entry's action in words. Routes a deployment adds have no entry above, so
 * those are read off their name: "DELETE /metric-baselines/:metric" becomes
 * "Removed metric baselines", "signup_cap.set" becomes "Signup cap: set".
 */
export function actionText(action: string): string {
  const known = ACTION_TEXT[action];
  if (known) return known;
  const route = /^([A-Z]+) \/(.+)$/.exec(action);
  if (route) {
    const path = route[2].split("/").filter((p) => !p.startsWith(":")).join(" ").replace(/[-_]/g, " ");
    return `${VERBS[route[1]] ?? route[1]} ${path}`;
  }
  const words = action.replace(/_/g, " ").replace(".", ": ");
  return words.charAt(0).toUpperCase() + words.slice(1);
}

/** An entry's recorded details as "key: value" pairs. */
export function detailText(detail: Record<string, unknown> | null | undefined): string {
  return Object.entries(detail ?? {})
    .filter(([, v]) => v !== null && v !== "" && v !== undefined)
    .map(([k, v]) => {
      if (k.endsWith("_bytes") && typeof v === "number") return `${k.slice(0, -6).replace(/_/g, " ")}: ${fmtBytes(v)}`;
      return `${k.replace(/_/g, " ").replace(/\bai\b/, "AI")}: ${typeof v === "object" ? JSON.stringify(v) : String(v)}`;
    })
    .join(" · ");
}
