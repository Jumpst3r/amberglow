import { useMemo } from "react";
import { Link } from "react-router-dom";
import { ResponsiveContainer, LineChart, Line, XAxis, YAxis, CartesianGrid, Tooltip } from "recharts";
import { useAdminData } from "./useAdminData";
import { hasAdminAnalytics } from "../../ext";
import { Badge, Delta, ErrorBanner, Grid, Kpi, LastUpdated, PageHeader, Panel, RefreshButton, SectionTitle, Empty } from "./ui";
import { ChartTooltip, Legend, Sparkline } from "./charts";
import { SERIES, axis, durationAxis, grid } from "./chartTokens";
import { apiErrorTone, top1Tone, weakRateTone, TONE_WORD } from "./health";
import { fillDays, fmtBucket, fmtCompact, fmtDuration, fmtDurationTick, fmtInt, fmtScore, fmtShare, median, plural, relChange, sum } from "./format";
import UpkeepPanel, { type MetadataQueue } from "./AdminUpkeep";
import PdfTimingPanel from "./PdfTimingPanel";
import type { RunState } from "./useJob";
import { attentionItems } from "./overviewAttention";
import type { Attention, DashboardStats, RagDashboard, UpstreamDashboard, UsageDashboard } from "./types";

/** Median of per-event durations grouped by UTC day. */
function dailyMedians(points: { timestamp: string; duration_ms: number }[], days: number) {
  const byDay = new Map<string, number[]>();
  for (const p of points) {
    const k = p.timestamp.slice(0, 10);
    byDay.set(k, [...(byDay.get(k) ?? []), p.duration_ms]);
  }
  return fillDays([], days).map(({ date }) => ({ date, median: median(byDay.get(date) ?? []) }));
}

/** A 7-day count against the 7 days before it, then the all-time figure. */
function WeekFoot({ cur, prev, total }: { cur: number; prev: number; total: string }) {
  return (
    <>
      {prev > 0 && <Delta change={relChange(cur, prev)} goodWhen="neutral" suffix="vs the week before" sample={prev} was={`${fmtInt(prev)} the week before`} />}
      <span>{total}</span>
    </>
  );
}

const REFRESH_MS = 120_000;

// Retrieval, external-API and AI-usage figures come from the deployment's
// analytics pages (ext.tsx: adminPages); without them those tiles are left out.
const analytics = hasAdminAnalytics();

