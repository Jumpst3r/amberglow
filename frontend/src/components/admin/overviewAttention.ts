// What the Overview's "Needs attention" list says, most urgent first. Pure, so
// the wording and the order can be tested without the page.

import { MIN_SAMPLE, apiErrorTone, weakRateTone } from "./health";
import { fmtInt, fmtPct, plural } from "./format";
import type { Tone } from "./ui";
import type { RunState } from "./useJob";
import type { Attention, RagDashboard, UpstreamDashboard } from "./types";

export interface AttentionItem {
  tone: Tone;
  text: string;
  detail?: string;
  to: string;
  action: string;
}

export interface AttentionInputs {
  health: Attention | null;
  /** Only with the deployment's analytics pages. */
  upstream: UpstreamDashboard | null;
  rag: RagDashboard | null;
  backfill: RunState | null;
  refresh: RunState | null;
  /** Whether the deployment has analytics pages to link to. */
  analytics: boolean;
}

const URGENCY: Record<Tone, number> = { bad: 0, warn: 1, info: 2, neutral: 3, good: 4 };

/** The service with the most failed calls: the one to look at first. A single
 *  failed call to a rarely used service would top a list sorted by rate. */
function mostFailures(up: UpstreamDashboard): string | undefined {
  const failed = (a: UpstreamDashboard["by_api"][number]) => a.count - a.success;
  const worst = [...up.by_api].sort((a, b) => failed(b) - failed(a))[0];
  if (!worst || failed(worst) <= 0) return undefined;
  return `Most failures: ${worst.api}, ${fmtInt(failed(worst))} of ${plural(worst.count, "call")}.`;
}

export function attentionItems({ health: h, upstream: up, rag: r, backfill, refresh, analytics }: AttentionInputs): AttentionItem[] {
  const items: AttentionItem[] = [];
  // Queue and breaker problems are detailed on the reliability page when there
  // is one, and on the ingest page otherwise.
  const reliability = analytics ? "/console/reliability" : "/console/ingest";

  if (h && h.pending_users > 0)
    items.push({
      tone: h.overdue_users > 0 ? "bad" : "warn",
      text: `${plural(h.pending_users, "account")} ${h.pending_users === 1 ? "is" : "are"} waiting for approval`,
      detail:
        h.overdue_users > 0
          ? `${h.overdue_users === h.pending_users && h.pending_users > 1 ? "All" : fmtInt(h.overdue_users)} for more than 30 minutes. New accounts can’t use the app until you decide.`
          : "New accounts can’t use the app until you decide.",
      to: "/console/users",
      action: "Review",
    });
  if (h && h.stalled_queues > 0)
    items.push({
      tone: "bad",
      text: `${plural(h.stalled_queues, "background queue")} ${h.stalled_queues === 1 ? "is" : "are"} stuck`,
      detail: "The oldest item has waited more than 30 minutes. Check that the workers are running.",
      to: reliability,
      action: "Inspect",
    });
  if (h?.over_budget && analytics)
    items.push({ tone: "bad", text: "AI spend is on course to exceed this month’s budget", to: "/console/reliability", action: "Inspect" });

  // Failing calls and an open breaker are one problem: the breaker opens
  // because the calls fail.
  const apiTone = up ? apiErrorTone(up.error_rate, up.total_requests) : "neutral";
  const failed = up ? up.by_api.reduce((a, b) => a + b.count - b.success, 0) : 0;
  if (h && h.open_breakers > 0)
    items.push({
      tone: "warn",
      text: `${plural(h.open_breakers, "external service")} ${h.open_breakers === 1 ? "is" : "are"} being skipped after repeated failures`,
      detail: [
        up && failed > 0 ? `${fmtInt(failed)} of ${plural(up.total_requests, "call")} failed in the last 24 h.` : "",
        "Lookups resume on their own once a test call succeeds.",
      ].filter(Boolean).join(" "),
      to: reliability,
      action: "Inspect",
    });
  else if (up && (apiTone === "warn" || apiTone === "bad"))
    items.push({
      tone: apiTone,
      text: up.total_requests < MIN_SAMPLE
        ? `${fmtInt(failed)} of ${plural(up.total_requests, "external API call")} failed in the last 24 h`
        : `${fmtPct(up.error_rate, 1)} of external API calls failed in the last 24 h`,
      detail: mostFailures(up),
      to: "/console/upstream-metrics",
      action: "Inspect",
    });

  if (r) {
    const tone = weakRateTone(r.summary.weak_rate, r.summary.scored_count);
    if (tone === "warn" || tone === "bad")
      items.push({
        tone,
        text: r.summary.scored_count < MIN_SAMPLE
          ? `${fmtInt(r.summary.weak_count)} of ${plural(r.summary.scored_count, "question")} this week found no relevant source`
          : `${fmtPct(r.summary.weak_rate)} of questions this week found no relevant source`,
        detail: `Their best source scored under ${r.relevance_threshold}, the relevance threshold.`,
        to: "/console/quality?view=retrieval&days=7",
        action: "Inspect",
      });
  }
  if (h && h.failed_jobs_24h > 0)
    items.push({
      tone: "warn",
      text: `${plural(h.failed_jobs_24h, "background job")} failed in the last 24 hours`,
      detail: "Retry the uploads that can be, and dismiss the rest.",
      to: "/console/ingest",
      action: "Review",
    });
  if (h && h.users_over_quota > 0)
    items.push({
      tone: "warn",
      text: `${plural(h.users_over_quota, "account")} ${h.users_over_quota === 1 ? "is" : "are"} over the storage limit`,
      detail: "They can’t upload until they free space or you raise their limit.",
      to: "/console/users?sort=storage",
      action: "Review",
    });
  for (const [job, name] of [[backfill, "metadata backfill"], [refresh, "citation refresh"]] as const) {
    if (job?.status === "interrupted")
      items.push({
        tone: "warn",
        text: `The last ${name} was interrupted`,
        detail: job.schedule && !job.schedule.enabled
          ? "The server restarted mid-run. Automatic runs are off, so start it again by hand."
          : "The server restarted mid-run. It continues at the next scheduled run, or run it now.",
        to: "/console/maintenance",
        action: "Open",
      });
  }
  // Array.sort is stable, so equals keep the order above.
  return items.sort((a, b) => URGENCY[a.tone] - URGENCY[b.tone]);
}
