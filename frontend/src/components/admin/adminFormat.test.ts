import { describe, expect, it } from "vitest";
import { actionText, detailText } from "./auditText";
import { durationAxis } from "./chartTokens";
import { fmtShare, plural, ratingLabel } from "./format";
import { apiErrorTone, top1Tone, weakRateTone } from "./health";

describe("answer ratings", () => {
  it("uses the words of the feedback buttons", () => {
    expect(ratingLabel("excellent")).toBe("Helpful");
    expect(ratingLabel("bad")).toBe("Not helpful");
    expect(ratingLabel("")).toBe("—");
    expect(ratingLabel(undefined)).toBe("—");
  });

  it("still reads ratings from the older scale", () => {
    expect(["good", "okay", "poor"].map(ratingLabel)).toEqual(["Helpful", "Okay", "Not helpful"]);
  });
});

describe("figures from small samples", () => {
  it("shows counts until a percentage means something", () => {
    expect(fmtShare(9, 9)).toBe("9 of 9");
    expect(fmtShare(5, 20)).toBe("25%");
    expect(fmtShare(0, 0)).toBe("—");
  });

  it("never calls a small sample poor", () => {
    expect(apiErrorTone(1, 9)).toBe("warn");
    expect(apiErrorTone(1 / 3, 3)).toBe("neutral");
    expect(apiErrorTone(1, 20)).toBe("bad");
    expect(weakRateTone(1, 4)).toBe("neutral");
    expect(weakRateTone(0.5, 40)).toBe("bad");
    expect(top1Tone(0.01, 0.05, 6)).toBe("warn");
    expect(top1Tone(0.01, 0.05, 60)).toBe("bad");
  });

  it("agrees in number", () => {
    expect(plural(1, "call")).toBe("1 call");
    expect(plural(0, "call")).toBe("0 calls");
    expect(plural(2, "query", "queries")).toBe("2 queries");
  });
});

describe("durationAxis", () => {
  it("covers the largest value in at most five even steps", () => {
    for (const max of [0, 40, 900, 12_300, 61_000, 5 * 3_600_000, 90 * 3_600_000]) {
      const { ticks, domain } = durationAxis([null, max / 2, max]);
      expect(ticks.length).toBeLessThanOrEqual(6);
      expect(domain[1]).toBeGreaterThanOrEqual(max);
      expect(ticks[ticks.length - 1]).toBe(domain[1]);
      expect(new Set(ticks.slice(1).map((t, i) => t - ticks[i])).size).toBe(1);
    }
  });
});

describe("action log wording", () => {
  it("names known actions and reads unknown routes off their name", () => {
    expect(actionText("user.revoke_sessions")).toBe("Signed account out everywhere");
    expect(actionText("DELETE /some-things/:id")).toBe("Removed some things");
    expect(actionText("some_limit.set")).toBe("Some limit: set");
  });

  it("leaves empty details out and writes sizes in words", () => {
    expect(detailText(null)).toBe("");
    expect(detailText({ note: "", old_name: "a", ids: [1, 2] })).toBe("old name: a · ids: [1,2]");
    expect(detailText({ storage_bytes: 1024 })).not.toContain("1024");
  });
});
