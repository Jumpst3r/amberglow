import { describe, expect, it } from "vitest";
import { activityOf } from "./userActivity";

const NOW = Date.parse("2026-11-07T12:00:00Z");
const daysAgo = (d: number) => new Date(NOW - d * 86_400_000).toISOString();

describe("activityOf", () => {
  it("buckets by days since last seen", () => {
    expect(activityOf(daysAgo(0.1), NOW)).toBe("active");
    expect(activityOf(daysAgo(7), NOW)).toBe("active");
    expect(activityOf(daysAgo(8), NOW)).toBe("recent");
    expect(activityOf(daysAgo(30), NOW)).toBe("recent");
    expect(activityOf(daysAgo(31), NOW)).toBe("inactive");
  });

  it("treats a missing or unparsable timestamp as never seen", () => {
    expect(activityOf(null, NOW)).toBe("never");
    expect(activityOf(undefined, NOW)).toBe("never");
    expect(activityOf("not a date", NOW)).toBe("never");
  });
});
