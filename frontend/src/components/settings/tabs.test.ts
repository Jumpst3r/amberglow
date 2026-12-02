import { describe, it, expect } from "vitest";
import {
  DEFAULT_SETTINGS_TAB,
  SETTINGS_TABS,
  isSettingsTab,
  resolveSettingsTab,
  settingsTabFromPath,
} from "./tabs";

describe("settingsTabFromPath", () => {
  it("reads the tab out of the path", () => {
    expect(settingsTabFromPath("/settings/appearance")).toBe("appearance");
    expect(settingsTabFromPath("/settings/data")).toBe("data");
  });

  it("returns nothing for the bare settings path", () => {
    // Undefined, not the default: the caller decides what "no tab named" means,
    // and the shell already falls back.
    expect(settingsTabFromPath("/settings")).toBeUndefined();
  });

  it("ignores a tab that no longer exists", () => {
    // A stale link should open Settings, not an error.
    expect(settingsTabFromPath("/settings/notifications")).toBeUndefined();
  });

  it("follows a retired tab to the one that replaced it", () => {
    // "Connected apps" split into the MCP and extension tabs. A link to the
    // old id — a bookmark, a pasted URL — lands on the MCP half rather than
    // silently falling back to the default tab.
    expect(settingsTabFromPath("/settings/connected")).toBe("mcp");
  });

  it("ignores anything deeper than the tab segment", () => {
    expect(settingsTabFromPath("/settings/profile/venues")).toBe("profile");
  });

  it("is not fooled by another route", () => {
    expect(settingsTabFromPath("/library/settings/appearance")).toBeUndefined();
  });
});

describe("the tab list", () => {
  it("has a unique id per tab", () => {
    const ids = SETTINGS_TABS.map((t) => t.id);
    expect(new Set(ids).size).toBe(ids.length);
  });

  it("includes the default", () => {
    expect(isSettingsTab(DEFAULT_SETTINGS_TAB)).toBe(true);
  });

  it("gives the MCP server and the extension a tab each", () => {
    // They shared one, under a name that described neither.
    const ids = SETTINGS_TABS.map((t) => t.id);
    expect(ids).toContain("mcp");
    expect(ids).toContain("extension");
    expect(ids).not.toContain("connected");
  });

  it("resolves a retired id but does not call it a live tab", () => {
    expect(resolveSettingsTab("connected")).toBe("mcp");
    expect(isSettingsTab("connected")).toBe(false);
    expect(resolveSettingsTab("notifications")).toBeUndefined();
    expect(resolveSettingsTab(undefined)).toBeUndefined();
  });
});
