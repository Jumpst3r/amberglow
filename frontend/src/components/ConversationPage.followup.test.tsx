// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, useSyncExternalStore } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import type { ConversationData } from "../types/conversation";

// The follow-up stream is driven by the test: each query's state is set by
// hand, as the server's events would set it.
const fake = vi.hoisted(() => {
  const states = new Map<string, Record<string, unknown>>();
  const listeners = new Set<() => void>();
  let version = 0;
  const retry = vi.fn();
  const cancel = vi.fn();
  return {
    states,
    retry,
    cancel,
    subscribe(l: () => void) { listeners.add(l); return () => listeners.delete(l); },
    version: () => version,
    set(query: string, patch: Record<string, unknown>) {
      states.set(query, { ...(states.get(query) ?? {}), ...patch });
      version++;
      for (const l of listeners) l();
    },
    asked: [] as (string | null)[],
    about: new Map<string, unknown>(),
  };
});

vi.mock("../hooks/useStreamingConversation", async (importOriginal) => {
  const real = await importOriginal<typeof import("../hooks/useStreamingConversation")>();
  return {
    ...real,
    useStreamingConversation: (...args: Parameters<typeof real.useStreamingConversation>) => {
      const query = args[0];
      if (query) fake.about.set(query, args[11] ?? null);
      useSyncExternalStore(fake.subscribe, fake.version);
      fake.asked.push(query);
      const own = query ? fake.states.get(query) : undefined;
      return {
        ...real.initialState(),
        answerFade: null,
        answerNowSent: false,
        abort: () => {},
        cancel: fake.cancel,
        retry: fake.retry,
        answerNow: () => {},
        ...own,
      };
    },
  };
});

const getConversation = vi.fn();
vi.mock("../lib/conversationCache", () => ({
  getConversation: (id: string) => getConversation(id),
  forgetConversation: () => {},
  prefetchConversation: () => {},
}));

const scrollToTopOfColumn = vi.fn();
vi.mock("./conversation/scrollColumn", () => ({
  scrollToTopOfColumn: (...args: unknown[]) => scrollToTopOfColumn(...args),
}));

import ConversationPage from "./ConversationPage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const answer = (text: string) => JSON.stringify({ tldr: "Short.", parts: [{ markdown: text, references: [] }] });

function conversation(followUps: ConversationData[] = []): ConversationData {
  return {
    id: "c1",
    query: "how does the replicated log order writes",
    structured_answer: answer("A single leader orders every write."),
    sources: [],
    follow_ups: followUps,
  };
}

const PENDING = {
  warming: "pending", contextualize: "pending", rewrite: "pending", search: "pending", rerank: "pending",
  read: "pending", generating: "pending", critique: "pending", research: "pending",
} as const;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function open(conv: ConversationData) {
  getConversation.mockResolvedValue(conv);
  await act(async () => {
    root!.render(
      <MemoryRouter initialEntries={["/conversation/c1"]}>
        <Routes>
          <Route path="/conversation/:id" element={<ConversationPage />} />
        </Routes>
      </MemoryRouter>,
    );
  });
}

const composer = () => host!.querySelector<HTMLTextAreaElement>(".followup-dock textarea")!;
const turns = () => [...host!.querySelectorAll<HTMLElement>(".followup-section")];
const flushFrame = () => act(() => new Promise<void>((r) => requestAnimationFrame(() => r())));

async function ask(q: string) {
  const box = composer();
  await act(async () => {
    const setValue = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    setValue.call(box, q);
    box.dispatchEvent(new Event("input", { bubbles: true }));
  });
  box.focus();
  await act(async () => {
    box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
  });
  await flushFrame();
}

beforeEach(() => {
  fake.states.clear();
  fake.retry.mockReset();
  fake.cancel.mockReset();
  fake.asked.length = 0;
  fake.about.clear();
  scrollToTopOfColumn.mockReset();
  getConversation.mockReset();
  vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 404 })));
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("IntersectionObserver", class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } });
  // A desktop with a mouse: not a phone, keyboard at hand.
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query.includes("pointer: fine"),
    media: query,
    addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {},
  }));
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  vi.unstubAllGlobals();
});

