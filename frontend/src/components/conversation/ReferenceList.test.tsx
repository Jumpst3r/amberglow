// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import ReferenceList from "./ReferenceList";
import { LivePipelineStatus } from "../OnboardingOverlay";
import type { CitationItem, Source } from "../../types/conversation";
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

const sources: Source[] = [
  { doc_id: "d1", file_name: "lib.pdf", description: "Library Paper", page: 4, text: "a library passage", score: 0.8 },
  {
    doc_id: "external:10.1/x", file_name: "Outside Paper", description: "Outside Paper", page: 0,
    text: "a synthetic abstract", score: 0.6, version: "2024", external: true, doi: "10.1/x", url: "https://doi.org/10.1/x",
  },
];
const cited: CitationItem[] = [
  { displayNum: 1, sourceIndex: 1, verbatimQuote: "a library passage" } as CitationItem,
  { displayNum: 2, sourceIndex: 2, verbatimQuote: "a synthetic abstract" } as CitationItem,
];

describe("ReferenceList with a paper from outside the library", () => {
  it("marks it, links to it, offers to add it, and shows no page", () => {
    const el = mount(<ReferenceList citedItems={cited} sources={sources} activePdf={null} onOpenPdf={vi.fn()} />);
    const groups = el.querySelectorAll(".reference-group");
    expect(groups).toHaveLength(2);
    const ext = groups[1];
    expect(ext.querySelector(".external-paper__badge")?.textContent).toBe("Not in your library");
    expect(ext.querySelector<HTMLAnchorElement>(".external-paper__link")?.href).toBe("https://doi.org/10.1/x");
    expect(ext.querySelector("button")?.textContent).toContain("Add to library");
    expect(ext.querySelector(".reference-meta")?.textContent).toBe("2024 · abstract");
    expect(groups[0].querySelector(".external-paper")).toBeNull();
  });

  it("offers no add button on a shared, read-only answer", () => {
    const el = mount(<ReferenceList citedItems={cited} sources={sources} activePdf={null} onOpenPdf={vi.fn()} readOnly />);
    expect(el.querySelector(".external-paper__badge")?.textContent).toBe("Outside the library");
    expect(el.querySelector(".external-paper button")).toBeNull();
  });
});

describe("ReferenceList beside a source rail that lists the papers", () => {
  const toggle = (el: HTMLElement) => el.querySelector<HTMLButtonElement>(".reference-toggle")!;

  it("starts closed, and follows the default until the reader chooses", () => {
    const el = mount(<ReferenceList citedItems={cited} sources={sources} activePdf={null} onOpenPdf={vi.fn()} />);
    expect(toggle(el).getAttribute("aria-expanded")).toBe("true");
    // The rail starts listing the papers once the answer has its citations.
    act(() => root!.render(<ReferenceList citedItems={cited} sources={sources} activePdf={null} onOpenPdf={vi.fn()} startClosed />));
    expect(toggle(el).getAttribute("aria-expanded")).toBe("false");
    act(() => toggle(el).click());
    expect(toggle(el).getAttribute("aria-expanded")).toBe("true");
    // The reader's choice outlasts a later change of default.
    act(() => root!.render(<ReferenceList citedItems={cited} sources={sources} activePdf={null} onOpenPdf={vi.fn()} />));
    act(() => root!.render(<ReferenceList citedItems={cited} sources={sources} activePdf={null} onOpenPdf={vi.fn()} startClosed />));
    expect(toggle(el).getAttribute("aria-expanded")).toBe("true");
  });
});

describe("LivePipelineStatus while the server researches", () => {
  const stages = {
    warming: "pending", contextualize: "pending", rewrite: "done", search: "done", rerank: "pending",
    read: "pending", generating: "pending", critique: "pending", research: "running",
  } as Record<PipelineStage, StageStatus>;

  it("lists the research steps and captions the running one", () => {
    const el = mount(
      <LivePipelineStatus
        stages={stages}
        agentSteps={[
          { step: 1, action: "search_library", label: "Searching your library", status: "done", result: "Found 8 new passages" },
          { step: 2, action: "search_external", label: "Searching OpenAlex for “sparse attention”", status: "running" },
        ]}
      />,
    );
    const steps = el.querySelectorAll(".conv-stream__agent-step");
    expect(steps).toHaveLength(2);
    expect(steps[0].textContent).toContain("Found 8 new passages");
    expect(steps[1].className).toContain("--running");
    expect(el.querySelector(".conv-stream__phase")?.textContent).toBe("Searching OpenAlex for “sparse attention”");
    expect([...el.querySelectorAll(".conv-stream__step-label")].map((s) => s.textContent)).toContain("Research");
  });
});
