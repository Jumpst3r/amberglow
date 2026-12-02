import { describe, it, expect } from "vitest";
import {
  DEFAULT_PREFS,
  FONT_STACKS,
  LEADING_VALUES,
  MEASURE_VALUES,
  SIZE_MAX,
  SIZE_MIN,
  clampSize,
  isDefaultPrefs,
  normalizePrefs,
  prefsToCssVars,
  type ReadingPrefs,
} from "./readingPrefs";

describe("clampSize", () => {
  it("keeps sizes inside the supported range", () => {
    expect(clampSize(SIZE_MIN - 4)).toBe(SIZE_MIN);
    expect(clampSize(SIZE_MAX + 40)).toBe(SIZE_MAX);
    expect(clampSize(18)).toBe(18);
  });

  it("rounds fractional sizes", () => {
    expect(clampSize(17.4)).toBe(17);
    expect(clampSize(17.6)).toBe(18);
  });

  it("falls back to the default for non-finite input", () => {
    expect(clampSize(Number.NaN)).toBe(DEFAULT_PREFS.size);
    expect(clampSize(Number.POSITIVE_INFINITY)).toBe(DEFAULT_PREFS.size);
  });
});

describe("normalizePrefs", () => {
  it("returns the defaults for missing or non-object input", () => {
    expect(normalizePrefs(null)).toEqual(DEFAULT_PREFS);
    expect(normalizePrefs(undefined)).toEqual(DEFAULT_PREFS);
    expect(normalizePrefs("serif")).toEqual(DEFAULT_PREFS);
    expect(normalizePrefs(42)).toEqual(DEFAULT_PREFS);
  });

  it("passes a fully valid object through unchanged", () => {
    const prefs: ReadingPrefs = {
      font: "serif",
      size: 20,
      leading: "relaxed",
      measure: "wide",
      align: "justify",
    };
    expect(normalizePrefs(prefs)).toEqual(prefs);
  });

  it("repairs each bad field on its own, keeping the valid ones", () => {
    expect(
      normalizePrefs({ font: "comic", size: 19, leading: "loose", measure: "narrow", align: "center" }),
    ).toEqual({
      font: DEFAULT_PREFS.font,
      size: 19,
      leading: DEFAULT_PREFS.leading,
      measure: "narrow",
      align: DEFAULT_PREFS.align,
    });
  });

  it("clamps an out-of-range stored size rather than discarding it", () => {
    expect(normalizePrefs({ size: 400 }).size).toBe(SIZE_MAX);
  });

  it("ignores a size stored as a string", () => {
    expect(normalizePrefs({ size: "18" }).size).toBe(DEFAULT_PREFS.size);
  });

  it("does not inherit prototype pollution as a valid value", () => {
    expect(normalizePrefs({ font: "toString" }).font).toBe(DEFAULT_PREFS.font);
    expect(normalizePrefs({ leading: "constructor" }).leading).toBe(DEFAULT_PREFS.leading);
  });
});

describe("isDefaultPrefs", () => {
  it("recognises the defaults and any deviation from them", () => {
    expect(isDefaultPrefs({ ...DEFAULT_PREFS })).toBe(true);
    expect(isDefaultPrefs({ ...DEFAULT_PREFS, size: DEFAULT_PREFS.size + 1 })).toBe(false);
    expect(isDefaultPrefs({ ...DEFAULT_PREFS, align: "justify" })).toBe(false);
  });
});

describe("prefsToCssVars", () => {
  it("maps every preference onto the custom properties App.css reads", () => {
    const vars = prefsToCssVars({
      font: "mono",
      size: 21,
      leading: "compact",
      measure: "narrow",
      align: "start",
    });
    expect(vars).toEqual({
      "--answer-font": FONT_STACKS.mono.stack,
      "--answer-size": "21px",
      "--answer-leading": LEADING_VALUES.compact.value,
      "--answer-measure": MEASURE_VALUES.narrow.value,
      "--answer-align": "start",
      "--answer-hyphens": "manual",
    });
  });

  it("turns hyphenation on only for justified text", () => {
    expect(prefsToCssVars({ ...DEFAULT_PREFS, align: "justify" })["--answer-hyphens"]).toBe("auto");
    expect(prefsToCssVars({ ...DEFAULT_PREFS, align: "start" })["--answer-hyphens"]).toBe("manual");
  });

  it("produces a usable value for every declared option", () => {
    for (const font of Object.keys(FONT_STACKS) as (keyof typeof FONT_STACKS)[]) {
      const vars = prefsToCssVars({ ...DEFAULT_PREFS, font });
      expect(vars["--answer-font"]).toBeTruthy();
    }
    for (const measure of Object.keys(MEASURE_VALUES) as (keyof typeof MEASURE_VALUES)[]) {
      expect(prefsToCssVars({ ...DEFAULT_PREFS, measure })["--answer-measure"]).toMatch(/^\d+ch$/);
    }
    for (const leading of Object.keys(LEADING_VALUES) as (keyof typeof LEADING_VALUES)[]) {
      expect(Number(prefsToCssVars({ ...DEFAULT_PREFS, leading })["--answer-leading"])).toBeGreaterThan(1);
    }
  });
});
