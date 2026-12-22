import { describe, expect, it } from "vitest";
import { attentionItems, type AttentionInputs } from "./overviewAttention";
import type { Attention, UpstreamDashboard } from "./types";

const quiet: Attention = { pending_users: 0, overdue_users: 0, failed_jobs_24h: 0, stalled_queues: 0, open_breakers: 0, over_budget: false, users_over_quota: 0 };
const base: AttentionInputs = { health: quiet, upstream: null, rag: null, backfill: null, refresh: null, analytics: true };

function upstream(total: number, failed: number): UpstreamDashboard {
  return {
    total_requests: total,
    error_rate: failed / total,
    by_api: [{ api: "crossref", count: total, success: total - failed }],
  } as UpstreamDashboard;
}

describe("attentionItems", () => {
  it("is empty when nothing needs an admin", () => {
    expect(attentionItems(base)).toEqual([]);
    expect(attentionItems({ ...base, health: null })).toEqual([]);
  });

  it("lists the most urgent first", () => {
    const items = attentionItems({ ...base, health: { ...quiet, pending_users: 1, failed_jobs_24h: 2, stalled_queues: 1 } });
    expect(items.map((i) => i.tone)).toEqual(["bad", "warn", "warn"]);
    expect(items[0].text).toBe("1 background queue is stuck");
  });

  it("reports waiting and overdue accounts as one item", () => {
    const [item, ...rest] = attentionItems({ ...base, health: { ...quiet, pending_users: 4, overdue_users: 3 } });
    expect(rest).toEqual([]);
    expect(item).toMatchObject({ tone: "bad", text: "4 accounts are waiting for approval" });
    expect(item.detail).toContain("3 for more than 30 minutes");
  });

  it("reports skipped services and their failed calls as one item", () => {
    const items = attentionItems({ ...base, health: { ...quiet, open_breakers: 1 }, upstream: upstream(100, 40) });
    expect(items).toHaveLength(1);
    expect(items[0].detail).toContain("40 of 100 calls failed");
  });

  it("gives counts, not a percentage, for a handful of calls", () => {
    const [item] = attentionItems({ ...base, upstream: upstream(9, 9) });
    expect(item).toMatchObject({ tone: "warn", text: "9 of 9 external API calls failed in the last 24 h" });
    expect(attentionItems({ ...base, upstream: upstream(3, 1) })).toEqual([]);
    expect(attentionItems({ ...base, upstream: upstream(200, 60) })[0].text).toContain("30.0%");
  });

  it("only links to analytics pages where there are some", () => {
    const health = { ...quiet, stalled_queues: 1, over_budget: true };
    const items = attentionItems({ ...base, health, analytics: false });
    expect(items.map((i) => i.to)).toEqual(["/console/ingest"]);
  });
});
