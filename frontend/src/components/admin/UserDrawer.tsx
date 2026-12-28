import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { adminSend, useAdminData } from "./useAdminData";
import { Badge, Drawer, Empty, ErrorBanner, SimpleTable } from "./ui";
import { SOURCE_LABEL, STATUS_LABEL, STATUS_TONE } from "./userStatus";
import { Sparkline } from "./charts";
import { fmtBytes, fmtDate, fmtDateTime, fmtDuration, fmtInt, fmtPct, fmtRelative, fmtCost, plural, ratingLabel } from "./format";
import { ACTION_LABEL, actionsFor, useUserActions, type UserAction } from "./userActions";
import { DenyDialog } from "./DenyDialog";
import { DeleteUsersDialog } from "./DeleteUsersDialog";
import { AccountConfirmDialog } from "./AccountConfirmDialog";
import { needsConfirm, type ConfirmableAction } from "./userConfirm";
import { actionText, detailText } from "./auditText";
import { jobTypeLabel } from "./jobTypes";
import { authFetch } from "../../lib/authFetch";
import { emitPendingUsersChanged } from "../../hooks/usePendingApprovals";
import type { AdminUserDetail } from "./types";
import { avatarSrc } from "../../lib/avatar";

const GB = 1024 ** 3;

/** The last 90 days as a strip of cells, filled where the account was active. */
function ActivityStrip({ days }: { days: string[] }) {
  const cells = useMemo(() => {
    const set = new Set(days);
    const out: { day: string; on: boolean }[] = [];
    const today = new Date();
    for (let i = 89; i >= 0; i--) {
      const d = new Date(today.getFullYear(), today.getMonth(), today.getDate() - i);
      const key = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
      out.push({ day: key, on: set.has(key) });
    }
    return out;
  }, [days]);
  return (
    <div className="admin-strip" role="img" aria-label={`Active on ${days.length} of the last 90 days`}>
      {cells.map((c) => (
        <span key={c.day} className={`admin-strip__cell${c.on ? " admin-strip__cell--on" : ""}`} title={`${c.day}${c.on ? " · active" : ""}`} />
      ))}
    </div>
  );
}

