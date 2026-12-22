// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import FollowUpStatus from "./FollowUpStatus";
import { initialState, type AgentStep } from "../../hooks/useStreamingConversation";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

function mount(node: React.ReactNode) {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(node));
  return host;
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

const stages = initialState().stages;
const steps: AgentStep[] = [
  { step: 1, action: "search", label: "Searching your library", status: "done", result: "8 passages in 2 papers" },
  { step: 2, action: "search", label: "Searching for election timeouts", status: "running" },
];

describe("FollowUpStatus", () => {
  it("is a few words saying what happens now, and nothing else", () => {
    const el = mount(<FollowUpStatus stages={{ ...stages, search: "running" }} agentSteps={steps.slice(0, 1)} startedAt={Date.now()} />);
    expect(el.querySelector('[role="status"]')!.textContent).toBe("Searching your library…");
    // No step trail, research log or hint before research runs.
    expect(el.querySelector("ol")).toBeNull();
    expect(el.querySelector(".fu-status__note")).toBeNull();
    // Stop is in the composer.
    expect(el.querySelector("button")).toBeNull();
  });

  it("lists research's steps, and offers Answer now, once research runs", () => {
    const onAnswerNow = vi.fn();
    const el = mount(
      <FollowUpStatus stages={{ ...stages, search: "done", research: "running" }} agentSteps={steps} startedAt={Date.now()} onAnswerNow={onAnswerNow} />,
    );
    expect(el.querySelector('[role="status"]')!.textContent).toBe("Searching for election timeouts…");
    const items = el.querySelectorAll('[aria-label="Research steps"] li');
    expect(items).toHaveLength(2);
    expect(items[0].textContent).toContain("8 passages in 2 papers");
    expect(el.querySelector(".fu-status__note")!.textContent).toContain("a minute or two");
    const now = [...el.querySelectorAll("button")].find((b) => b.textContent === "Answer now")!;
    act(() => now.click());
    expect(onAnswerNow).toHaveBeenCalled();
  });

  it("marks its research log as shown in the rail", () => {
    const el = mount(<FollowUpStatus stages={{ ...stages, research: "running" }} agentSteps={steps} trailInRail />);
    expect(el.querySelector(".fu-status--trail-in-rail")).not.toBeNull();
  });

  it("says when it is taking longer than usual", () => {
    const el = mount(<FollowUpStatus stages={{ ...stages, search: "running" }} startedAt={Date.now() - 120_000} />);
    expect(el.querySelector(".fu-status__note")!.textContent).toContain("Taking longer than usual");
    expect(el.querySelector(".fu-status__note")!.textContent).toContain("2m 00s");
  });
});
