import { useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useAdminData } from "./useAdminData";
import { Badge, Empty, ErrorBanner, Grid, Kpi, LastUpdated, PageHeader, Panel, RefreshButton, Segmented } from "./ui";
import { useCardLabels } from "./useCardLabels";
import { fmtBytes, fmtCompact, fmtDate, fmtDateTime, fmtInt, fmtRelative, fmtCost, plural, getCostCurrency } from "./format";
import { ACTIVE_DAYS, ACTIVITY_HINT, ACTIVITY_LABEL, RECENT_DAYS, activityOf, type Activity } from "./userActivity";
import { ACTION_LABEL, actionsFor, useUserActions, type UserAction } from "./userActions";
import { DenyDialog } from "./DenyDialog";
import { AccountConfirmDialog } from "./AccountConfirmDialog";
import { DeleteUsersDialog } from "./DeleteUsersDialog";
import InviteLinks from "./InviteLinks";
import UserDrawer from "./UserDrawer";
import { IconTrash } from "../library/icons";
import { SOURCE_LABEL, STATUS_LABEL, STATUS_TONE } from "./userStatus";
import { toCsv, downloadText } from "./csv";
import { getCachedUserEmail } from "../../lib/currentUser";
import type { RegisteredUser, UserOverviewRow, UsersOverviewPage } from "./types";
import { avatarSrc } from "../../lib/avatar";
import { hasAdminAnalytics, hosted } from "../../ext";

/** Same threshold as the backend's SignupOverdueAfter. */
const OVERDUE_MINUTES = 30;
const PAGE_SIZE = 50;

type SortKey = "seen" | "joined" | "name" | "docs" | "convs" | "tokens" | "storage";
type Filter = "all" | Activity | "pending" | "rejected" | "suspended";
const SORTS: SortKey[] = ["seen", "joined", "name", "docs", "convs", "tokens", "storage"];
const FILTERS: Filter[] = ["all", "active", "recent", "inactive", "never", "pending", "rejected", "suspended"];

type Row = UserOverviewRow & { activity: Activity };

const PROVIDER_NAMES: Record<string, string> = { github: "GitHub", google: "Google", oidc: "Single sign-on" };

/** How the account signs in; empty when no method is recorded. */
function providerList(u: RegisteredUser): string {
  return (u.providers ?? []).map((p) => PROVIDER_NAMES[p] ?? p).join(", ");
}

function minutesSince(iso: string) {
  return (Date.now() - new Date(iso).getTime()) / 60_000;
}

function ActivityMarker({ lastSeenAt }: { lastSeenAt?: string | null }) {
  const a = activityOf(lastSeenAt);
  return (
    <span className={`admin-activity admin-activity--${a}`} title={lastSeenAt ? `${ACTIVITY_HINT[a]} · ${fmtDateTime(lastSeenAt)}` : ACTIVITY_HINT[a]}>
      <span className="admin-activity__dot" aria-hidden="true" />
      {lastSeenAt ? fmtRelative(lastSeenAt) : "Never"}
      <span className="sr-only">{` (${ACTIVITY_LABEL[a]})`}</span>
    </span>
  );
}

function Avatar({ url, name }: { url?: string; name: string }) {
  return url ? (
    <img className="admin-avatar" src={avatarSrc(url)} alt="" referrerPolicy="no-referrer" />
  ) : (
    <span className="admin-avatar admin-avatar--initials" aria-hidden="true">
      {name.trim().charAt(0).toUpperCase() || "?"}
    </span>
  );
}

type AlertPermission = NotificationPermission | "unsupported";

/** Whether this browser may say when someone joins the queue (usePendingApprovals). */
function useBrowserAlerts() {
  const [permission, setPermission] = useState<AlertPermission>(() => (typeof Notification === "undefined" ? "unsupported" : Notification.permission));
  return { permission, request: () => void Notification.requestPermission().then(setPermission) };
}

const ALERT_NOTE: Partial<Record<AlertPermission, string>> = {
  granted: "This browser notifies you when someone new is waiting.",
  denied: "To be notified when someone new is waiting, allow notifications for this site in your browser’s settings.",
};

