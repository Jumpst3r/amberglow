import { describe, it, expect } from "vitest";
import { addOverlayPaths, isOverlayPath, overlayRootOf } from "./overlayRoutes";

describe("overlayRootOf", () => {
  it("matches an overlay route exactly", () => {
    expect(overlayRootOf("/mcp")).toBe("/mcp");
    expect(overlayRootOf("/extension")).toBe("/extension");
    expect(overlayRootOf("/settings")).toBe("/settings");
    expect(overlayRootOf("/licenses")).toBe("/licenses");
  });

  it("matches paths a deployment adds", () => {
    expect(overlayRootOf("/legal-test")).toBeNull();
    addOverlayPaths(["/legal-test"]);
    expect(overlayRootOf("/legal-test")).toBe("/legal-test");
  });

  it("matches a settings tab to the settings overlay", () => {
    // The tab is the overlay's own state, not a different overlay — the title
    // and icon are looked up by this root.
    expect(overlayRootOf("/settings/appearance")).toBe("/settings");
    expect(overlayRootOf("/settings/data")).toBe("/settings");
  });

  it("leaves ordinary pages alone", () => {
    expect(overlayRootOf("/library")).toBeNull();
    expect(overlayRootOf("/")).toBeNull();
    expect(overlayRootOf("/conversation/abc")).toBeNull();
  });

  it("does not match a path that merely starts with the same letters", () => {
    expect(overlayRootOf("/settings-export")).toBeNull();
    expect(overlayRootOf("/mcpx")).toBeNull();
  });

  it("agrees with isOverlayPath", () => {
    for (const path of ["/mcp", "/settings/profile", "/library", "/settings-export"]) {
      expect(isOverlayPath(path)).toBe(overlayRootOf(path) !== null);
    }
  });
});
