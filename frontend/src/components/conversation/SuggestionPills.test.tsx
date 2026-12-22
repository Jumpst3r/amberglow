// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import SuggestionPills from "./SuggestionPills";
import { replySuggestions } from "../../lib/replySuggestions";
import { CompletedFollowUp } from "./FollowUpSection";
import type { ConversationData } from "../../types/conversation";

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

const suggestions = [
  { label: "How does the replicated log order writes?", question: "How does the replicated log order writes?", doc_id: "a" },
  { label: "Register allocation in optimizing compilers", question: "What does “Register allocation in optimizing compilers” say about this?", doc_id: "b" },
];

function reply(status: string | undefined, list: unknown = suggestions): ConversationData {
  return {
    id: "c1",
    query: "describe how the replikated log works",
    status,
    structured_answer: JSON.stringify({
      tldr: "I need a more specific research question to search your library.",
      parts: [{ markdown: "Please specify the paper, collection, concept, method, or result you want to investigate.", references: [] }],
      suggestions: list,
    }),
  };
}

describe("replySuggestions", () => {
  it("offers the suggestions of a clarification and of an insufficient-evidence reply", () => {
    expect(replySuggestions(reply("needs_clarification")).map((s) => s.question)).toEqual(suggestions.map((s) => s.question));
    expect(replySuggestions(reply("insufficient_evidence"))).toHaveLength(2);
  });

  it("offers them on a reloaded reply, whose status is not stored", () => {
    expect(replySuggestions(reply(undefined))).toHaveLength(2);
  });

  it("offers none for any other reply", () => {
    for (const status of ["grounded", "out_of_scope", "ungrounded_answer"]) {
      expect(replySuggestions(reply(status))).toEqual([]);
    }
    expect(replySuggestions(null)).toEqual([]);
    expect(replySuggestions({ structured_answer: JSON.stringify({ tldr: "t", parts: [] }) })).toEqual([]);
  });

  it("drops malformed and duplicate items and keeps at most four", () => {
    const list = [
      { label: "", question: "Q1" },
      { label: "L1", question: "Q1" },
      { question: 3 },
      null,
      { label: "L2", question: "Q2" },
      { label: "L3", question: "Q3" },
      { label: "L4", question: "Q4" },
      { label: "L5", question: "Q5" },
    ];
    expect(replySuggestions(reply("needs_clarification", list))).toEqual([
      { label: "Q1", question: "Q1" },
      { label: "L2", question: "Q2" },
      { label: "L3", question: "Q3" },
      { label: "L4", question: "Q4" },
    ]);
  });
});

describe("SuggestionPills", () => {
  it("renders the pills as buttons in a labelled group", () => {
    const el = mount(<SuggestionPills suggestions={replySuggestions(reply("needs_clarification"))} onSelect={() => {}} />);
    const group = el.querySelector('[aria-label="Suggested questions"]');
    expect(group).not.toBeNull();
    const buttons = el.querySelectorAll("button");
    expect(buttons).toHaveLength(2);
    expect(buttons[1].textContent).toBe("Register allocation in optimizing compilers");
    expect(buttons[1].getAttribute("title")).toBe(suggestions[1].question);
    // A plain label inside a conversation: headings make the answer outline.
    expect(el.querySelector("h2")).toBeNull();
  });

  it("renders nothing for an empty list", () => {
    const el = mount(<SuggestionPills suggestions={[]} onSelect={() => {}} />);
    expect(el.innerHTML).toBe("");
  });

  it("asks the clicked question", () => {
    const onSelect = vi.fn();
    const el = mount(<SuggestionPills suggestions={replySuggestions(reply("insufficient_evidence"))} onSelect={onSelect} />);
    act(() => el.querySelectorAll("button")[1].click());
    expect(onSelect).toHaveBeenCalledWith(suggestions[1].question);
  });
});

describe("CompletedFollowUp suggestions", () => {
  const props = { activePdf: null, onCiteClick: () => {}, onOpenStepPaper: () => {} };

  it("submits a clicked pill as the next follow-up", () => {
    const onAsk = vi.fn();
    const el = mount(<CompletedFollowUp {...props} followUp={reply("needs_clarification")} onAskSuggestion={onAsk} />);
    const pill = Array.from(el.querySelectorAll<HTMLButtonElement>('[aria-label="Suggested questions"] button'))[0];
    expect(pill).toBeDefined();
    act(() => pill.click());
    expect(onAsk).toHaveBeenCalledWith(suggestions[0].question);
  });

  it("shows no pills on a grounded answer, or without a way to ask", () => {
    let el = mount(<CompletedFollowUp {...props} followUp={reply("grounded")} onAskSuggestion={() => {}} />);
    expect(el.querySelector('[aria-label="Suggested questions"]')).toBeNull();
    act(() => root?.unmount());
    host?.remove();
    el = mount(<CompletedFollowUp {...props} followUp={reply("needs_clarification")} />);
    expect(el.querySelector('[aria-label="Suggested questions"]')).toBeNull();
  });
});