function PendingApprovals({ users, alerts, onOpen, onDone }: { users: Row[]; alerts: AlertPermission; onOpen: (id: string) => void; onDone: () => void }) {
  const actions = useUserActions(onDone);
  const [denying, setDenying] = useState<string[] | null>(null);

  return (
    <Panel
      variant="accent"
      title={`Waiting for approval (${users.length})`}
      description={`New accounts can’t use the app until you approve them. Overdue means more than ${OVERDUE_MINUTES} minutes.`}
      actions={
        users.length > 1 && (
          <div className="admin-toolbar">
              <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={() => setDenying(users.map((u) => u.user_id))} disabled={actions.busy.size > 0}>
                Deny all…
              </button>
              <button
                type="button"
                className="admin-btn admin-btn--sm"
                onClick={() => void actions.run(users.filter((u) => !u.consent_outstanding).map((u) => u.user_id), "approve")}
                disabled={actions.busy.size > 0 || users.every((u) => u.consent_outstanding)}
                title="Accounts that have not accepted the Terms yet are skipped"
              >
                Approve all
              </button>
          </div>
        )
      }
    >
      {actions.error && <ErrorBanner message={actions.error} />}
      <div className="admin-attention">
        {users.map((u) => {
          const state = actions.busy.get(u.user_id);
          const overdue = minutesSince(u.created_at) > OVERDUE_MINUTES;
          const ghDays = u.provider_created_at ? minutesSince(u.provider_created_at) / 1440 : null;
          const extraBadge = hosted.pendingUserBadge?.(u.user_id, u.email);
          return (
            <div key={u.user_id} className="admin-attention__item">
              <Avatar url={u.avatar_url} name={u.display_name || u.user_id} />
              <button type="button" className="admin-attention__text admin-linkish" onClick={() => onOpen(u.user_id)}>
                {u.display_name || u.user_id}
                {overdue && (
                  <>
                    {" "}
                    <Badge tone="bad">Overdue</Badge>
                  </>
                )}
                {u.consent_outstanding && (
                  <>
                    {" "}
                    <Badge tone="warn">Terms not accepted</Badge>
                  </>
                )}
                {extraBadge && (
                  <>
                    {" "}
                    {extraBadge}
                  </>
                )}
                <small>
                  {u.display_name ? `${u.user_id} · ` : ""}
                  {u.email ? `${u.email} · ` : ""}{providerList(u) ? `via ${providerList(u)} · ` : ""}signed up {fmtRelative(u.created_at)}
                  {ghDays != null ? ` · sign-in account ${ghDays < 30 ? `only ${Math.max(1, Math.round(ghDays))} days old` : `since ${fmtDate(u.provider_created_at)}`}` : ""}
                </small>
              </button>
              <span className="admin-attention__actions">
                <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={() => setDenying([u.user_id])} disabled={!!state}>
                  {state === "reject" ? "Denying…" : "Deny…"}
                </button>
                <button
                  type="button"
                  className="admin-btn admin-btn--sm admin-btn--primary"
                  onClick={() => void actions.run([u.user_id], "approve")}
                  disabled={!!state || u.consent_outstanding}
                  title={u.consent_outstanding ? "Waiting for them to accept the Terms of Use" : undefined}
                >
                  {state === "approve" ? "Approving…" : "Approve"}
                </button>
              </span>
            </div>
          );
        })}
      </div>
      {ALERT_NOTE[alerts] && <p className="admin-note">{ALERT_NOTE[alerts]}</p>}
      {denying && (
        <DenyDialog
          count={denying.length}
          onCancel={() => setDenying(null)}
          onConfirm={(reason) => {
            const ids = denying;
            setDenying(null);
            void actions.run(ids, "reject", { reason });
          }}
        />
      )}
    </Panel>
  );
}

