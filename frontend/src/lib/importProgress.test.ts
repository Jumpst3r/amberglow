import { describe, expect, it } from "vitest";
import {
  DEFAULT_TIMINGS, batchRemainingMs, fileFraction, fileRemainingMs, formatEta,
  learnStage, newSession, observe, scheduleMakespan, smoothEta, summarize, totalWorkMs,
} from "./importProgress";

const T = DEFAULT_TIMINGS;
const rows = (...pairs: [string, string][]) => pairs.map(([key, stage]) => ({ key, stage }));

describe("fileFraction", () => {
  it("is 0 while queued and 1 once past the work stages", () => {
    expect(fileFraction("queued", 99_000, T)).toBe(0);
    expect(fileFraction("saving", 0, T)).toBe(1);
  });

  it("advances within a stage and never reaches the next one", () => {
    const start = fileFraction("extracting", 0, T);
    const mid = fileFraction("extracting", T.extracting / 2, T);
    const overdue = fileFraction("extracting", T.extracting * 20, T);
    const next = fileFraction("embedding", 0, T);
    expect(start).toBe(0);
    expect(mid).toBeGreaterThan(start);
    expect(overdue).toBeGreaterThan(mid);
    expect(overdue).toBeLessThan(next);
  });

  it("treats the legacy processing stage as extracting", () => {
    expect(fileFraction("processing", 1000, T)).toBe(fileFraction("extracting", 1000, T));
  });
});

describe("reported counts", () => {
  const pages = (done: number, total = 20) => ({ stage: "extracting", done, total });

  it("moves a file with its page count, ahead of the clock", () => {
    const byClock = fileFraction("extracting", 1000, T);
    const halfway = fileFraction("extracting", 1000, T, pages(10));
    expect(halfway).toBeGreaterThan(byClock);
    // Every page parsed still leaves the uncounted end of extraction.
    expect(fileFraction("extracting", 1000, T, pages(20))).toBeLessThan(fileFraction("embedding", 0, T));
  });

  it("ignores a count left from another stage", () => {
    expect(fileFraction("embedding", 1000, T, pages(20))).toBe(fileFraction("embedding", 1000, T));
  });

  it("projects the rest of a stage from the rate so far", () => {
    // 18 of 20 pages in 2s: far quicker than the 25s the clock expects.
    const fast = fileRemainingMs("extracting", 2000, T, pages(18));
    expect(fast).toBeLessThan(fileRemainingMs("extracting", 2000, T));
    // 2 of 200 pages in 10s: far slower.
    const slow = fileRemainingMs("extracting", 10_000, T, pages(2, 200));
    expect(slow).toBeGreaterThan(fileRemainingMs("extracting", 10_000, T));
  });

  it("flows through observe and summarize", () => {
    let s = observe(newSession(0, T), [{ key: "a", stage: "embedding" }], 0, false);
    const before = summarize(s, 1000).fraction;
    s = observe(s, [{ key: "a", stage: "embedding", reported: { stage: "embedding", done: 90, total: 100 } }], 1000, false);
    expect(summarize(s, 1000).fraction).toBeGreaterThan(before);
  });
});

describe("fileRemainingMs", () => {
  it("is the whole pipeline for a queued file", () => {
    expect(fileRemainingMs("queued", 0, T)).toBe(totalWorkMs(T));
  });
  it("counts down within a stage but never to zero", () => {
    expect(fileRemainingMs("indexing", 1000, T)).toBe(T.indexing - 1000);
    expect(fileRemainingMs("indexing", T.indexing * 10, T)).toBeGreaterThan(0);
  });
});

describe("scheduleMakespan", () => {
  it("spreads queued work across the lanes", () => {
    expect(scheduleMakespan([], [10, 10, 10, 10], 2)).toBe(20);
    expect(scheduleMakespan([5, 1], [10], 2)).toBe(11);
    expect(scheduleMakespan([], [10, 10], 1)).toBe(20);
  });
});

