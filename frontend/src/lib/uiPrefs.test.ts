import { describe, it, expect } from "vitest";
import { SYNCED_PREF_KEYS, sanitize } from "./uiPrefs";

describe("sanitize", () => {
  it("keeps the known keys", () => {
    const out = sanitize({
      theme: "dark",
      "lib-density": "compact",
      "hl-default-color": "teal",
    });
    expect(out).toEqual({
      theme: "dark",
      "lib-density": "compact",
      "hl-default-color": "teal",
    });
  });

  it("drops keys that are not synced preferences", () => {
    // The blob round-trips through a column any client could have written, and
    // an unknown key would be written straight back to localStorage.
    const out = sanitize({ theme: "light", "sidebar-pinned": "true", token: "secret" });
    expect(out).toEqual({ theme: "light" });
  });

  it("drops values that are not strings", () => {
    // localStorage.setItem stringifies, so a number here would come back as
    // "42" and a nested object as "[object Object]".
    const out = sanitize({ theme: 42, "lib-density": { compact: true }, "hl-default-style": null });
    expect(out).toEqual({});
  });

  it("treats anything that is not an object as empty", () => {
    expect(sanitize(null)).toEqual({});
    expect(sanitize("dark")).toEqual({});
    expect(sanitize(undefined)).toEqual({});
  });

  it("covers every synced key", () => {
    const full = Object.fromEntries(SYNCED_PREF_KEYS.map((k) => [k, "x"]));
    expect(Object.keys(sanitize(full)).sort()).toEqual([...SYNCED_PREF_KEYS].sort());
  });
});
