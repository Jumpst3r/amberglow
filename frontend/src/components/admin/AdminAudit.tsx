import { Link, useSearchParams } from "react-router-dom";
import { useAdminData } from "./useAdminData";
import { Empty, ErrorBanner, LastUpdated, PageHeader, Panel, RefreshButton } from "./ui";
import { useCardLabels } from "./useCardLabels";
import { fmtDateTime, fmtInt, fmtRelative } from "./format";
import { actionText, detailText } from "./auditText";
import type { AuditEntry } from "./types";

const PAGE = 100;

/** Every administrative write, newest first. */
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
        title={target ? `Actions on ${target}` : `All actions${data ? ` (${fmtInt(data.total)})` : ""}`}
        actions={
          <div className="admin-toolbar">
            <form
              className="admin-toolbar"
              role="search"
              onSubmit={(e) => {
                e.preventDefault();
                set("target", String(new FormData(e.currentTarget).get("target") ?? "").trim() || null);
              }}
            >
              {/* Keyed so the box follows the filter when "Show all" or Back changes it. */}
              <input key={target} name="target" className="admin-input" type="search" placeholder="Exact account or link id" defaultValue={target} aria-label="Filter by exact account or link id" />
              <button type="submit" className="admin-btn admin-btn--sm">
                Filter
              </button>
            </form>
            {target && (
              <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={() => set("target", null)}>
                Show all
              </button>
            )}
          </div>
        }
      >
        {!data || data.entries.length === 0 ? (
          <Empty>{loading ? "Loading…" : error ? "Not loaded." : target ? `Nothing recorded for ${target}. The filter needs the full id.` : "Nothing recorded yet."}</Empty>
        ) : (
          <div className="admin-table-wrap">
            <table ref={t1Ref} className="admin-table admin-table--auto admin-table--top">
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
                    <td>
                      {fmtRelative(e.created_at)}
                      <span className="admin-cell-sub">{fmtDateTime(e.created_at)}</span>
                    </td>
                    <td>{e.actor || "—"}</td>
                    <td>{actionText(e.action)}</td>
                    <td>
                      {e.target && e.action.startsWith("user.") && e.action !== "user.delete" ? (
                        <Link className="admin-link" to={`/console/users?user=${encodeURIComponent(e.target)}`}>
                          {e.target}
                        </Link>
                      ) : (
                        e.target || "—"
                      )}
                    </td>
                    <td>{e.detail && detailText(e.detail) ? <span className="admin-cell-sub">{detailText(e.detail)}</span> : "—"}</td>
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