describe("session tracking", () => {
  it("keeps finished files in the count, so progress rises as files land", () => {
    let s = newSession(0, T);
    const all: [string, string][] = Array.from({ length: 6 }, (_, i) => [`f${i}.pdf`, "queued"]);
    s = observe(s, rows(...all), 0, false);
    expect(summarize(s, 0).fraction).toBe(0);

    s = observe(s, rows(["f0.pdf", "extracting"], ["f1.pdf", "extracting"], ...all.slice(2)), 1000, false);
    const early = summarize(s, 5000).fraction;

    // f0 and f1 finish (they leave the tray); f2 and f3 start.
    s = observe(s, rows(["f2.pdf", "extracting"], ["f3.pdf", "extracting"], ...all.slice(4)), 70_000, false);
    const later = summarize(s, 70_000);
    expect(later.done).toBe(2);
    expect(later.total).toBe(6);
    expect(later.fraction).toBeGreaterThan(early);
    expect(later.fraction).toBeGreaterThanOrEqual(2 / 6);

    s = observe(s, [], 200_000, false);
    expect(summarize(s, 200_000)).toMatchObject({ done: 6, fraction: 1, remainingMs: 0 });
  });

  it("settles a failed file without counting it done", () => {
    let s = observe(newSession(0, T), rows(["a.pdf", "extracting"], ["b.pdf", "queued"]), 0, false);
    s = observe(s, rows(["a.pdf", "failed"], ["b.pdf", "extracting"]), 1000, false);
    const sum = summarize(s, 1000);
    expect(sum.failed).toBe(1);
    expect(sum.done).toBe(0);
  });

  it("learns stage timings from transitions it saw start", () => {
    let s = observe(newSession(0, T), rows(["a.pdf", "queued"]), 0, false);
    s = observe(s, rows(["a.pdf", "extracting"]), 1000, false);
    s = observe(s, rows(["a.pdf", "embedding"]), 1000 + 5000, false);
    expect(s.timings.extracting).toBeCloseTo(learnStage(T, "extracting", 5000).extracting);
    // Not seen starting (already extracting on load): no sample.
    let t = observe(newSession(0, T), rows(["b.pdf", "extracting"]), 0, false);
    t = observe(t, rows(["b.pdf", "embedding"]), 2000, false);
    expect(t.timings.extracting).toBe(T.extracting);
  });

  it("estimates the remaining time across the parallelism it has seen", () => {
    let s = observe(newSession(0, T), rows(["a", "extracting"], ["b", "extracting"], ["c", "queued"], ["d", "queued"]), 0, false);
    const { remainingMs } = summarize(s, 0);
    // Two lanes, each with one file in flight then one queued.
    expect(remainingMs).toBe(2 * totalWorkMs(T));
    s = observe(s, rows(["c", "queued"], ["d", "queued"]), 1000, false);
    // Both lanes stay available even though nothing is in flight right now.
    expect(summarize(s, 1000).remainingMs).toBe(totalWorkMs(T));
  });

  it("starts a fresh session for files arriving after everything settled", () => {
    let s = observe(newSession(0, T), rows(["a", "extracting"]), 0, false);
    s = observe(s, [], 10_000, false);
    s = observe(s, rows(["b", "queued"]), 20_000, false);
    expect(summarize(s, 20_000)).toMatchObject({ total: 1, done: 0 });
  });
});

describe("batchRemainingMs", () => {
  it("projects from the item rate once there is one", () => {
    const rate = { since: 0, processedAtSince: 0 };
    expect(batchRemainingMs(rate, 2, 100, 10_000)).toBeNull();
    expect(batchRemainingMs(rate, 10, 100, 10_000)).toBe(90_000);
  });
});

describe("smoothEta", () => {
  it("counts down with the clock and eases toward a new estimate", () => {
    expect(smoothEta(null, 0, 60_000)).toBe(60_000);
    expect(smoothEta(60_000, 1000, 59_000)).toBe(59_000);
    expect(smoothEta(60_000, 0, 90_000)).toBe(70_000);
    // Many more files: take the new figure at once.
    expect(smoothEta(10_000, 0, 600_000)).toBe(600_000);
  });
});

describe("formatEta", () => {
  it("gets coarser as the estimate grows", () => {
    expect(formatEta(2000)).toBe("5s");
    expect(formatEta(42_000)).toBe("45s");
    expect(formatEta(57_000)).toBe("1m");
    expect(formatEta(200_000)).toBe("3m 20s");
    expect(formatEta(30 * 60_000)).toBe("30m");
    expect(formatEta(65 * 60_000)).toBe("1h 5m");
  });
});

describe("estimating", () => {
  it("offers no estimate while every file is still queued", () => {
    const s = observe(newSession(0, T), rows(["a", "queued"]), 0, false);
    expect(summarize(s, 0).estimating).toBe(false);
    // It would only stand still while the clock runs.
    expect(summarize(s, 15_000).estimating).toBe(false);
  });
  it("estimates while a file moves through its stage, and not once it has overrun it", () => {
    let s = observe(newSession(0, T), rows(["a", "queued"]), 0, false);
    s = observe(s, rows(["a", "extracting"]), 1000, false);
    expect(summarize(s, 2000).estimating).toBe(true);
    expect(summarize(s, 1000 + T.extracting + 5000).estimating).toBe(false);
  });
  it("keeps estimating past the expected time while the backend reports a count", () => {
    let s = observe(newSession(0, T), [{ key: "a", stage: "extracting" }], 0, false);
    s = observe(s, [{ key: "a", stage: "extracting", reported: { stage: "extracting", done: 3, total: 10 } }], 1000, false);
    expect(summarize(s, T.extracting + 5000).estimating).toBe(true);
  });
});
