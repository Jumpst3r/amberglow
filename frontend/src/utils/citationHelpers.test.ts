import { describe, it, expect } from "vitest";
import { followUpCitations, parseCitationsFromMarkdown, sharedReferenceItems } from "./citationHelpers";
import type { ConversationData, Source } from "../types/conversation";

const src = (doc_id: string, text: string): Source => ({ doc_id, file_name: `${doc_id}.pdf`, page: 1, text, score: 1 });

describe("sharedReferenceItems", () => {
  it("numbers references as the answer's superscripts are, not by retrieval rank", () => {
    const sources = [src("a", "alpha"), src("b", "beta"), src("c", "gamma")];
    // The answer cites source 3 first, then source 1; source 2 is never cited.
    const { citedItems } = parseCitationsFromMarkdown('First [^3|gam] then [^1|alp].');
    const items = sharedReferenceItems(citedItems, sources);
    expect(items).toEqual([
      { sourceIndex: 3, verbatimQuote: "gam", displayNum: 1 },
      { sourceIndex: 1, verbatimQuote: "alp", displayNum: 2 },
    ]);
  });

  it("lists sources in rank order when the answer has no parsed citations", () => {
    const items = sharedReferenceItems([], [src("a", "alpha"), src("b", "beta")]);
    expect(items.map((i) => [i.sourceIndex, i.displayNum, i.verbatimQuote])).toEqual([
      [1, 1, "alpha"],
      [2, 2, "beta"],
    ]);
  });
});

describe("followUpCitations", () => {
  const fu = (structured_answer?: string) =>
    ({ id: "f", query: "q", answer: "", sources: [src("a", "alpha"), src("b", "beta")], structured_answer }) as unknown as ConversationData;

  it("reads a Markdown answer's citations in the order it makes them", () => {
    const { sources, citedItems } = followUpCitations(fu(JSON.stringify({ markdown: "B [^2|bet], then A [^1|alp]." })));
    expect(sources).toHaveLength(2);
    expect(citedItems.map((i) => [i.sourceIndex, i.displayNum])).toEqual([[2, 1], [1, 2]]);
  });

  it("has no citations for an answer without a structured form", () => {
    expect(followUpCitations(fu()).citedItems).toEqual([]);
    expect(followUpCitations(fu("not json")).citedItems).toEqual([]);
  });
});
