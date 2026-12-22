import { describe, it, expect } from "vitest";
import { firstRunActions, type FirstRunActionId } from "./firstRunActions";

const ids = (state: { canImportZotero: boolean; extensionDetected: boolean; isPhone?: boolean }): FirstRunActionId[] =>
  firstRunActions(state).map((a) => a.id);

describe("firstRunActions", () => {
  it("offers every way in when nothing is connected yet", () => {
    expect(ids({ canImportZotero: true, extensionDetected: false }))
      .toEqual(["upload", "example", "link", "zotero", "extension", "mcp"]);
  });

  it("leads with upload", () => {
    const actions = firstRunActions({ canImportZotero: true, extensionDetected: false });
    expect(actions[0].id).toBe("upload");
  });

  it("marks exactly one option primary", () => {
    const actions = firstRunActions({ canImportZotero: true, extensionDetected: false });
    expect(actions.filter((a) => a.primary)).toHaveLength(1);
  });

  it("drops the extension once it has announced itself", () => {
    expect(ids({ canImportZotero: true, extensionDetected: true }))
      .toEqual(["upload", "example", "link", "zotero", "mcp"]);
  });

  it("drops Zotero when the importer cannot open on that tab", () => {
    expect(ids({ canImportZotero: false, extensionDetected: false }))
      .toEqual(["upload", "example", "link", "extension", "mcp"]);
  });

  it("always leaves something to do", () => {
    expect(ids({ canImportZotero: false, extensionDetected: true }))
      .toEqual(["upload", "example", "link", "mcp"]);
  });

  it("offers only what a phone can do", () => {
    expect(ids({ canImportZotero: true, extensionDetected: false, isPhone: true }))
      .toEqual(["upload", "example", "link", "zotero"]);
  });

  it("keeps upload and the example shelf as the two main choices", () => {
    const main = firstRunActions({ canImportZotero: true, extensionDetected: false })
      .filter((a) => !a.secondary).map((a) => a.id);
    expect(main).toEqual(["upload", "example"]);
  });

  it("gives every routed option a destination, and no others", () => {
    for (const action of firstRunActions({ canImportZotero: true, extensionDetected: false })) {
      if (action.kind === "route") expect(action.to).toBeTruthy();
      else expect(action.to).toBeUndefined();
    }
  });
});
