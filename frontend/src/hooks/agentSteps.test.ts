import { describe, expect, it } from "vitest";
import { upsertAgentStep, type AgentStep } from "./useStreamingConversation";

const step = (n: number, status: AgentStep["status"], result?: string): AgentStep =>
  ({ step: n, action: "search_library", label: `Step ${n}`, status, ...(result ? { result } : {}) });

describe("upsertAgentStep", () => {
  it("appends a new step and updates a known one in place", () => {
    let steps: AgentStep[] = [];
    steps = upsertAgentStep(steps, step(1, "running"));
    steps = upsertAgentStep(steps, step(2, "running"));
    steps = upsertAgentStep(steps, step(1, "done", "Found 3 new passages"));
    expect(steps.map((s) => `${s.step}:${s.status}`)).toEqual(["1:done", "2:running"]);
    expect(steps[0].result).toBe("Found 3 new passages");
  });
  it("keeps step order when events arrive out of order", () => {
    const steps = upsertAgentStep([step(3, "running")], step(2, "done"));
    expect(steps.map((s) => s.step)).toEqual([2, 3]);
  });
  it("ignores a malformed event", () => {
    const steps = [step(1, "done")];
    expect(upsertAgentStep(steps, {} as AgentStep)).toBe(steps);
  });
});
