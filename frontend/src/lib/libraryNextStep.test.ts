import { describe, it, expect } from "vitest";
import { libraryNextStep, GROW_MAX_PAPERS } from "./libraryNextStep";
import type { UserDocument } from "../types/library";

const doc = (i: number, indexed = true): UserDocument =>
  ({ id: `d${i}`, file_name: `p${i}.pdf`, description: `Paper ${i}`, chunk_count: indexed ? 10 : 0, created_at: `2026-01-0${(i % 9) + 1}` }) as unknown as UserDocument;
const none = { ask: false, grow: false };

describe("libraryNextStep", () => {
  it("says nothing while the chat list is unknown", () => {
    expect(libraryNextStep({ documents: [doc(1)], conversationCount: null, dismissed: none })).toBeNull();
  });

  it("says nothing for an empty library", () => {
    expect(libraryNextStep({ documents: [], conversationCount: 0, dismissed: none })).toBeNull();
  });

  it("offers a question once a paper is indexed and nothing has been asked", () => {
    const step = libraryNextStep({ documents: [doc(1)], conversationCount: 0, dismissed: none });
    expect(step?.kind).toBe("ask");
  });

  it("waits for indexing before offering a question", () => {
    expect(libraryNextStep({ documents: [doc(1, false)], conversationCount: 0, dismissed: none })).toBeNull();
  });

  it("says the question is coming while unindexed papers are still importing", () => {
    const step = libraryNextStep({ documents: [doc(1, false)], conversationCount: 0, dismissed: none, importing: true });
    expect(step?.kind).toBe("preparing");
  });

  it("prefers the question over the wait once any paper is indexed", () => {
    const step = libraryNextStep({ documents: [doc(1, false), doc(2)], conversationCount: 0, dismissed: none, importing: true });
    expect(step?.kind).toBe("ask");
  });

  it("does not move on to growing the library before the first question", () => {
    expect(libraryNextStep({ documents: [doc(1)], conversationCount: 0, dismissed: { ask: true, grow: false } })).toBeNull();
  });

  it("suggests bringing more papers in after the first answer", () => {
    expect(libraryNextStep({ documents: [doc(1)], conversationCount: 1, dismissed: none })?.kind).toBe("grow");
  });

  it("stops suggesting once dismissed or once the library has grown", () => {
    expect(libraryNextStep({ documents: [doc(1)], conversationCount: 1, dismissed: { ask: false, grow: true } })).toBeNull();
    const many = Array.from({ length: GROW_MAX_PAPERS }, (_, i) => doc(i));
    expect(libraryNextStep({ documents: many, conversationCount: 3, dismissed: none })).toBeNull();
  });
});