function LimitsEditor({ detail, onSaved }: { detail: AdminUserDetail; onSaved: () => void }) {
  const u = detail.user;
  const [storageGb, setStorageGb] = useState(u.storage_limit_bytes ? String(+(u.storage_limit_bytes / GB).toFixed(2)) : "");
  const [credits, setCredits] = useState(u.monthly_ai_credits != null ? String(u.monthly_ai_credits) : "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);

  const save = (e: React.FormEvent) => {
    e.preventDefault();
    const s = storageGb.trim() === "" ? null : Math.round(Number(storageGb) * GB);
    const t = credits.trim() === "" ? null : Math.round(Number(credits));
    if ((s != null && (!Number.isFinite(s) || s < 0)) || (t != null && (!Number.isFinite(t) || t < 0))) {
      setError("Limits must be positive numbers, or empty for the default.");
      return;
    }
    setBusy(true);
    setError(null);
    adminSend(`/api/admin/users/${encodeURIComponent(u.user_id)}/limits`, "PUT", { storage_limit_bytes: s, monthly_ai_credits: t })
      .then(() => {
        setSaved(true);
        setTimeout(() => setSaved(false), 1500);
        onSaved();
      })
      .catch((err: Error) => setError(err.message))
      .finally(() => setBusy(false));
  };

  return (
    <form className="admin-limits" onSubmit={save}>
      <label>
        <span>Storage limit (GB)</span>
        <input className="admin-input" type="number" min={0} step="0.1" value={storageGb} onChange={(e) => setStorageGb(e.target.value)} placeholder={`Default (${fmtBytes(detail.storage.limit_bytes && !u.storage_limit_bytes ? detail.storage.limit_bytes : undefined)})`} />
      </label>
      <label>
        <span>Monthly AI credits</span>
        <input className="admin-input" type="number" min={0} step="100" value={credits} onChange={(e) => setCredits(e.target.value)} placeholder="Default" />
      </label>
      <button type="submit" className="admin-btn admin-btn--sm" disabled={busy}>
        {busy ? "Saving…" : saved ? "Saved" : "Save limits"}
      </button>
      <span className="admin-note">Empty means the deployment default. 0 credits means unlimited; 1,000 credits are {fmtCost(1_000_000)}.</span>
      {error && <ErrorBanner message={error} />}
    </form>
  );
}

function DangerZone({ userId, name, onDeleted }: { userId: string; name: string; onDeleted: () => void }) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [exporting, setExporting] = useState(false);

  const exportData = () => {
    setExporting(true);
    setError(null);
    authFetch(`/api/admin/users/${encodeURIComponent(userId)}/export`, { credentials: "include" })
      .then(async (r) => {
        if (!r.ok) throw new Error((await r.json().catch(() => null))?.error ?? `HTTP ${r.status}`);
        const blob = await r.blob();
        const url = URL.createObjectURL(blob);
        const a = document.createElement("a");
        a.href = url;
        a.download = `amberglow-export-${userId.replace(/[^A-Za-z0-9._-]+/g, "_")}.json`;
        a.click();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
      })
      .catch((e: Error) => setError(e.message))
      .finally(() => setExporting(false));
  };

  const del = () => {
    setBusy(true);
    setError(null);
    adminSend(`/api/admin/users/${encodeURIComponent(userId)}?confirm=${encodeURIComponent(userId)}`, "DELETE")
      .then(() => {
        emitPendingUsersChanged();
        onDeleted();
      })
      .catch((e: Error) => setError(e.message))
      .finally(() => setBusy(false));
  };

  return (
    <div className="admin-danger">
      <div className="admin-toolbar">
        <button type="button" className="admin-btn admin-btn--sm" onClick={exportData} disabled={exporting}>
          {exporting ? "Exporting…" : "Export data (JSON)"}
        </button>
        <button type="button" className="admin-btn admin-btn--sm admin-btn--danger-ghost" onClick={() => setOpen(true)} disabled={busy}>
          {busy ? "Deleting…" : "Delete account…"}
        </button>
      </div>
      {open && (
        <DeleteUsersDialog
          users={[{ user_id: userId, name }]}
          onCancel={() => setOpen(false)}
          onConfirm={() => {
            setOpen(false);
            del();
          }}
        />
      )}
      {error && <ErrorBanner message={error} />}
    </div>
  );
}

