import { describe, it, expect } from "vitest";
import { EXAMPLE_FIRST_QUESTION, firstQuestionState, firstQuestionSubject, isIndexed, isWebPageQuestion } from "./firstQuestion";
import { EXAMPLE_COLLECTION_NAME, EXAMPLE_PAPERS } from "./exampleCollection";
import type { UserDocument } from "../types/library";

const doc = (over: Partial<UserDocument>): UserDocument =>
  ({ id: "x", file_name: "x.pdf", description: "", collection: "", chunk_count: 10, created_at: "2026-01-01", ...over }) as UserDocument;

describe("firstQuestionState", () => {
  it("offers nothing until a paper is indexed", () => {
    expect(firstQuestionState([])).toBeNull();
    expect(firstQuestionState([doc({ chunk_count: 0 })])).toBeNull();
  });

  it("asks about the newest indexed paper on its own, by name", () => {
    const state = firstQuestionState([
      doc({ id: "old", description: "Old paper", created_at: "2026-01-01" }),
      doc({ id: "new", description: "New paper.pdf", created_at: "2026-02-01" }),
      doc({ id: "ref", description: "Reference only", created_at: "2026-03-01", chunk_count: 0 }),
    ]);
    expect(state?.docId).toBe("new");
    expect(state?.query).toContain('"New paper"');
  });

  it("prefers a paper to a newer web page, and asks a page what it says", () => {
    const mixed = firstQuestionState([
      doc({ id: "paper", description: "A paper", created_at: "2026-01-01" }),
      doc({ id: "page", description: "A page", created_at: "2026-02-01", item_type: "webpage" }),
    ]);
    expect(mixed?.docId).toBe("paper");
    const pagesOnly = firstQuestionState([doc({ id: "page", description: "A page", item_type: "webpage" })]);
    expect(pagesOnly?.docId).toBe("page");
    expect(pagesOnly?.query).toBe('What are the key points of "A page"?');
    expect(isWebPageQuestion(pagesOnly!.query)).toBe(true);
  });

  it("asks the example shelf as a collection", () => {
    const state = firstQuestionState(EXAMPLE_PAPERS.map((p, i) =>
      doc({ id: `e${i}`, file_name: `${p.arxivId}.pdf`, description: p.title, collection: EXAMPLE_COLLECTION_NAME })));
    expect(state?.collections).toEqual([EXAMPLE_COLLECTION_NAME]);
    expect(state?.docId).toBeUndefined();
  });

  it("does not ask the example question of a user's own shelf with the same name", () => {
    const state = firstQuestionState([doc({ id: "mine", description: "My own paper", collection: EXAMPLE_COLLECTION_NAME })]);
    expect(state?.query).not.toBe(EXAMPLE_FIRST_QUESTION);
    expect(state?.docId).toBe("mine");
  });

  it("asks the example shelf about papers it holds, by name", () => {
    // A question about "these papers" in general retrieves nothing that
    // answers it and comes back as the library-only refusal.
    const named = EXAMPLE_PAPERS.filter((p) =>
      EXAMPLE_FIRST_QUESTION.includes(p.shortName ?? p.title) || EXAMPLE_FIRST_QUESTION.includes(p.title),
    );
    expect(named.length).toBeGreaterThanOrEqual(2);
    expect(EXAMPLE_FIRST_QUESTION).not.toMatch(/these papers/i);
  });

  it("keeps a shared collection as the scope", () => {
    const state = firstQuestionState([doc({})], { id: "abc", name: "Lab reading" });
    expect(state?.collectionId).toBe("abc");
    expect(state?.query).toContain("Lab reading");
  });
});

describe("firstQuestionSubject", () => {
  it("says \"this\" only when there is one to mean", () => {
    expect(firstQuestionSubject(1, false)).toBe("this paper");
    expect(firstQuestionSubject(3, false)).toBe("your newest paper");
    expect(firstQuestionSubject(1, true)).toBe("this page");
    expect(firstQuestionSubject(2, true)).toBe("your newest page");
  });
});

describe("isIndexed", () => {
  it("treats a missing chunk count as not indexed", () => {
    expect(isIndexed({ chunk_count: undefined as unknown as number })).toBe(false);
  });
});
