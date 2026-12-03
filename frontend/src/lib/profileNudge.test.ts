import { describe, it, expect } from "vitest";
import {
  LEGACY_NUDGE_KEY,
  NUDGE_SNOOZE_KEY,
  readNudgeSnooze,
  shouldShowProfileNudge,
  writeNudgeSnooze,
  type NudgeStore,
} from "./profileNudge";

function makeStore(initial: Record<string, string> = {}): NudgeStore {
  const data = new Map(Object.entries(initial));
  return {
    getItem: (k) => data.get(k) ?? null,
    setItem: (k, v) => { data.set(k, v); },
    removeItem: (k) => { data.delete(k); },
  };
}

/** Storage that throws on every access, as a blocked-cookies browser does. */
const throwingStore: NudgeStore = {
  getItem() { throw new Error("blocked"); },
  setItem() { throw new Error("blocked"); },
  removeItem() { throw new Error("blocked"); },
};

describe("readNudgeSnooze", () => {
  it("returns null when the nudge was never dismissed", () => {
    expect(readNudgeSnooze(makeStore())).toBeNull();
  });

  it("reads back the library size a dismissal was recorded at", () => {
    expect(readNudgeSnooze(makeStore({ [NUDGE_SNOOZE_KEY]: "12" }))).toBe(12);
    expect(readNudgeSnooze(makeStore({ [NUDGE_SNOOZE_KEY]: "0" }))).toBe(0);
  });

  it("migrates the old permanent flag to a one-paper dismissal", () => {
    expect(readNudgeSnooze(makeStore({ [LEGACY_NUDGE_KEY]: "1" }))).toBe(1);
  });

  it("prefers a real snooze point over the legacy flag", () => {
    const store = makeStore({ [NUDGE_SNOOZE_KEY]: "9", [LEGACY_NUDGE_KEY]: "1" });
    expect(readNudgeSnooze(store)).toBe(9);
  });

  it("treats corrupt values as never dismissed", () => {
    expect(readNudgeSnooze(makeStore({ [NUDGE_SNOOZE_KEY]: "" }))).toBeNull();
    expect(readNudgeSnooze(makeStore({ [NUDGE_SNOOZE_KEY]: "not-a-number" }))).toBeNull();
    expect(readNudgeSnooze(makeStore({ [NUDGE_SNOOZE_KEY]: "-3" }))).toBeNull();
  });

  it("treats unreadable storage as never dismissed rather than silencing", () => {
    expect(readNudgeSnooze(throwingStore)).toBeNull();
    expect(readNudgeSnooze(null)).toBeNull();
  });
});

describe("writeNudgeSnooze", () => {
  it("records the dismissal and clears the legacy flag", () => {
    const store = makeStore({ [LEGACY_NUDGE_KEY]: "1" });
    writeNudgeSnooze(7, store);
    expect(store.getItem(NUDGE_SNOOZE_KEY)).toBe("7");
    expect(store.getItem(LEGACY_NUDGE_KEY)).toBeNull();
  });

  it("survives storage that refuses writes", () => {
    expect(() => writeNudgeSnooze(3, throwingStore)).not.toThrow();
    expect(() => writeNudgeSnooze(3, null)).not.toThrow();
  });
});

describe("shouldShowProfileNudge", () => {
  it("stays silent until the library has actually been counted", () => {
    // Zero is the document count's pre-flight value as well as a real empty
    // library: asking here would front-run a load, or a failed request.
    expect(shouldShowProfileNudge({ docsLoaded: false, docCount: 0, snoozedAt: null })).toBe(false);
    expect(shouldShowProfileNudge({ docsLoaded: false, docCount: 40, snoozedAt: null })).toBe(false);
  });

  it("stays silent for a genuinely empty library", () => {
    expect(shouldShowProfileNudge({ docsLoaded: true, docCount: 0, snoozedAt: null })).toBe(false);
  });

  it("asks once the user has a paper and has never dismissed", () => {
    expect(shouldShowProfileNudge({ docsLoaded: true, docCount: 1, snoozedAt: null })).toBe(true);
  });

  it("never resurfaces after a dismissal, however large the library grows", () => {
    for (const n of [1, 5, 6, 50]) {
      expect(shouldShowProfileNudge({ docsLoaded: true, docCount: n, snoozedAt: 1 })).toBe(false);
    }
  });

  it("treats a dismissal at an empty library as a dismissal", () => {
    expect(shouldShowProfileNudge({ docsLoaded: true, docCount: 3, snoozedAt: 0 })).toBe(false);
  });
});
