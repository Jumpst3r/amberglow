import { describe, expect, it } from "vitest";
import { initialState, reduceStreamEvent, visibleAnswer } from "./useStreamingConversation";

function play(events: Array<[string, Record<string, unknown>]>) {
  return events.reduce((s, [ev, data]) => reduceStreamEvent(s, ev, data), initialState());
}

describe("provisional answer text", () => {
  it("shows the answer as it is written, then the verified copy in its place", () => {
    let s = play([
      ["tldr_pending", { tldr: "Quadratic." }],
      ["part_pending", { chunk: "It is quad" }],
      ["part_pending", { chunk: "ratic {cite:0}." }],
    ]);
    expect(visibleAnswer(s)).toEqual({ tldr: "Quadratic.", markdown: "It is quadratic {cite:0}." });

    s = play([
      ["tldr_pending", { tldr: "Quadratic." }],
      ["part_pending", { chunk: "It is quadratic {cite:0}." }],
      ["tldr", { tldr: "Quadratic." }],
      ["markdown_delta", { chunk: "It is quadratic {cite:0}." }],
      ["part_end", { references: [{ source_index: 1, quote: "q" }] }],
      ["part_pending", { chunk: "\n\nSecond" }],
    ]);
    expect(visibleAnswer(s).markdown).toBe("It is quadratic {cite:0}.\n\nSecond");
    expect(s.pendingTldr).toBeNull();
  });

  it("takes back a part that fails, and the whole draft when nothing passes", () => {
    let s = play([
      ["tldr_pending", { tldr: "Draft." }],
      ["part_pending", { chunk: "Made up" }],
      ["pending_reset", { scope: "part" }],
    ]);
    expect(visibleAnswer(s)).toEqual({ tldr: "Draft.", markdown: "" });

    s = reduceStreamEvent(s, "pending_reset", { scope: "answer" });
    expect(visibleAnswer(s)).toEqual({ tldr: null, markdown: "" });
  });

  it("puts a part's figures below it as blocks of their own", () => {
    const s = play([
      ["markdown_delta", { chunk: "First." }],
      ["part_end", { references: [], figures: [7, 9] }],
      ["markdown_delta", { chunk: "\n\nSecond." }],
      ["part_end", { references: [] }],
    ]);
    expect(visibleAnswer(s).markdown).toBe("First.\n\n{fig:7}\n\n{fig:9}\n\nSecond.");
  });

  it("holds back a citation marker still being written", () => {
    for (const tail of ["{", "{c", "{cite", "{cite:", "{cite:12"]) {
      const s = play([["part_pending", { chunk: `Claim ${tail}` }]]);
      expect(visibleAnswer(s).markdown).toBe("Claim ");
    }
    const closed = play([["part_pending", { chunk: "Claim {cite:1} and {x}" }]]);
    expect(visibleAnswer(closed).markdown).toBe("Claim {cite:1} and {x}");
  });

  it("clears the provisional text when the answer ends", () => {
    const s = play([
      ["part_pending", { chunk: "half" }],
      ["error", { error: "llm_error", message: "x" }],
    ]);
    expect(visibleAnswer(s).markdown).toBe("");
  });
});