export default function AdminUsers() {
  const usersTableRef = useCardLabels();
  const overview = useAdminData<UsersOverviewPage>("/api/admin/users-overview");
  const [params, setParams] = useSearchParams();
  const query = params.get("q") ?? "";
  const sortParam = params.get("sort") as SortKey | null;
  const sort: SortKey = sortParam && SORTS.includes(sortParam) ? sortParam : "seen";
  // A second click on a column turns it around.
  const naturalDir = sort === "name" ? "asc" : "desc";
  const dir = params.get("dir") === "asc" || params.get("dir") === "desc" ? params.get("dir")! : naturalDir;
  const reversed = dir !== naturalDir;
  const filterParam = params.get("show") as Filter | null;
  const filter: Filter = filterParam && FILTERS.includes(filterParam) ? filterParam : "all";
  const openUser = params.get("user");
  const page = Math.max(0, Number(params.get("page") ?? 0) || 0);

  // Filters, sort, search, page and the open drawer live in the URL, so a
  // view can be bookmarked, shared, and survives a reload or Back.
  const setParam = (key: string, value: string | null, resetPage = true) => {
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (value == null || value === "") next.delete(key);
        else next.set(key, value);
        if (resetPage && key !== "page") next.delete("page");
        return next;
      },
      { replace: key === "q" },
    );
  };

  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [bulkDeny, setBulkDeny] = useState(false);
  const [bulkSuspend, setBulkSuspend] = useState(false);
  const alerts = useBrowserAlerts();
  // Accounts awaiting delete confirmation, from a row or the selection.
  const [deleting, setDeleting] = useState<string[] | null>(null);
  const bulk = useUserActions(() => {
    setSelected(new Set());
    overview.reload();
  });

  const me = getCachedUserEmail();
  const rows: Row[] = useMemo(() => {
    const now = Date.now();
    return (overview.data?.users ?? []).map((u) => ({ ...u, activity: activityOf(u.last_seen_at, now) }));
  }, [overview.data]);
  const pending = rows.filter((u) => u.status === "pending");

  // Activity is about people who can use the app; the queue, denied and
  // suspended accounts are counted separately.
  const counts = useMemo(() => {
    const c: Record<Filter, number> = { all: rows.length, active: 0, recent: 0, inactive: 0, never: 0, pending: 0, rejected: 0, suspended: 0 };
    for (const r of rows) {
      if (r.status === "pending" || r.status === "rejected" || r.status === "suspended") c[r.status]++;
      else c[r.activity]++;
    }
    return c;
  }, [rows]);

  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    const filtered = rows.filter((r) => {
      if (filter === "pending" || filter === "rejected" || filter === "suspended") {
        if (r.status !== filter) return false;
      } else if (filter !== "all") {
        if (r.status !== "approved" || r.activity !== filter) return false;
      }
      if (!q) return true;
      return [r.username, r.user_id, r.display_name, r.email, r.status, r.signup_invite_label].some((v) => v?.toLowerCase().includes(q));
    });
    const seen = (r: Row) => (r.last_seen_at ? new Date(r.last_seen_at).getTime() : 0);
    const by: Record<SortKey, (a: Row, b: Row) => number> = {
      seen: (a, b) => seen(b) - seen(a),
      joined: (a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime(),
      name: (a, b) => (a.display_name || a.user_id).localeCompare(b.display_name || b.user_id),
      docs: (a, b) => b.documents - a.documents,
      convs: (a, b) => b.conversations - a.conversations,
      tokens: (a, b) => b.tokens_4w - a.tokens_4w,
      storage: (a, b) => b.storage_bytes - a.storage_bytes,
    };
    const sorted = [...filtered].sort(by[sort]);
    return reversed ? sorted.reverse() : sorted;
  }, [rows, query, sort, reversed, filter]);

  const pageCount = Math.max(1, Math.ceil(shown.length / PAGE_SIZE));
  const pageRows = shown.slice(page * PAGE_SIZE, page * PAGE_SIZE + PAGE_SIZE);

  // Selection only holds rows that still exist and are visible.
  useEffect(() => {
    setSelected((prev) => {
      const visible = new Set(shown.map((r) => r.user_id));
      const next = new Set([...prev].filter((id) => visible.has(id)));
      return next.size === prev.size ? prev : next;
    });
  }, [shown]);

  const storageDefault = overview.data?.default_storage_limit_bytes ?? 0;

  const sortBy = (key: SortKey) =>
    setParams((prev) => {
      const next = new URLSearchParams(prev);
      next.delete("page");
      next.delete("dir");
      if (key === sort) {
        if (!reversed) next.set("dir", naturalDir === "asc" ? "desc" : "asc");
      } else if (key === "seen") next.delete("sort");
      else next.set("sort", key);
      return next;
    });

  const header = (key: SortKey, label: string, numeric = true) => (
    <th className={numeric ? "num" : undefined} aria-sort={sort !== key ? "none" : dir === "asc" ? "ascending" : "descending"}>
      <button type="button" className="admin-sort" onClick={() => sortBy(key)}>
        {label}
        {sort === key ? (dir === "asc" ? " ↑" : " ↓") : ""}
      </button>
    </th>
  );

  const selectedRows = rows.filter((r) => selected.has(r.user_id));
  const bulkAvailable = (a: UserAction) =>
    selectedRows.filter((r) => r.user_id !== me && actionsFor(r.status).includes(a)).map((r) => r.user_id);
  // Any account but your own can be deleted (the API also refuses other
  // admin accounts and says so).
  const deletable = selectedRows.filter((r) => r.user_id !== me && r.user_id !== "").map((r) => r.user_id);

  const exportCsv = () => {
    const csv = toCsv(
      ["user_id", "name", "email", "status", "activity", "last_active", "joined", "source", "invite", "documents", "conversations", "tokens_4w", `cost_${getCostCurrency().toLowerCase()}_4w`, "storage_bytes", "active_days_30"],
      shown.map((r) => [
        r.user_id, r.display_name ?? "", r.email ?? "", r.status, r.activity, r.last_seen_at ?? "", r.created_at,
        r.signup_source ?? "", r.signup_invite_label ?? "", r.documents, r.conversations, r.tokens_4w,
        (r.cost_micros_4w / 1e6).toFixed(4), r.storage_bytes, r.active_days_30,
      ]),
    );
    downloadText(`users-${new Date().toISOString().slice(0, 10)}.csv`, csv);
  };

  const loading = overview.loading && !overview.data;
  // Nothing loaded is not the same as nobody there.
  const known = (n: number) => (overview.data ? fmtInt(n) : "—");
  /** A filter tab, with its count once there is one. */
  const tab = (name: string, n: number) => (overview.data ? `${name} ${n}` : name);
  const approvedTotal = counts.active + counts.recent + counts.inactive + counts.never;
  const allOnPageSelected = pageRows.length > 0 && pageRows.every((r) => selected.has(r.user_id));

  return (
    <>
      <PageHeader
        title="Users"
        description="Approve or deny new accounts, manage invite links and see who is using the app."
        actions={
          <div className="admin-toolbar">
            {alerts.permission === "default" && (
              <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={alerts.request}>
                Notify me of new requests
              </button>
            )}
            <LastUpdated at={overview.updatedAt} />
            <RefreshButton onClick={overview.reload} loading={overview.loading} />
          </div>
        }
      />
      {overview.error && <ErrorBanner message={overview.error} onRetry={overview.reload} />}

      <Grid cols={4}>
        <Kpi
          label={`Active · ${ACTIVE_DAYS} days`}
          value={known(counts.active)}
          loading={loading}
          title={ACTIVITY_HINT.active}
          to={hasAdminAnalytics() ? "/console/engagement" : undefined}
          foot={!overview.data ? null : approvedTotal > 0 ? `of ${plural(approvedTotal, "approved account")}` : "No approved accounts"}
        />
        <Kpi label={`Seen · ${RECENT_DAYS} days`} value={known(counts.active + counts.recent)} loading={loading} foot={overview.data && `${fmtInt(counts.recent)} not in the last ${ACTIVE_DAYS} days`} />
        <Kpi label="Inactive" value={known(counts.inactive + counts.never)} loading={loading} title={`${ACTIVITY_HINT.inactive}, or never seen`} foot={overview.data && `${fmtInt(counts.never)} never seen`} />
        <Kpi
          label="Awaiting approval"
          value={known(counts.pending)}
          loading={loading}
          foot={overview.data && `${fmtInt(counts.rejected)} denied · ${fmtInt(counts.suspended)} suspended`}
        />
      </Grid>

      {pending.length > 0 && (
        <PendingApprovals users={pending} alerts={alerts.permission} onOpen={(id) => setParam("user", id, false)} onDone={overview.reload} />
      )}

      <Panel
        flush
        title={`All users${overview.data ? ` (${fmtInt(overview.data.total)})` : ""}`}
        description={`Active: seen in the last ${ACTIVE_DAYS} days. Recent: in the last ${RECENT_DAYS}. Select a name for details, limits and actions.`}
        actions={
          <div className="admin-toolbar">
            <Segmented<Filter>
              label="Show"
              value={filter}
              onChange={(v) => setParam("show", v === "all" ? null : v)}
              options={[
                { value: "all", label: tab("All", counts.all) },
                { value: "active", label: tab("Active", counts.active) },
                { value: "recent", label: tab("Recent", counts.recent) },
                { value: "inactive", label: tab("Inactive", counts.inactive) },
                { value: "never", label: tab("Never", counts.never) },
                ...(["pending", "rejected", "suspended"] as const)
                  .filter((f) => counts[f] > 0 || filter === f)
                  .map((f) => ({ value: f as Filter, label: `${STATUS_LABEL[f]} ${counts[f]}` })),
              ]}
            />
            <input className="admin-input" type="search" placeholder="Filter users…" value={query} onChange={(e) => setParam("q", e.target.value)} aria-label="Filter users" />
            <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={exportCsv} disabled={shown.length === 0}>
              Export CSV
            </button>
          </div>
        }
      >
        {selected.size > 0 && (
          <div className="admin-bulkbar" role="region" aria-label="Bulk actions">
            <span>{selected.size} selected</span>
            {(["approve", "reject", "suspend", "unsuspend"] as UserAction[]).map((a) => {
              const ids = bulkAvailable(a);
              if (ids.length === 0) return null;
              return (
                <button
                  key={a}
                  type="button"
                  className={`admin-btn admin-btn--sm${a === "suspend" || a === "reject" ? " admin-btn--danger-ghost" : ""}`}
                  disabled={bulk.busy.size > 0}
                  onClick={() => (a === "reject" ? setBulkDeny(true) : a === "suspend" ? setBulkSuspend(true) : void bulk.run(ids, a))}
                >
                  {ACTION_LABEL[a].verb} {ids.length}
                  {a === "reject" || a === "suspend" ? "…" : ""}
                </button>
              );
            })}
            {deletable.length > 0 && (
              <button type="button" className="admin-btn admin-btn--sm admin-btn--danger" disabled={bulk.busy.size > 0} onClick={() => setDeleting(deletable)}>
                Delete {deletable.length}…
              </button>
            )}
            <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={() => setSelected(new Set())}>
              Clear
            </button>
          </div>
        )}
        {bulk.error && <ErrorBanner message={bulk.error} />}
        {shown.length === 0 ? (
          <Empty>{overview.loading ? "Loading…" : !overview.data ? "Not loaded." : rows.length === 0 ? "No users yet." : "No users match."}</Empty>
        ) : (
          <div className="admin-table-wrap">
            <table ref={usersTableRef} className="admin-table admin-table--rows admin-table--users">
              <thead>
                <tr>
                  <th className="check">
                    <label className="admin-hit">
                      <input
                        type="checkbox"
                        aria-label="Select all on this page"
                        checked={allOnPageSelected}
                        onChange={() =>
                          setSelected((prev) => {
                            const next = new Set(prev);
                            pageRows.forEach((r) => (allOnPageSelected ? next.delete(r.user_id) : next.add(r.user_id)));
                            return next;
                          })
                        }
                      />
                    </label>
                  </th>
                  {header("name", "User", false)}
                  <th>Status</th>
                  {header("seen", "Last active", false)}
                  {header("joined", "Joined")}
                  {header("docs", "Documents")}
                  {header("convs", "Conversations")}
                  {header("tokens", "Tokens · 4 wk")}
                  {header("storage", "Storage")}
                  <th className="actions">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {pageRows.map((u) => {
                  const limit = u.storage_limit_bytes || storageDefault;
                  const overQuota = limit > 0 && u.storage_bytes > limit;
                  return (
                    <tr
                      key={u.user_id}
                      className={`${u.status === "rejected" || u.status === "suspended" ? "admin-row--muted " : ""}${openUser === u.user_id ? "admin-row--open" : ""}`}
                      onClick={(e) => {
                        if ((e.target as HTMLElement).closest("input,label,button,a")) return;
                        setParam("user", u.user_id, false);
                      }}
                    >
                      <td className="check">
                        <label className="admin-hit">
                          <input
                            type="checkbox"
                            aria-label={`Select ${u.user_id}`}
                            checked={selected.has(u.user_id)}
                            onChange={() =>
                              setSelected((prev) => {
                                const next = new Set(prev);
                                if (next.has(u.user_id)) next.delete(u.user_id);
                                else next.add(u.user_id);
                                return next;
                              })
                            }
                          />
                        </label>
                      </td>
                      <td>
                        <span className="admin-usercell">
                          <Avatar url={u.avatar_url} name={u.display_name || u.user_id} />
                          <span>
                            <button type="button" className="admin-cell-title admin-linkish" style={{ maxWidth: "18rem" }} onClick={() => setParam("user", u.user_id, false)}>
                              {u.display_name || u.user_id}
                            </button>
                            <span className="admin-cell-sub">
                              {u.display_name ? u.user_id : ""}
                              {u.signup_source && u.signup_source !== "queue" ? `${u.display_name ? " · " : ""}${SOURCE_LABEL[u.signup_source] ?? u.signup_source}${u.signup_invite_label ? `: ${u.signup_invite_label}` : ""}` : ""}
                              {providerList(u) && providerList(u) !== "GitHub" ? ` · via ${providerList(u)}` : ""}
                            </span>
                          </span>
                        </span>
                      </td>
                      <td>
                        <Badge tone={STATUS_TONE[u.status] ?? "neutral"}>{STATUS_LABEL[u.status] ?? u.status}</Badge>
                      </td>
                      <td>
                        <ActivityMarker lastSeenAt={u.last_seen_at} />
                      </td>
                      <td className="num" title={u.approved_at ? `Approved ${fmtDateTime(u.approved_at)}` : undefined}>
                        {fmtDate(u.created_at)}
                      </td>
                      <td className={`num${u.documents ? "" : " is-empty"}`}>{u.documents ? fmtInt(u.documents) : "—"}</td>
                      <td className={`num${u.conversations ? "" : " is-empty"}`}>{u.conversations ? fmtInt(u.conversations) : "—"}</td>
                      <td className={`num${u.tokens_4w ? "" : " is-empty"}`} title={u.cost_micros_4w ? `${fmtCost(u.cost_micros_4w)} estimated` : undefined}>
                        {u.tokens_4w ? fmtCompact(u.tokens_4w) : "—"}
                      </td>
                      <td className={`num${u.storage_bytes ? "" : " is-empty"}`} title={limit ? `${fmtBytes(u.storage_bytes)} of ${fmtBytes(limit)}` : undefined}>
                        {u.storage_bytes ? fmtBytes(u.storage_bytes) : "—"}
                        {overQuota && (
                          <>
                            {" "}
                            <Badge tone="bad">Over</Badge>
                          </>
                        )}
                      </td>
                      <td className="actions">
                        {u.user_id !== me && u.user_id !== "" && (
                          <span className="admin-row-actions">
                            <button
                              type="button"
                              className="admin-btn admin-btn--sm admin-btn--ghost admin-btn--icon admin-btn--quiet-danger"
                              disabled={bulk.busy.has(u.user_id)}
                              onClick={() => setDeleting([u.user_id])}
                              aria-label={`Delete ${u.display_name || u.user_id}`}
                              title={bulk.busy.get(u.user_id) === "delete" ? "Deleting…" : "Delete account…"}
                            >
                              <IconTrash />
                            </button>
                          </span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {pageCount > 1 && (
          <div className="admin-pager">
            <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" disabled={page === 0} onClick={() => setParam("page", String(page - 1), false)}>
              Previous
            </button>
            <span className="admin-note">
              Page {page + 1} of {pageCount} · {plural(shown.length, "user")}
            </span>
            <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" disabled={page >= pageCount - 1} onClick={() => setParam("page", String(page + 1), false)}>
              Next
            </button>
          </div>
        )}
      </Panel>

      <InviteLinks />

      {bulkDeny && (
        <DenyDialog
          count={bulkAvailable("reject").length}
          onCancel={() => setBulkDeny(false)}
          onConfirm={(reason) => {
            setBulkDeny(false);
            void bulk.run(bulkAvailable("reject"), "reject", { reason });
          }}
        />
      )}

      {bulkSuspend && (
        <AccountConfirmDialog
          action="suspend"
          names={bulkAvailable("suspend").map((id) => rows.find((r) => r.user_id === id)?.display_name || id)}
          onCancel={() => setBulkSuspend(false)}
          onConfirm={() => {
            setBulkSuspend(false);
            void bulk.run(bulkAvailable("suspend"), "suspend");
          }}
        />
      )}

      {deleting && (
        <DeleteUsersDialog
          users={deleting.map((id) => {
            const r = rows.find((x) => x.user_id === id);
            return { user_id: id, name: r?.display_name || id };
          })}
          onCancel={() => setDeleting(null)}
          onConfirm={() => {
            const ids = deleting;
            setDeleting(null);
            if (openUser && ids.includes(openUser)) setParam("user", null, false);
            void bulk.run(ids, "delete");
          }}
        />
      )}

      {openUser && (
        <UserDrawer
          key={openUser}
          userId={openUser}
          isAdminAccount={openUser === me}
          onClose={() => setParam("user", null, false)}
          onChanged={overview.reload}
        />
      )}
    </>
  );
}
