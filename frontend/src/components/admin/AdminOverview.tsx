import { useMemo } from "react";
import { Link } from "react-router-dom";
import { ResponsiveContainer, LineChart, Line, XAxis, YAxis, CartesianGrid, Tooltip } from "recharts";
import { useAdminData } from "./useAdminData";
import { hasAdminAnalytics } from "../../ext";
import { Badge, Delta, ErrorBanner, Grid, Kpi, LastUpdated, PageHeader, Panel, RefreshButton, SectionTitle, Empty, type Tone } from "./ui";
import { ChartTooltip, Legend, Sparkline } from "./charts";
import { SERIES, axis, grid } from "./chartTokens";
import { apiErrorTone, top1Tone, weakRateTone, TONE_WORD } from "./health";
import { fillDays, fmtBucket, fmtCompact, fmtDuration, fmtDurationTick, fmtInt, fmtPct, fmtScore, median, relChange, sum } from "./format";
import UpkeepPanel, { type MetadataQueue } from "./AdminUpkeep";
import PdfTimingPanel from "./PdfTimingPanel";
import type { RunState } from "./useJob";
import type { Attention, DashboardStats, MetadataStats, RagDashboard, UpstreamDashboard, UsageDashboard } from "./types";

interface AttentionItem {
  tone: Tone;
  text: string;
  detail?: string;
  to: string;
  action: string;
}

/** Median of per-event durations grouped by UTC day. */
function dailyMedians(points: { timestamp: string; duration_ms: number }[], days: number) {
  const byDay = new Map<string, number[]>();
  for (const p of points) {
    const k = p.timestamp.slice(0, 10);
    byDay.set(k, [...(byDay.get(k) ?? []), p.duration_ms]);
  }
  return fillDays([], days).map(({ date }) => ({ date, median: median(byDay.get(date) ?? []) }));
}

const REFRESH_MS = 120_000;

// Retrieval, external-API and AI-usage figures come from the deployment's
// analytics pages (ext.tsx: adminPages); without them those tiles are left out.
const analytics = hasAdminAnalytics();
// Queue and breaker problems are detailed on the reliability page when there
// is one, and on the ingest page otherwise.
const reliabilityPage = analytics ? "/console/reliability" : "/console/ingest";