describe("ConversationPage follow-ups", () => {
  it("shows a compact status line, not the first question's progress panel, and scrolls once", async () => {
    await open(conversation());
    await ask("How are leaders elected?");
    expect(fake.asked).toContain("How are leaders elected?");

    await act(async () => {
      fake.set("How are leaders elected?", { startedAt: Date.now(), stages: { ...PENDING, search: "running" } });
    });
    const turn = turns()[0];
    expect(turn.querySelector(".conversation-query p")!.textContent).toBe("How are leaders elected?");
    const status = turn.querySelector('[data-testid="followup-status"]');
    expect(status).not.toBeNull();
    expect(status!.textContent).toContain("Searching your library");
    // None of the first question's panel: no step trail, hint or bars.
    expect(host!.querySelector(".conv-stream")).toBeNull();
    expect(host!.querySelector(".conv-stream__steps")).toBeNull();
    // The rail keeps its hint rather than switching to the progress timeline.
    expect(host!.querySelector(".pdf-placeholder")).not.toBeNull();

    expect(scrollToTopOfColumn).toHaveBeenCalledTimes(1);
    expect(scrollToTopOfColumn.mock.calls[0][0]).toBe(turn);

    // Text streaming in does not scroll the page again.
    await act(async () => {
      fake.set("How are leaders elected?", { stages: { ...PENDING, search: "done", generating: "running" }, markdownChunks: "Candidates ask for votes." });
    });
    await flushFrame();
    await act(async () => {
      fake.set("How are leaders elected?", { markdownChunks: "Candidates ask for votes.\n\nA majority wins." });
    });
    await flushFrame();
    expect(turn.textContent).toContain("A majority wins.");
    expect(turn.querySelector('[data-testid="followup-status"]')).toBeNull();
    expect(scrollToTopOfColumn).toHaveBeenCalledTimes(1);
  });

  it("keeps the composer open while the follow-up runs: a draft waits there and is sent after", async () => {
    await open(conversation());
    await ask("How are leaders elected?");
    expect(composer().disabled).toBe(false);
    expect(composer().value).toBe("");
    expect(document.activeElement).toBe(composer());

    // Enter on the next question does not send it yet, and says so.
    await ask("And how long do elections take?");
    expect(composer().value).toBe("And how long do elections take?");
    expect(fake.asked).not.toContain("And how long do elections take?");
    expect(host!.querySelector(".followup-bar__held")!.textContent).toContain("once this answer is done");

    await act(async () => {
      fake.set("How are leaders elected?", {
        markdownChunks: "Candidates ask for votes.",
        finalData: { id: "fu1", query: "How are leaders elected?", structured_answer: answer("Candidates ask for votes.") },
      });
    });
    expect(host!.querySelector(".followup-bar__held")!.textContent).toBe("");
    expect(turns()[0].querySelector(':scope > [role="status"]')!.textContent).toBe("Answer ready.");
    await ask("And how long do elections take?");
    expect(composer().value).toBe("");
    expect(fake.asked).toContain("And how long do elections take?");
    // A turn that is no longer the latest has nothing left to announce.
    expect(turns()[0].querySelector(':scope > [role="status"]')!.textContent).toBe("");
  });

  it("turns Send into Stop while the follow-up runs, also once text is arriving", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    try {
      await open(conversation());
      await ask("How are leaders elected?");
      const button = () => host!.querySelector<HTMLButtonElement>(".followup-dock button")!;
      expect(button().getAttribute("aria-label")).toBe("Stop answering");
      // The second half of a double click on Send stops nothing.
      await act(async () => button().click());
      expect(fake.cancel).not.toHaveBeenCalled();

      await act(async () => {
        fake.set("How are leaders elected?", { stages: { ...PENDING, generating: "running" }, markdownChunks: "Candidates ask for votes." });
      });
      expect(turns()[0].querySelector(".streaming-cursor")).not.toBeNull();
      vi.setSystemTime(Date.now() + 1000);
      await act(async () => button().click());
      expect(fake.cancel).toHaveBeenCalledTimes(1);

      // What had arrived stays, no longer as if it were being written.
      const turn = turns()[0];
      expect(turn.textContent).toContain("Candidates ask for votes.");
      expect(turn.querySelector(".streaming-cursor")).toBeNull();
      expect(turn.getAttribute("aria-busy")).toBeNull();
      expect(turn.querySelector(".stopped-panel")!.textContent).toContain("not saved");
      expect(button().getAttribute("aria-label")).toBe("Send");

      const again = [...turn.querySelectorAll("button")].find((b) => b.textContent === "Ask again")!;
      await act(async () => again.click());
      expect(fake.retry).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("shows a failed follow-up as one line with a retry, keeping the conversation", async () => {
    await open(conversation());
    await ask("How are leaders elected?");
    await act(async () => {
      fake.set("How are leaders elected?", { error: { error: "llm_error", message: "The model did not respond." } });
    });
    const alert = turns()[0].querySelector('[role="alert"]');
    expect(alert).not.toBeNull();
    expect(alert!.textContent).toContain("The model did not respond.");
    expect(host!.querySelector(".conversation-error-card")).toBeNull();
    expect(host!.querySelector(".conversation-query h1")!.textContent).toContain("replicated log");
    expect(composer().disabled).toBe(false);

    const retry = [...alert!.querySelectorAll("button")].find((b) => b.textContent === "Try again")!;
    await act(async () => retry.click());
    expect(fake.retry).toHaveBeenCalledTimes(1);
  });

  it("offers no retry when the account is out of AI credits", async () => {
    await open(conversation());
    await ask("How are leaders elected?");
    await act(async () => {
      fake.set("How are leaders elected?", { error: { error: "ai_credits_exhausted", message: "No AI credits left this month." } });
    });
    const alert = turns()[0].querySelector('[role="alert"]')!;
    expect([...alert.querySelectorAll("button")].some((b) => b.textContent === "Try again")).toBe(false);
  });

  it("replaces the streamed answer with the saved one in place, leaving earlier turns mounted", async () => {
    const earlier: ConversationData = { id: "fu0", query: "what is a term", structured_answer: answer("A term is an election epoch.") };
    await open(conversation([earlier]));
    const first = turns()[0];
    const firstQuestion = host!.querySelector(".conversation-query h1");

    await ask("How are leaders elected?");
    await act(async () => {
      fake.set("How are leaders elected?", { stages: { ...PENDING, generating: "running" }, markdownChunks: "Candidates ask for votes." });
    });
    const live = turns()[1];
    const liveText = live.querySelector(".answer-text")!;
    expect(live.classList.contains("followup-section--latest")).toBe(true);

    await act(async () => {
      fake.set("How are leaders elected?", {
        stages: { ...PENDING, generating: "done" },
        finalData: { id: "fu1", query: "How are leaders elected?", structured_answer: answer("Candidates ask for votes.") },
      });
    });
    // The same elements, updated: nothing above moved or was drawn again.
    expect(turns()).toHaveLength(2);
    expect(turns()[0]).toBe(first);
    expect(first.isConnected).toBe(true);
    expect(host!.querySelector(".conversation-query h1")).toBe(firstQuestion);
    expect(turns()[1]).toBe(live);
    expect(live.querySelector(".answer-text")).toBe(liveText);
    expect(liveText.textContent).toContain("Candidates ask for votes.");
    // The saved turn is complete (its footer) and keeps its room.
    expect(live.querySelector(".answer-footer")).not.toBeNull();
    expect(live.classList.contains("followup-section--latest")).toBe(true);
  });

  it("asks a clarification pill on a follow-up as the next follow-up", async () => {
    const clarify: ConversationData = {
      id: "fu0",
      query: "describe it",
      structured_answer: JSON.stringify({
        tldr: "I need a more specific question.",
        parts: [{ markdown: "Which part do you mean?", references: [] }],
        suggestions: [{ label: "Leader election", question: "How are leaders elected?" }],
      }),
    };
    await open(conversation([clarify]));
    const pill = [...host!.querySelectorAll<HTMLButtonElement>('[aria-label="Suggested questions"] button')][0];
    expect(pill.textContent).toBe("Leader election");
    await act(async () => pill.click());
    await flushFrame();
    expect(fake.asked).toContain("How are leaders elected?");
    // While it is answered, the earlier reply offers no more pills.
    expect(host!.querySelector('[aria-label="Suggested questions"]')).toBeNull();
    expect(turns()[1].querySelector(".conversation-query p")!.textContent).toBe("How are leaders elected?");
    expect(scrollToTopOfColumn).toHaveBeenCalledTimes(1);
  });

  const withFigure = (): ConversationData => ({
    ...conversation(),
    structured_answer: JSON.stringify({ tldr: "", parts: [{ markdown: "Throughput rises with batching.", references: [], figures: [1] }] }),
    sources: [{
      doc_id: "d1", file_name: "logs.pdf", description: "A replicated log", page: 4, score: 1, text: "Figure 2: Throughput.",
      figure: { key: "figure-2", kind: "figure", label: "Figure 2", caption: "Figure 2: Throughput.", width: 800, height: 400 },
    }],
  });
  const card = (within: Element) => within.querySelector(".about-card");

  it("asks about a figure: from its link into the composer and onto the turn", async () => {
    await open(withFigure());
    const link = host!.querySelector<HTMLButtonElement>('[aria-label="Ask about Figure 2"]')!;
    await act(async () => link.click());
    expect(document.activeElement).toBe(composer());
    expect(composer().placeholder).toBe("Ask about Figure 2…");
    expect(card(host!.querySelector(".followup-dock")!)!.textContent).toContain("A replicated log");

    await ask("why does it flatten?");
    expect(fake.about.get("why does it flatten?")).toMatchObject({ doc_id: "d1", figure: "figure-2" });
    expect(card(turns()[0])!.textContent).toContain("Figure 2");
    // The next question is about nothing in particular.
    expect(card(host!.querySelector(".followup-dock")!)).toBeNull();

    // The saved turn says so itself, as it does after a reload.
    await act(async () => fake.set("why does it flatten?", { finalData: { id: "fu1", query: "why does it flatten?", structured_answer: answer("The disk."), about: { doc_id: "d1", figure: "figure-2", kind: "figure", label: "Figure 2", paper: "A replicated log" } } }));
    expect(card(turns()[0])!.textContent).toContain("Figure 2");
    await ask("and then?");
    expect(fake.about.get("and then?")).toBeNull();
    expect(card(turns()[1])).toBeNull();
  });

  it("lets go of what it would ask about, with the draft kept", async () => {
    await open(withFigure());
    await act(async () => host!.querySelector<HTMLButtonElement>('[aria-label="Ask about Figure 2"]')!.click());
    await act(async () => { composer().dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })); });
    expect(card(host!)).toBeNull();
    expect(composer().placeholder).toBe("Ask a follow-up question…");
  });

  it("asks about text selected in a saved answer", async () => {
    await open(conversation([{ id: "fu0", query: "and reads?", structured_answer: answer("Reads go to any **replica** that is current."), sources: [] }]));
    const text = turns()[0].querySelector(".answer-text p")!;
    Range.prototype.getClientRects = () => [{ top: 300, bottom: 320, left: 100, width: 200, height: 20 }] as unknown as DOMRectList;
    await act(async () => {
      const range = document.createRange();
      range.selectNodeContents(text);
      window.getSelection()!.removeAllRanges();
      window.getSelection()!.addRange(range);
      document.dispatchEvent(new Event("pointerup"));
      await new Promise((r) => setTimeout(r, 250));
    });
    const button = host!.querySelector<HTMLButtonElement>(".ask-selection")!;
    await act(async () => button.click());
    expect(host!.querySelector(".ask-selection")).toBeNull();
    expect(card(host!.querySelector(".followup-dock")!)!.textContent).toContain("Reads go to any replica that is current.");
    await ask("how is that known?");
    expect(fake.about.get("how is that known?")).toEqual({ text: "Reads go to any replica that is current.", conversation_id: "fu0" });
  });
});