export default function UserDrawer({ userId, isAdminAccount, onClose, onChanged }: { userId: string; isAdminAccount: boolean; onClose: () => void; onChanged: () => void }) {
  const { data: d, error, loading, reload } = useAdminData<AdminUserDetail>(`/api/admin/users/${encodeURIComponent(userId)}/detail`);
  const actions = useUserActions(() => {
    reload();
    onChanged();
  });
  const [denying, setDenying] = useState(false);
  const [confirming, setConfirming] = useState<ConfirmableAction | null>(null);

  const u = d?.user;
  const act = (a: UserAction) => {
    if (a === "reject") setDenying(true);
    else if (needsConfirm(a)) setConfirming(a);
    else void actions.run([userId], a);
  };
  const available = u ? actionsFor(u.status).filter((a) => !isAdminAccount || a === "approve") : [];
  if (u && !isAdminAccount && u.status === "approved") available.push("revoke-sessions");

  return (
    <Drawer
      title={
        <span className="admin-drawer__who">
          {u?.avatar_url ? <img src={avatarSrc(u.avatar_url)} alt="" referrerPolicy="no-referrer" /> : null}
          <span>
            {u?.display_name || userId}
            {u?.display_name && <small>{userId}</small>}
          </span>
        </span>
      }
      onClose={onClose}
    >
      {error && <ErrorBanner message={error} onRetry={reload} />}
      {!d && loading && <Empty>Loading…</Empty>}
      {d && u && (
        <>
          <section className="admin-drawer__section">
            <div className="admin-toolbar">
              <Badge tone={STATUS_TONE[u.status] ?? "neutral"}>{STATUS_LABEL[u.status] ?? u.status}</Badge>
              {isAdminAccount && <Badge tone="info">Admin</Badge>}
              {/* The actions stand apart from the status chips, on the far
                  side, so a red "Suspend" never reads as a state. */}
              {available.length > 0 && (
                <div className="admin-drawer__actions" role="group" aria-label="Account actions">
                  {available.map((a) => (
                    <button
                      key={a}
                      type="button"
                      className={`admin-btn admin-btn--sm${a === "approve" || a === "unsuspend" ? " admin-btn--primary" : a === "suspend" ? " admin-btn--danger-ghost" : ""}`}
                      onClick={() => act(a)}
                      disabled={actions.busy.has(userId)}
                    >
                      {actions.busy.get(userId) === a ? ACTION_LABEL[a].busy : `${ACTION_LABEL[a].verb}${a === "reject" || needsConfirm(a) ? "…" : ""}`}
                    </button>
                  ))}
                </div>
              )}
            </div>
            {actions.error && <ErrorBanner message={actions.error} />}
            <dl className="admin-dl">
              <dt>Email</dt>
              <dd>{u.email || "—"}</dd>
              <dt>Signed up</dt>
              <dd>
                {fmtRelative(u.created_at) === fmtDate(u.created_at) ? fmtDate(u.created_at) : `${fmtRelative(u.created_at)} · ${fmtDateTime(u.created_at)}`}
              </dd>
              <dt>How they joined</dt>
              <dd>
                {u.signup_source ? SOURCE_LABEL[u.signup_source] ?? u.signup_source : "Unknown (before tracking)"}
                {u.signup_invite_label ? ` · “${u.signup_invite_label}”` : ""}
              </dd>
              {u.provider_created_at && (
                <>
                  <dt>Sign-in account</dt>
                  <dd>created {fmtDate(u.provider_created_at)}</dd>
                </>
              )}
              {u.approved_at && (
                <>
                  <dt>Approved</dt>
                  <dd>{fmtDate(u.approved_at)}</dd>
                </>
              )}
              {u.rejected_at && (
                <>
                  <dt>Denied</dt>
                  <dd>
                    {fmtDateTime(u.rejected_at)}
                    {u.deny_reason ? ` · “${u.deny_reason}”` : ""}
                  </dd>
                </>
              )}
              {u.suspended_at && (
                <>
                  <dt>Suspended</dt>
                  <dd>{fmtDateTime(u.suspended_at)}</dd>
                </>
              )}
              <dt>Last active</dt>
              <dd>{u.last_seen_at ? `${fmtRelative(u.last_seen_at)} · ${fmtDateTime(u.last_seen_at)}` : "Never"}</dd>
            </dl>
          </section>

          <section className="admin-drawer__section">
            <h3>Activity · last 90 days</h3>
            <ActivityStrip days={d.activity_days} />
            <div className="admin-note">Active on {plural(d.activity_days.length, "day")}.</div>
          </section>

          <section className="admin-drawer__section">
            <h3>Usage and limits</h3>
            <dl className="admin-dl">
              <dt>Storage</dt>
              <dd>
                {d.storage.limit_bytes
                  ? `${fmtBytes(d.storage.used_bytes)} of ${fmtBytes(d.storage.limit_bytes)} (${fmtPct(d.storage.percent_used / 100)})`
                  : `${fmtBytes(d.storage.used_bytes)}, no limit`}{" "}
                · {plural(d.storage.document_count, "paper")}
                {d.storage.trash_bytes > 0 ? ` · ${fmtBytes(d.storage.trash_bytes)} in trash` : ""}
              </dd>
              <dt>AI credits this month</dt>
              <dd>
                {fmtInt(d.ai_credits.used_credits)}
                {d.ai_credits.limit_credits > 0 ? ` of ${fmtInt(d.ai_credits.limit_credits)} (${fmtPct(d.ai_credits.fraction)})` : " · no limit"}
                {` · ${fmtCost(d.ai_credits.used_credits * 1000)}`}
                {d.ai_credits.exhausted && (
                  <>
                    {" "}
                    <span title="Too few credits are left for one more answer, so the account counts as used up until the month renews.">
                      <Badge tone="bad">Used up</Badge>
                    </span>
                    {d.ai_credits.limit_credits > 0 && d.ai_credits.used_credits < d.ai_credits.limit_credits && (
                      <span className="admin-note"> (less than one answer left)</span>
                    )}
                  </>
                )}
                {!d.ai_credits.exhausted && d.ai_credits.warn && (
                  <>
                    {" "}
                    <Badge tone="warn">Near limit</Badge>
                  </>
                )}
              </dd>
              <dt>Weekly tokens</dt>
              <dd className="admin-dl__chart">
                <Sparkline values={d.weekly_usage.map((w) => w.tokens)} width={200} height={32} label="Tokens per week, last 12 weeks" />
                <span className="admin-note">{fmtCost(d.weekly_usage.reduce((a, w) => a + w.cost_micros, 0))} over 12 weeks</span>
              </dd>
              <dt>Collections</dt>
              <dd>
                {fmtInt(d.collections)} owned · member of {fmtInt(d.shared_with_them)} shared
              </dd>
              <dt>Connected tools</dt>
              <dd>
                {d.extension_tokens.length} browser extension key{d.extension_tokens.length === 1 ? "" : "s"}
                {d.extension_tokens[0]?.last_used_at ? ` (last used ${fmtRelative(d.extension_tokens[0].last_used_at)})` : ""} · {d.bib_feeds} bibliography feed{d.bib_feeds === 1 ? "" : "s"}
              </dd>
            </dl>
            <LimitsEditor key={`${u.storage_limit_bytes}-${u.monthly_ai_credits}`} detail={d} onSaved={() => { reload(); onChanged(); }} />
          </section>

          <section className="admin-drawer__section">
            <h3>Recent answers</h3>
            <p className="admin-note">Outcomes only. What was asked is never shown here.</p>
            <SimpleTable
              head={[{ label: "When" }, { label: "Outcome" }, { label: "Time", num: true }, { label: "Citations", num: true }, { label: "Rating" }]}
              rows={d.recent_conversations.map((c) => [
                <span title={new Date(c.created_at).toLocaleString()}>{fmtRelative(c.created_at)}</span>,
                c.error ? <Badge tone="bad">Failed</Badge> : c.citations_kept === 0 ? <Badge tone="warn">No citation</Badge> : <Badge tone="good">Answered</Badge>,
                c.duration_ms ? fmtDuration(c.duration_ms) : "—",
                c.citations_kept ?? "—",
                ratingLabel(c.feedback),
              ])}
              limit={5}
              empty="No conversations yet."
            />
          </section>

          {d.failed_jobs.length > 0 && (
            <section className="admin-drawer__section">
              <h3>Failed jobs</h3>
              <SimpleTable
                head={[{ label: "Type" }, { label: "Error" }, { label: "When" }]}
                rows={d.failed_jobs.map((j) => [jobTypeLabel(j.type), <span className="admin-cell-title" title={j.error} style={{ maxWidth: "20rem" }}>{j.error || "—"}</span>, fmtRelative(j.updated_at)])}
              />
            </section>
          )}

          <section className="admin-drawer__section">
            <h3>Admin actions</h3>
            {d.actions.length === 0 ? (
              <Empty>None recorded.</Empty>
            ) : (
              <ul className="admin-timeline">
                {d.actions.map((a) => (
                  <li key={a.id}>
                    <span title={detailText(a.detail) || undefined}>{actionText(a.action)}</span>{" "}
                    <span className="admin-note">{a.actor ? `by ${a.actor} · ` : ""}{fmtDateTime(a.created_at)}</span>
                  </li>
                ))}
              </ul>
            )}
            <Link to={`/console/audit?target=${encodeURIComponent(userId)}`} className="admin-link" onClick={onClose}>
              Full log for this account
            </Link>
          </section>

          {!isAdminAccount && (
            <section className="admin-drawer__section">
              <h3>Data</h3>
              <DangerZone
                userId={userId}
                name={u.display_name || userId}
                onDeleted={() => {
                  onChanged();
                  onClose();
                }}
              />
            </section>
          )}
        </>
      )}
      {confirming && (
        <AccountConfirmDialog
          action={confirming}
          names={[u?.display_name || userId]}
          onCancel={() => setConfirming(null)}
          onConfirm={() => {
            setConfirming(null);
            void actions.run([userId], confirming);
          }}
        />
      )}
      {denying && (
        <DenyDialog
          count={1}
          onCancel={() => setDenying(false)}
          onConfirm={(reason) => {
            setDenying(false);
            void actions.run([userId], "reject", { reason });
          }}
        />
      )}
    </Drawer>
  );
}