export default function AdminOverview() {
  // The overview is the page left open on a second screen, so it refreshes
  // itself; the stamp in the header says how fresh it is.
  const poll = { pollMs: REFRESH_MS };
  const stats = useAdminData<DashboardStats>("/api/admin/stats", poll);
  const rag = useAdminData<RagDashboard>(analytics ? "/api/admin/rag-metrics?window_days=7" : null, poll);
  const upstream = useAdminData<UpstreamDashboard>(analytics ? "/api/admin/upstream-metrics?window_days=1" : null, poll);
  const usage = useAdminData<UsageDashboard>(analytics ? "/api/admin/ai-usage?weeks=2" : null, poll);
  const health = useAdminData<Attention>("/api/admin/attention", poll);
  const backfill = useAdminData<MetadataQueue>("/api/admin/backfill-metadata", poll);
  const refresh = useAdminData<RunState>("/api/admin/refresh-metadata", poll);
  const sources = [
    { name: "usage figures", d: stats },
    { name: "alerts", d: health },
    { name: "retrieval quality", d: rag },
    { name: "external API calls", d: upstream },
    { name: "AI usage", d: usage },
    { name: "the metadata backfill", d: backfill },
    { name: "the citation refresh", d: refresh },
  ];
  const reloadAll = () => sources.forEach(({ d }) => d.reload());
  const failedSources = sources.filter(({ d }) => d.error);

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
    if (!s) return { cur: null as number | null, prev: null as number | null, prevCount: 0 };
    const now = Date.now();
    const day = 86_400_000;
    const inRange = (from: number, to: number) =>
      s.daily_query_duration.filter((p) => {
        const t = now - new Date(p.timestamp).getTime();
        return t >= from * day && t < to * day;
      }).map((p) => p.duration_ms);
    const before = inRange(7, 14);
    return { cur: median(inRange(0, 7)), prev: median(before), prevCount: before.length };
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
  const pendingCount = health.data?.pending_users ?? 0;

  const attention = useMemo(
    () => attentionItems({ health: health.data, upstream: up, rag: r, backfill: backfill.data, refresh: refresh.data, analytics }),
    [up, r, health.data, backfill.data, refresh.data],
  );

  const loadingAny = sources.some(({ d }) => d.loading);
  const checking = (health.loading && !health.data) || (rag.loading && !r) || (upstream.loading && !up);

  const ragTone = r ? top1Tone(r.summary.median_top1, r.relevance_threshold, r.summary.scored_count) : undefined;
  const weakTone = r ? weakRateTone(r.summary.weak_rate, r.summary.scored_count) : undefined;
  const apiTone = up ? apiErrorTone(up.error_rate, up.total_requests) : undefined;

  // "All clear" is only true when every source the list reads has loaded.
  const unchecked = [upstream, rag, backfill, refresh].some((d) => d.error && !d.data);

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
      {failedSources.length > 0 && (
        <ErrorBanner message={`${failedSources.map((f) => f.name).join(", ")} (${failedSources[0].d.error})`} onRetry={() => failedSources.forEach(({ d }) => d.reload())} />
      )}

      <Panel title="Needs attention">
        {attention.length === 0 ? (
          checking ? (
            <div className="admin-note">Checking…</div>
          ) : !health.data ? (
            <div className="admin-note">Couldn’t check. Retry above.</div>
          ) : unchecked ? (
            <div className="admin-note">Nothing found so far, but some checks couldn’t load. Retry above.</div>
          ) : (
            <div className="admin-allclear">
              <Badge tone="good">All clear</Badge> Nothing needs you right now.
            </div>
          )
        ) : (
          <div className="admin-attention">
            {attention.map((a) => (
              <Link key={a.text} to={a.to} className="admin-attention__item">
                <Badge tone={a.tone}>{a.tone === "bad" ? "Act" : "Check"}</Badge>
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
          loading={stats.loading && !stats.data}
          value={fmtInt(s?.total_users)}
          to="/console/users"
          foot={health.data && (pendingCount > 0 ? `${fmtInt(pendingCount)} more waiting for approval` : "none waiting for approval")}
        />
        <Kpi
          label="Conversations"
          loading={stats.loading && !stats.data}
          value={fmtInt(activity?.conv7)}
          to={analytics ? "/console/engagement" : undefined}
          foot={activity && <WeekFoot cur={activity.conv7} prev={activity.convPrev7} total={`${fmtInt(s?.total_conversations)} all-time`} />}
        >
          {activity && <div className="admin-kpi__spark"><Sparkline values={activity.convCounts.slice(-14)} label="Conversations per day, last 14 days" /></div>}
        </Kpi>
        <Kpi
          label="Uploads"
          loading={stats.loading && !stats.data}
          value={fmtInt(activity?.up7)}
          foot={activity && <WeekFoot cur={activity.up7} prev={activity.upPrev7} total={`${fmtInt(s?.total_documents)} in library`} />}
        >
          {activity && <div className="admin-kpi__spark"><Sparkline values={activity.upCounts.slice(-14)} color="var(--viz-2)" label="Uploads per day, last 14 days" /></div>}
        </Kpi>
        {analytics && (
        <Kpi
          label="AI tokens this week"
          loading={usage.loading && !usage.data}
          value={tokens ? fmtCompact(tokens.cur) : "—"}
          to="/console/ai-usage"
          foot={tokens && (tokens.prev ? `${fmtCompact(tokens.prev)} in all of last week` : "none last week")}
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
          loading={rag.loading && !rag.data}
          to="/console/quality?view=retrieval&days=7"
          value={r && r.summary.scored_count > 0 ? fmtScore(r.summary.median_top1) : "—"}
          tone={ragTone}
          toneLabel={ragTone ? TONE_WORD[ragTone] : undefined}
          foot={r ? `median best-source score, ${plural(r.summary.query_count, "question")}` : null}
        />
        <Kpi
          label="No relevant source"
          title="Share of questions whose best source scored under the relevance threshold, last 7 days"
          loading={rag.loading && !rag.data}
          to="/console/quality?view=retrieval&days=7"
          value={r ? fmtShare(r.summary.weak_count, r.summary.scored_count) : "—"}
          tone={weakTone}
          toneLabel={weakTone ? TONE_WORD[weakTone] : undefined}
          foot={r && (r.previous && r.previous.scored_count > 0 ? `of questions · ${fmtShare(r.previous.weak_count, r.previous.scored_count)} the week before` : "of questions")}
        />
        </>
        )}
        <Kpi
          label="Median answer time"
          title="From question to finished answer, last 7 days"
          to={analytics ? "/console/latency" : undefined}
          loading={stats.loading && !stats.data}
          value={fmtDuration(answer7.cur)}
          foot={
            !stats.data ? null : answer7.cur == null ? "no answers this week" : answer7.prev == null ? null : (
              <Delta change={relChange(answer7.cur, answer7.prev)} goodWhen="down" suffix={`from ${fmtDuration(answer7.prev)} the week before`} sample={answer7.prevCount} was={`${fmtDuration(answer7.prev)} the week before`} />
            )
          }
        />
        {analytics && (
        <Kpi
          label="External API failures"
          title="Share of third-party API calls that did not return 2xx, last 24 hours"
          loading={upstream.loading && !upstream.data}
          to="/console/upstream-metrics"
          value={up ? fmtShare(sum(up.by_api.map((a) => a.count - a.success)), up.total_requests, 1) : "—"}
          tone={apiTone}
          toneLabel={apiTone ? TONE_WORD[apiTone] : undefined}
          foot={up ? (up.total_requests > 0 ? `of ${plural(up.total_requests, "call")} in 24 h` : "no calls in 24 h") : null}
        />
        )}
      </Grid>

      <SectionTitle>Trends · last 30 days</SectionTitle>
      <Grid cols={2}>
        <Panel title="Activity" description="Conversations started and papers uploaded per day.">
          {!activity ? (
            <Empty>{stats.loading ? "Loading…" : "Not loaded."}</Empty>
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
                    <Line type="linear" dataKey="conversations" name="Conversations" stroke={SERIES[0]} strokeWidth={2} dot={false} activeDot={{ r: 4 }} />
                    <Line type="linear" dataKey="uploads" name="Uploads" stroke={SERIES[1]} strokeWidth={2} dot={false} activeDot={{ r: 4 }} />
                  </LineChart>
                </ResponsiveContainer>
              </div>
            </>
          )}
        </Panel>

        <Panel title="Answer time" description="Median time from question to finished answer, per day.">
          {answerTimes.every((d) => d.median == null) ? (
            <Empty>{stats.loading ? "Loading…" : s ? "No answers in the last 30 days" : "Not loaded."}</Empty>
          ) : (
            <div className="admin-chart">
              <ResponsiveContainer width="100%" height={244}>
                <LineChart data={answerTimes} margin={{ top: 8, right: 8, bottom: 0, left: -10 }}>
                  <CartesianGrid {...grid} />
                  <XAxis dataKey="date" {...axis} tickFormatter={(v: string) => fmtBucket(v)} minTickGap={28} />
                  <YAxis {...axis} {...durationAxis(answerTimes.map((d) => d.median))} width={48} tickFormatter={fmtDurationTick} />
                  <Tooltip content={<ChartTooltip formatLabel={(l) => fmtBucket(l)} format={(v) => fmtDuration(v)} />} />
                  <Line type="linear" dataKey="median" name="Median" stroke={SERIES[0]} strokeWidth={2} dot={{ r: 2.5, strokeWidth: 0, fill: SERIES[0] }} activeDot={{ r: 4 }} connectNulls />
                </LineChart>
              </ResponsiveContainer>
            </div>
          )}
        </Panel>
      </Grid>

      <UpkeepPanel meta={backfill.data} refresh={refresh.data} loading={backfill.loading || refresh.loading} />

      <PdfTimingPanel stats={s} loading={stats.loading && !stats.data} />

      {s && (
        <div className="admin-note">
          Library: {plural(s.total_documents, "document")} · {fmtCompact(s.total_chunks)} indexed chunks · {plural(s.shared_collection_count, "shared collection")}.
        </div>
      )}
    </>
  );
}
