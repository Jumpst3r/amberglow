import { describe, expect, it } from "vitest";
import { refetchReducer } from "./refetchSteps";

describe("refetch progress", () => {
  it("keeps a row's names when an update arrives without them", () => {
    const row = { key: "refs:oc", group: "references", label: "References", source: "OpenCitations", status: "pending" as const, detail: "", count: 0 };
    // What the server sends for a step: the whole struct, its names empty.
    const update = { ...row, group: "", label: "", source: "", status: "ok" as const, detail: "12 references", count: 12 };
    const next = refetchReducer({ steps: [row], phase: "running", message: "" }, { type: "step", step: update });
    expect(next.steps[0]).toEqual({ ...row, status: "ok", detail: "12 references", count: 12 });
  });
});
