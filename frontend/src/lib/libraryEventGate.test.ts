import { describe, expect, it, vi } from "vitest";
import { LibraryEventGate } from "./libraryEventGate";

describe("LibraryEventGate", () => {
  it("passes events through while no citation job runs", () => {
    const check = vi.fn();
    const soon = vi.fn();
    const gate = new LibraryEventGate(check, soon);
    gate.onCitation({ status: "idle" });
    gate.onLibrary();
    expect(soon).toHaveBeenCalledTimes(1);
    expect(check).not.toHaveBeenCalled();
  });

  it("holds events back during the job and checks once when it ends", () => {
    const check = vi.fn();
    const soon = vi.fn();
    const gate = new LibraryEventGate(check, soon);
    gate.onCitation({ status: "running", done: 1, total: 500 });
    for (let i = 0; i < 50; i++) gate.onLibrary();
    gate.onCitation({ status: "running", done: 2, total: 500 });
    expect(soon).not.toHaveBeenCalled();
    expect(check).not.toHaveBeenCalled();
    gate.onCitation({ status: "done" });
    expect(check).toHaveBeenCalledTimes(1);
    // Back to normal afterwards, and a later end with nothing held is silent.
    gate.onLibrary();
    expect(soon).toHaveBeenCalledTimes(1);
    gate.onCitation({ status: "running" });
    gate.onCitation({ status: "failed" });
    expect(check).toHaveBeenCalledTimes(1);
  });

  it("ignores job events that carry no citation state", () => {
    const check = vi.fn();
    const soon = vi.fn();
    const gate = new LibraryEventGate(check, soon);
    gate.onCitation({ status: "running" });
    gate.onCitation(undefined);
    gate.onLibrary();
    expect(soon).not.toHaveBeenCalled();
  });
});