export default function AdminOverview() {
  // The overview is the page left open on a second screen, so it refreshes
  // itself; the stamp in the header says how fresh it is.
  const poll = { pollMs: REFRESH_MS };
  const stats = useAdminData<DashboardStats>("/api/admin/stats", poll);
  const rag = useAdminData<RagDashboard>(analytics ? "/api/admin/rag-metrics?window_days=7" : null, poll);
  const upstream = useAdminData<UpstreamDashboard>(analytics ? "/api/admin/upstream-metrics?window_days=1" : null, poll);
  const usage = useAdminData<UsageDashboard>(analytics ? "/api/admin/ai-usage?weeks=2" : null, poll);
  const pending = useAdminData<{ count: number }>("/api/admin/pending-users/count", poll);
  const meta = useAdminData<MetadataStats>("/api/admin/metadata-stats", poll);
  const health = useAdminData<Attention>("/api/admin/attention", poll);
  const backfill = useAdminData<MetadataQueue>("/api/admin/backfill-metadata", poll);
  const refresh = useAdminData<RunState>("/api/admin/refresh-metadata", poll);
  const reloadAll = () => [stats, rag, upstream, usage, pending, meta, health, backfill, refresh].forEach((d) => d.reload());

  const s = stats.data;
  const activity = useMemo(() => {
    if (!s) return null;
    const conv = fillDays(s.daily_conversations, 30);
    const up = fillDays(s.daily_uploads, 30);
    const rows = conv.map((c, i) => ({ date: c.date, conversations: c.count, uploads: up[i].count }));
    const last = (xs: number[], from: number, to: number) => sum(xs.slice(xs.length - to, xs.length - from));
    const convCounts = conv.map((c) => c.count);
    const upCounts = up.map((u) => u.count);
    return {
      rows,
      conv7: last(convCounts, 0, 7),
      convPrev7: last(convCounts, 7, 14),
      up7: last(upCounts, 0, 7),
      upPrev7: last(upCounts, 7, 14),
      convCounts,
      upCounts,
    };
  }, [s]);

  const answerTimes = useMemo(() => (s ? dailyMedians(s.daily_query_duration, 30) : []), [s]);
  const answer7 = useMemo(() => {
    if (!s) return { cur: null as number | null, prev: null as number | null };
    const now = Date.now();
    const day = 86_400_000;
    const inRange = (from: number, to: number) =>
      s.daily_query_duration.filter((p) => {
        const t = now - new Date(p.timestamp).getTime();
        return t >= from * day && t < to * day;
      }).map((p) => p.duration_ms);
    return { cur: median(inRange(0, 7)), prev: median(inRange(7, 14)) };
  }, [s]);

  const tokens = useMemo(() => {
    const u = usage.data;
    if (!u) return null;
    const week = (i: number) => sum(u.users.map((x) => x.weeks[i]?.total_tokens ?? 0));
    const n = u.weeks.length;
    const daily = u.daily.map((d) => d.input_tokens + d.output_tokens);
    return { cur: week(n - 1), prev: n > 1 ? week(n - 2) : null, daily: daily.slice(-14) };
  }, [usage.data]);

  const r = rag.data;
  const up = upstream.data;
  const pendingCount = pending.data?.count ?? 0;

  const attention = useMemo(() => {
    const items: AttentionItem[] = [];
    if (pendingCount > 0)
      items.push({
        tone: "warn",
        text: `${pendingCount} account${pendingCount === 1 ? " is" : "s are"} waiting for approval`,
        detail: "New users cannot use the app until approved.",
        to: "/console/users",
        action: "Review",
      });
    if (up && up.total_requests > 0) {
      const tone = apiErrorTone(up.error_rate, up.total_requests);
      if (tone !== "good") {
        const worst = [...up.by_api].sort((a, b) => b.error_rate - a.error_rate)[0];
        items.push({
          tone,
          text: `${fmtPct(up.error_rate, 1)} of external API calls failed in the last 24 h`,
          detail: worst ? `Worst: ${worst.api} (${fmtPct(worst.error_rate)} of ${fmtInt(worst.count)} calls)` : undefined,
          to: "/console/upstream-metrics",
          action: "Inspect",
        });
      }
    }
    if (r && r.summary.scored_count > 0) {
      const tone = weakRateTone(r.summary.weak_rate, r.summary.scored_count);
      if (tone !== "good")
        items.push({
          tone,
          text: `${fmtPct(r.summary.weak_rate)} of questions this week found no relevant source`,
          detail: `Their best source scored under the ${r.relevance_threshold} relevance threshold.`,
          to: "/console/rag-metrics",
          action: "Inspect",
        });
    }
    const h = health.data;
    if (h) {
      if (h.overdue_users > 0)
        items.push({ tone: "bad", text: `${fmtInt(h.overdue_users)} signup${h.overdue_users === 1 ? " has" : "s have"} waited more than 30 minutes`, detail: "They can’t use the app until an administrator approves them.", to: "/console/users?show=pending", action: "Review" });
      if (h.stalled_queues > 0)
        items.push({ tone: "bad", text: `${fmtInt(h.stalled_queues)} background queue${h.stalled_queues === 1 ? " is" : "s are"} not draining`, detail: "The oldest item has waited more than 30 minutes; check the workers.", to: reliabilityPage, action: "Inspect" });
      if (h.open_breakers > 0)
        items.push({ tone: "warn", text: `${fmtInt(h.open_breakers)} upstream API${h.open_breakers === 1 ? " is" : "s are"} being skipped after repeated failures`, detail: "Lookups against it fail fast until the breaker closes.", to: reliabilityPage, action: "Inspect" });
      if (h.failed_jobs_24h > 0)
        items.push({ tone: "warn", text: `${fmtInt(h.failed_jobs_24h)} background job${h.failed_jobs_24h === 1 ? "" : "s"} failed in the last 24 hours`, to: "/console/ingest", action: "Review" });
      if (h.over_budget && analytics) items.push({ tone: "bad", text: "AI spend is projected to exceed this month's budget", to: reliabilityPage, action: "Inspect" });
      if (h.users_over_quota > 0)
        items.push({ tone: "warn", text: `${fmtInt(h.users_over_quota)} account${h.users_over_quota === 1 ? " is" : "s are"} over their storage limit`, detail: "They can’t upload until they free space or you raise their limit.", to: analytics ? reliabilityPage : "/console/users?sort=storage", action: "Inspect" });
    }
    for (const [job, name] of [[backfill.data, "metadata backfill"], [refresh.data, "citation refresh"]] as const) {
      if (job?.status === "interrupted")
        items.push({ tone: "warn", text: `The last ${name} was interrupted`, detail: "Its server restarted mid-run. It picks up at the next scheduled run, or run it now.", to: "/console/maintenance", action: "Open" });
    }
    if (meta.data && meta.data.total > 0) {
      const lacking = meta.data.no_doi + meta.data.incomplete_metadata;
      if (lacking > 0)
        items.push({
          tone: "info",
          text: `${fmtInt(lacking)} of ${fmtInt(meta.data.total)} papers lack complete metadata`,
          detail: backfill.data?.schedule?.enabled ? "The scheduled metadata backfill fills in what the sources know." : "Automatic metadata backfills are off; a run may fill some of them in.",
          to: "/console/library-health",
          action: "Open",
        });
    }
    return items;
  }, [pendingCount, up, r, meta.data, health.data, backfill.data, refresh.data]);

  const loadingAny = stats.loading || rag.loading || upstream.loading || pending.loading || meta.loading;

  const ragTone = r ? top1Tone(r.summary.median_top1, r.relevance_threshold, r.summary.scored_count) : undefined;
  const weakTone = r ? weakRateTone(r.summary.weak_rate, r.summary.scored_count) : undefined;
  const apiTone = up ? apiErrorTone(up.error_rate, up.total_requests) : undefined;

  return (
    <>
      <PageHeader
        title="Overview"
        description="What needs attention, and how the deployment is doing this week. Refreshes every two minutes."
        actions={
          <div className="admin-toolbar">
            <LastUpdated at={stats.updatedAt} />
            <RefreshButton onClick={reloadAll} loading={loadingAny} />
          </div>
        }
      />
      {stats.error && <ErrorBanner message={stats.error} onRetry={stats.reload} />}

      <Panel title="Needs attention">
        {loadingAny && attention.length === 0 ? (
          <div className="admin-note">Checking…</div>
        ) : attention.length === 0 ? (
          <div className="admin-allclear">
            No pending approvals, API failures or retrieval problems right now.
          </div>
        ) : (
          <div className="admin-attention">
            {attention.map((a) => (
              <Link key={a.text} to={a.to} className="admin-attention__item">
                <Badge tone={a.tone}>{a.tone === "info" ? "Info" : a.tone === "bad" ? "Act" : "Check"}</Badge>
                <span className="admin-attention__text">
                  {a.text}
                  {a.detail && <small>{a.detail}</small>}
                </span>
                <span className="admin-attention__go">{a.action}</span>
              </Link>
            ))}
          </div>
        )}
      </Panel>

      <SectionTitle>Usage · last 7 days</SectionTitle>
      <Grid cols={analytics ? 4 : 3}>
        <Kpi
          label="Users"
          loading={stats.loading}
          value={fmtInt(s?.total_users)}
          to="/console/users"
          foot={pendingCount > 0 ? <Badge tone="warn">{pendingCount} pending</Badge> : "All approved"}
        />
        <Kpi
          label="Conversations"
          loading={stats.loading}
          value={fmtInt(activity?.conv7)}
          foot={<>{activity && <Delta change={relChange(activity.conv7, activity.convPrev7)} goodWhen="neutral" />} · {fmtInt(s?.total_conversations)} all-time</>}
        >
          {activity && <div className="admin-kpi__spark"><Sparkline values={activity.convCounts.slice(-14)} label="Conversations per day, last 14 days" /></div>}
        </Kpi>
        <Kpi
          label="Uploads"
          loading={stats.loading}
          value={fmtInt(activity?.up7)}
          foot={<>{activity && Number.isFinite(relChange(activity.up7, activity.upPrev7) ?? NaN) && <><Delta change={relChange(activity.up7, activity.upPrev7)} goodWhen="neutral" /> · </>}{fmtInt(s?.total_documents)} in library</>}
        >
          {activity && <div className="admin-kpi__spark"><Sparkline values={activity.upCounts.slice(-14)} color="var(--viz-2)" label="Uploads per day, last 14 days" /></div>}
        </Kpi>
        {analytics && (
        <Kpi
          label="AI tokens this week"
          loading={usage.loading}
          value={tokens ? fmtCompact(tokens.cur) : "—"}
          to="/console/ai-usage"
          foot={tokens && <Delta change={relChange(tokens.cur, tokens.prev)} goodWhen="neutral" suffix="vs last week" />}
        >
          {tokens && <div className="admin-kpi__spark"><Sparkline values={tokens.daily} color="var(--viz-3)" label="Tokens per day, last 14 days" /></div>}
        </Kpi>
        )}
      </Grid>

      <SectionTitle>Quality &amp; reliability</SectionTitle>
      <Grid cols={analytics ? 4 : 2}>
        {analytics && (
        <>
        <Kpi
          label="Retrieval relevance"
          title="Median rerank score of each question's best source, last 7 days"
          loading={rag.loading}
          to="/console/rag-metrics"
          value={r && r.summary.scored_count > 0 ? fmtScore(r.summary.median_top1) : "—"}
          tone={ragTone}
          toneLabel={ragTone ? TONE_WORD[ragTone] : undefined}
          foot={r ? `median best-source score · ${fmtInt(r.summary.query_count)} questions` : null}
        />
        <Kpi
          label="Questions without a relevant source"
          loading={rag.loading}
          to="/console/rag-metrics"
          value={r && r.summary.scored_count > 0 ? fmtPct(r.summary.weak_rate) : "—"}
          tone={weakTone}
          toneLabel={weakTone ? TONE_WORD[weakTone] : undefined}
          foot={r?.previous ? <Delta change={relChange(r.summary.weak_rate, r.previous.weak_rate)} goodWhen="down" /> : "best source under the threshold"}
        />
        </>
        )}
        <Kpi
          label="Answer time"
          title="Median time to produce an answer, last 7 days"
          loading={stats.loading}
          value={fmtDuration(answer7.cur)}
          foot={<><Delta change={answer7.cur != null ? relChange(answer7.cur, answer7.prev) : null} goodWhen="down" /> median</>}
        />
        {analytics && (
        <Kpi
          label="External API failures"
          title="Share of third-party API calls that did not return 2xx, last 24 hours"
          loading={upstream.loading}
          to="/console/upstream-metrics"
          value={up && up.total_requests > 0 ? fmtPct(up.error_rate, 1) : "—"}
          tone={apiTone}
          toneLabel={apiTone ? TONE_WORD[apiTone] : undefined}
          foot={up ? `${fmtInt(up.total_requests)} calls in 24 h` : null}
        />
        )}
      </Grid>

      <UpkeepPanel meta={backfill.data} refresh={refresh.data} loading={backfill.loading || refresh.loading} />

      <SectionTitle>Trends · last 30 days</SectionTitle>
      <Grid cols={2}>
        <Panel title="Activity" description="Conversations started and papers uploaded per day.">
          {!activity ? (
            <Empty>{stats.loading ? "Loading…" : "No data"}</Empty>
          ) : (
            <>
              <Legend items={[{ label: "Conversations", color: SERIES[0], line: true }, { label: "Uploads", color: SERIES[1], line: true }]} />
              <div className="admin-chart">
                <ResponsiveContainer width="100%" height={220}>
                  <LineChart data={activity.rows} margin={{ top: 8, right: 8, bottom: 0, left: -18 }}>
                    <CartesianGrid {...grid} />
                    <XAxis dataKey="date" {...axis} tickFormatter={(v: string) => fmtBucket(v)} minTickGap={28} />
                    <YAxis {...axis} allowDecimals={false} width={44} />
                    <Tooltip content={<ChartTooltip formatLabel={(l) => fmtBucket(l)} format={(v) => fmtInt(v)} />} />
                    <Line type="monotone" dataKey="conversations" name="Conversations" stroke={SERIES[0]} strokeWidth={2} dot={false} activeDot={{ r: 4 }} />
                    <Line type="monotone" dataKey="uploads" name="Uploads" stroke={SERIES[1]} strokeWidth={2} dot={false} activeDot={{ r: 4 }} />
                  </LineChart>
                </ResponsiveContainer>
              </div>
            </>
          )}
        </Panel>

        <Panel title="Answer time" description="Median time from question to finished answer, per day.">
          {answerTimes.every((d) => d.median == null) ? (
            <Empty>{stats.loading ? "Loading…" : "No answers in the last 30 days"}</Empty>
          ) : (
            <div className="admin-chart">
              <ResponsiveContainer width="100%" height={244}>
                <LineChart data={answerTimes} margin={{ top: 8, right: 8, bottom: 0, left: -10 }}>
                  <CartesianGrid {...grid} />
                  <XAxis dataKey="date" {...axis} tickFormatter={(v: string) => fmtBucket(v)} minTickGap={28} />
                  <YAxis {...axis} width={48} tickFormatter={fmtDurationTick} />
                  <Tooltip content={<ChartTooltip formatLabel={(l) => fmtBucket(l)} format={(v) => fmtDuration(v)} />} />
                  <Line type="monotone" dataKey="median" name="Median" stroke={SERIES[0]} strokeWidth={2} dot={{ r: 2.5, strokeWidth: 0, fill: SERIES[0] }} activeDot={{ r: 4 }} connectNulls />
                </LineChart>
              </ResponsiveContainer>
            </div>
          )}
        </Panel>
      </Grid>

      <PdfTimingPanel stats={s} loading={stats.loading} />

      {s && (
        <div className="admin-note">
          Library: {fmtInt(s.total_documents)} documents · {fmtCompact(s.total_chunks)} indexed chunks · {fmtInt(s.shared_collection_count)} shared collections.
        </div>
      )}
    </>
  );
}
