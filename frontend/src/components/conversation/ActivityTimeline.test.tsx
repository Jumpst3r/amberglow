// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { ActivityTimeline } from "./ActivityTimeline";
import { timelineNodes } from "../../lib/activityTimeline";
import { parsePlan, type AgentStep, type PipelineStage, type StageStatus } from "../../hooks/useStreamingConversation";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;
afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function mount(node: React.ReactNode): HTMLDivElement {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(node));
  return host;
}

function button(el: HTMLElement, name: RegExp): HTMLButtonElement {
  const hit = [...el.querySelectorAll("button")].find((b) => name.test(b.getAttribute("aria-label") ?? ""));
  if (!hit) throw new Error(`no button ${name}`);
  return hit;
}

const stages = (on: Partial<Record<PipelineStage, StageStatus>>): Record<PipelineStage, StageStatus> => ({
  warming: "pending", contextualize: "pending", rewrite: "pending", search: "pending", rerank: "pending",
  read: "pending", generating: "pending", critique: "pending", research: "pending", ...on,
});

const libraryStep: AgentStep = {
  step: 1, action: "search_library", label: "Searched your library", status: "done",
  result: "Found 4 passages in 2 papers",
  papers: [
    { doc_id: "d1", title: "Sparse Attention", authors: "Ada Lovelace, Alan Turing", year: "2021", page: 3, passages: 3, new: true },
    { doc_id: "d2", title: "Linear Transformers", page: 7, passages: 1, new: true },
  ],
};
const externalStep: AgentStep = {
  step: 2, action: "search_external", label: "Searching OpenAlex for “sparse attention”", status: "done",
  result: "Found 1 paper outside your library",
  papers: [{ doc_id: "external:10.1/x", title: "Outside Paper", year: "2024", passages: 1, new: true, external: true, url: "https://example.org/x" }],
};

describe("timelineNodes", () => {
  it("orders the plan, the first search, the research reason, research steps, then writing", () => {
    const nodes = timelineNodes({
      plan: { standalone: "How does sparse attention scale?", queries: ["sparse attention scaling"], intent: "lookup", research: "beyond_library" },
      stages: stages({ rewrite: "done", search: "done", rerank: "done", research: "done", generating: "running" }),
      agentSteps: [libraryStep, externalStep],
      researchReason: "beyond_library",
      shortlistCount: 3,
    });
    expect(nodes.map((n) => n.kind)).toEqual(["plan", "step", "research", "step", "shortlist", "write"]);
    expect(nodes[0].detail).toContain("How does sparse attention scale?");
    expect(nodes[2].detail).toBe("The question reaches beyond your library.");
    expect(nodes[1].collapsed).toBe(false);
    expect(nodes[5].state).toBe("active");
  });

  it("collapses the first search's papers into the shortlist when nothing more was searched", () => {
    const nodes = timelineNodes({
      plan: null, stages: stages({ rewrite: "done", search: "done", rerank: "done" }),
      agentSteps: [libraryStep], researchReason: null, shortlistCount: 2,
    });
    expect(nodes.find((n) => n.kind === "step")?.collapsed).toBe(true);
  });

  it("falls back to a search entry when the server reports no steps, and shows the final ranking", () => {
    expect(timelineNodes({ plan: null, stages: stages({ search: "running" }), agentSteps: [], researchReason: null, shortlistCount: 0 })
      .map((n) => n.kind)).toEqual(["search"]);
    const ranking = timelineNodes({
      plan: null, stages: stages({ research: "done", rerank: "running" }),
      agentSteps: [libraryStep], researchReason: "deepen", shortlistCount: 0,
    });
    expect(ranking.at(-1)?.kind).toBe("rank");
  });
});

describe("ActivityTimeline", () => {
  it("lists each step's papers as they arrive and opens them", () => {
    const onOpen = vi.fn();
    const el = mount(
      <ActivityTimeline
        plan={null}
        stages={stages({ rewrite: "done", search: "done", rerank: "done", research: "running" })}
        agentSteps={[libraryStep, externalStep]}
        researchReason="thin_evidence"
        shortlist={[]}
        onOpen={onOpen}
      />,
    );
    const text = el.textContent ?? "";
    expect(text).toContain("3 papers found");
    expect(text).toContain("Lovelace & Turing, 2021 · p. 3 · 3 passages");
    expect(text).toContain("abstract · not in your library");
    expect(text).toContain("The first search found too little to answer well.");
    act(() => button(el, /Open Sparse Attention at page 3/).click());
    expect(onOpen).toHaveBeenCalledWith({ docId: "d1", page: 3, url: undefined });
    act(() => button(el, /Outside Paper \(not in your library\)/).click());
    expect(onOpen).toHaveBeenLastCalledWith({ docId: "external:10.1/x", page: 1, url: "https://example.org/x" });
  });
});

describe("parsePlan", () => {
  it("tolerates missing and malformed fields", () => {
    expect(parsePlan({ queries: ["a", 3, " ", "b"], intent: "compare" })).toEqual({ standalone: "", queries: ["a", "b"], intent: "compare", research: "" });
  });
});
