import { describe, expect, it } from "vitest";
import { formatDay, formatMoment, formatWhen } from "./dates";

const NOW = new Date(2026, 11, 18, 12, 0, 0).getTime();
const before = (ms: number) => new Date(NOW - ms).toISOString();
const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

describe("formatWhen", () => {
  it("is relative within a week", () => {
    expect(formatWhen(before(10_000), { now: NOW })).toBe("just now");
    expect(formatWhen(before(5 * MIN), { now: NOW })).toBe("5m ago");
    expect(formatWhen(before(3 * HOUR), { now: NOW })).toBe("3h ago");
    expect(formatWhen(before(DAY), { now: NOW })).toBe("1d ago");
    expect(formatWhen(before(6 * DAY), { now: NOW })).toBe("6d ago");
  });

  it("names the day, month spelt out, after that", () => {
    const at = new Date(2026, 11, 3, 9, 0).toISOString();
    expect(formatWhen(at, { now: NOW, locale: "en-US" })).toBe("Dec 3");
    expect(formatWhen(at, { now: NOW, locale: "en-GB" })).toBe("3 Dec");
    expect(formatWhen(at, { now: NOW, locale: "de-CH" })).toBe("3. Dez.");
  });

  it("adds the year when it is not this one", () => {
    const at = new Date(2025, 10, 15).toISOString();
    expect(formatWhen(at, { now: NOW, locale: "en-US" })).toBe("Nov 15, 2025");
    expect(formatWhen(at, { now: NOW, locale: "en-GB" })).toBe("15 Nov 2025");
  });

  it("never writes a numeric date", () => {
    for (const locale of ["en-US", "en-GB", "fr-FR", "de-DE"]) {
      const out = formatWhen(new Date(2025, 2, 4).toISOString(), { now: NOW, locale });
      expect(out).not.toMatch(/\d+[/.-]\d+[/.-]\d+/);
    }
  });

  it("copes with clocks ahead and with junk", () => {
    expect(formatWhen(new Date(NOW + MIN).toISOString(), { now: NOW })).toBe("just now");
    expect(formatWhen(new Date(2026, 11, 25).toISOString(), { now: NOW, locale: "en-US" })).toBe("Dec 25");
    expect(formatWhen("not a date", { now: NOW })).toBe("");
    expect(formatDay("", { now: NOW })).toBe("");
  });
});

describe("formatMoment", () => {
  it("spells the month out", () => {
    const at = new Date(2026, 11, 3, 10, 5);
    expect(formatMoment(at, { locale: "en-US" })).toMatch(/^Dec 3, 2026, 10:05\sAM$/);
    expect(formatMoment(at, { locale: "en-GB" })).toBe("3 Dec 2026, 10:05");
    expect(formatMoment("nope")).toBe("");
  });
});
