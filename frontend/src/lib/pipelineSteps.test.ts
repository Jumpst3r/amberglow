import { describe, expect, it } from "vitest";
import { deriveSteps, slowAfterSeconds } from "./pipelineSteps";
import type { PipelineStage, StageStatus } from "../hooks/useStreamingConversation";

const idle: Record<PipelineStage, StageStatus> = {
  warming: "pending", contextualize: "pending", rewrite: "pending", search: "pending",
  rerank: "pending", read: "pending", generating: "pending", critique: "pending",
};
const with_ = (o: Partial<Record<PipelineStage, StageStatus>>) => ({ ...idle, ...o });
const states = (s: ReturnType<typeof deriveSteps>) => s.map((x) => `${x.id}:${x.state}`).join(" ");

describe("deriveSteps", () => {
  it("starts on Understand", () => {
    expect(states(deriveSteps(idle))).toBe("understand:active search:pending rank:pending write:pending");
  });
  it("follows the stages the server sent", () => {
    expect(states(deriveSteps(with_({ rewrite: "done", search: "done", rerank: "running" }))))
      .toBe("understand:done search:done rank:active write:pending");
    expect(states(deriveSteps(with_({ rewrite: "done", search: "done", rerank: "done", generating: "running" }))))
      .toBe("understand:done search:done rank:done write:active");
  });
  it("treats a waking index as the search step", () => {
    expect(states(deriveSteps(with_({ rewrite: "done", warming: "running" }))))
      .toBe("understand:done search:active rank:pending write:pending");
  });
  it("uses Read for full-text answers", () => {
    expect(states(deriveSteps(with_({ read: "done", generating: "running" }))))
      .toBe("understand:done read:done write:active");
  });
  it("adds Review for self-critique", () => {
    expect(states(deriveSteps(with_({ search: "done", rerank: "done", generating: "running" }), true)))
      .toBe("understand:done search:done rank:done write:active review:pending");
    expect(states(deriveSteps(with_({ search: "done", rerank: "done", generating: "running", critique: "running" }), true)))
      .toBe("understand:done search:done rank:done write:done review:active");
  });
});

describe("slowAfterSeconds", () => {
  it("allows longer when the answer is self-reviewed", () => {
    expect(slowAfterSeconds(deriveSteps(idle))).toBe(25);
    expect(slowAfterSeconds(deriveSteps(idle, true))).toBe(75);
  });
  it("allows more time for each further revision", () => {
    expect(slowAfterSeconds(deriveSteps(idle, true), 2)).toBe(105);
  });
});
