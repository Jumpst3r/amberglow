import { Link, useSearchParams } from "react-router-dom";
import { useAdminData } from "./useAdminData";
import { Empty, ErrorBanner, LastUpdated, PageHeader, Panel, RefreshButton } from "./ui";
import { useCardLabels } from "./useCardLabels";
import { fmtDateTime, fmtRelative } from "./format";
import type { AuditEntry } from "./types";

const PAGE = 100;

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
  "POST /refresh-metadata/cancel": "Stopped citation refresh",
  "PUT /job-schedules/:kind": "Changed a job schedule",
  "POST /failed-jobs/:id/retry": "Retried a failed upload",
  "POST /failed-jobs/dismiss": "Dismissed failed jobs",
  "POST /reembed-all": "Re-embedded every PDF",
  "POST /model-status/check": "Re-checked the model setup",
  "POST /tracing": "Toggled LangSmith tracing",
};

function describe(e: AuditEntry): string {
  return ACTION_TEXT[e.action] ?? e.action;
}

function detailText(e: AuditEntry): string {
  const parts = Object.entries(e.detail ?? {})
    .filter(([, v]) => v !== null && v !== "" && v !== undefined)
    .map(([k, v]) => `${k.replace(/_/g, " ")}: ${typeof v === "object" ? JSON.stringify(v) : String(v)}`);
  return parts.join(" · ");
}

/** Every administrative write, newest first. Entries do not record which admin acted. */
export default function AdminAudit() {
  const t1Ref = useCardLabels();

  const [params, setParams] = useSearchParams();
  const target = params.get("target") ?? "";
  const page = Math.max(0, Number(params.get("page") ?? 0) || 0);
  const url = `/api/admin/audit?limit=${PAGE}&offset=${page * PAGE}${target ? `&target=${encodeURIComponent(target)}` : ""}`;
  const { data, error, loading, reload, updatedAt } = useAdminData<{ entries: AuditEntry[]; total: number }>(url);
  const pages = data ? Math.max(1, Math.ceil(data.total / PAGE)) : 1;

  const set = (k: string, v: string | null) =>
    setParams((prev) => {
      const next = new URLSearchParams(prev);
      if (v) next.set(k, v);
      else next.delete(k);
      if (k !== "page") next.delete("page");
      return next;
    });

  return (
    <>
      <PageHeader
        title="Action log"
        description="Every change made from the console: account decisions, limits, invite links, maintenance jobs, document and taxonomy edits."
        actions={
          <div className="admin-toolbar">
            <LastUpdated at={updatedAt} />
            <RefreshButton onClick={reload} loading={loading} />
          </div>
        }
      />
      {error && <ErrorBanner message={error} onRetry={reload} />}
      <Panel
        flush
        title={target ? `Actions on ${target}` : `All actions${data ? ` (${data.total})` : ""}`}
        actions={
          <div className="admin-toolbar">
            <input className="admin-input" type="search" placeholder="Filter by account or id…" defaultValue={target} onKeyDown={(e) => e.key === "Enter" && set("target", (e.target as HTMLInputElement).value.trim() || null)} aria-label="Filter by target" />
            {target && (
              <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={() => set("target", null)}>
                Show all
              </button>
            )}
          </div>
        }
      >
        {!data || data.entries.length === 0 ? (
          <Empty>{loading ? "Loading…" : "Nothing recorded yet."}</Empty>
        ) : (
          <div className="admin-table-wrap">
            <table ref={t1Ref} className="admin-table admin-table--auto">
              <thead>
                <tr>
                  <th>When</th>
                  <th>By</th>
                  <th>Action</th>
                  <th>Target</th>
                  <th>Details</th>
                </tr>
              </thead>
              <tbody>
                {data.entries.map((e) => (
                  <tr key={e.id}>
                    <td title={fmtDateTime(e.created_at)}>{fmtRelative(e.created_at)}</td>
                    <td>{e.actor || "—"}</td>
                    <td>{describe(e)}</td>
                    <td>
                      {e.target && e.action.startsWith("user.") && e.action !== "user.delete" ? (
                        <Link className="admin-link" to={`/console/users?user=${encodeURIComponent(e.target)}`}>
                          {e.target}
                        </Link>
                      ) : (
                        e.target || "—"
                      )}
                    </td>
                    <td className="admin-cell-sub">{detailText(e) || "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {pages > 1 && (
          <div className="admin-pager">
            <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" disabled={page === 0} onClick={() => set("page", String(page - 1))}>
              Newer
            </button>
            <span className="admin-note">
              Page {page + 1} of {pages}
            </span>
            <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" disabled={page >= pages - 1} onClick={() => set("page", String(page + 1))}>
              Older
            </button>
          </div>
        )}
      </Panel>
    </>
  );
}
