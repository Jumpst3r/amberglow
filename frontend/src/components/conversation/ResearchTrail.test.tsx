// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import ResearchTrail from "./ResearchTrail";
import { LivePipelineStatus } from "../OnboardingOverlay";
import type { AnswerStats } from "../../types/conversation";
import type { PipelineStage, StageStatus } from "../../hooks/useStreamingConversation";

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
});

const stats: AnswerStats = {
  research_trigger: "beyond_library",
  research_stop: "reader",
  research_steps: [
    {
      step: 1, action: "search_library", label: "Searched your library", status: "done", result: "Found 9 passages in 1 paper",
      papers: [{ doc_id: "d1", title: "Library Paper", passages: 9, page: 7, new: true }],
    },
    {
      step: 2, action: "search_external", label: "Searching OpenAlex for “scene graphs”", status: "done", result: "Found 2 papers outside your library",
      papers: [
        { doc_id: "external:10.1/a", title: "Outside A", passages: 1, external: true, new: true, url: "https://example.org/a" },
        { doc_id: "external:10.1/b", title: "Outside B", passages: 1, external: true, new: true },
      ],
    },
    { step: 3, action: "read_paper", label: "Reading “Library Paper”", status: "skipped", result: "Stopped to answer now" },
  ],
};

describe("ResearchTrail", () => {
  it("sums up the research and opens onto its steps", () => {
    const onOpen = vi.fn();
    const el = mount(<ResearchTrail stats={stats} onOpen={onOpen} />);
    const toggle = el.querySelector<HTMLButtonElement>(".research-trail__toggle")!;
    expect(toggle.textContent).toContain("3 steps · 3 papers found · 2 outside your library");
    expect(el.querySelector(".research-trail__steps")).toBeNull();

    act(() => toggle.click());
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(el.querySelectorAll(".research-trail__step")).toHaveLength(3);
    expect(el.querySelector(".research-trail__reason")?.textContent).toContain("you asked for the answer");

    const outside = [...el.querySelectorAll<HTMLButtonElement>(".timeline__paper")].find((b) => b.textContent?.includes("Outside A"))!;
    act(() => outside.click());
    expect(onOpen).toHaveBeenCalledWith({ docId: "external:10.1/a", page: 1, url: "https://example.org/a" });
  });

  it("shows nothing for an answer that was not researched", () => {
    const el = mount(<ResearchTrail stats={{ citations_kept: 3, citations_dropped: 0 }} onOpen={() => {}} />);
    expect(el.querySelector(".research-trail")).toBeNull();
  });
});

describe("Answer now", () => {
  const stages = (research: StageStatus) => ({
    warming: "pending", contextualize: "pending", rewrite: "done", search: "done", rerank: "done",
    read: "pending", generating: "pending", critique: "pending", research,
  }) as Record<PipelineStage, StageStatus>;

  it("is offered only while research runs", () => {
    const onAnswerNow = vi.fn();
    let el = mount(<LivePipelineStatus stages={stages("running")} onAnswerNow={onAnswerNow} onStop={() => {}} />);
    const button = el.querySelector<HTMLButtonElement>(".conv-stream__answer-now")!;
    act(() => button.click());
    expect(onAnswerNow).toHaveBeenCalledTimes(1);
    act(() => root?.unmount());
    host?.remove();

    el = mount(<LivePipelineStatus stages={stages("done")} onAnswerNow={onAnswerNow} onStop={() => {}} />);
    expect(el.querySelector(".conv-stream__answer-now")).toBeNull();
  });

  it("says it is wrapping up once pressed", () => {
    const el = mount(<LivePipelineStatus stages={stages("running")} onAnswerNow={() => {}} answerNowSent />);
    const button = el.querySelector<HTMLButtonElement>(".conv-stream__answer-now")!;
    expect(button.disabled).toBe(true);
    expect(button.textContent).toBe("Answering…");
    expect(el.querySelector(".conv-stream__hint")?.textContent).toContain("Wrapping up");
  });
});
