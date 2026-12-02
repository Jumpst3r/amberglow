import { describe, expect, it } from "vitest";
import { fuzzyScore, fuzzyMatches, fuzzyHighlight, looseIncludes, normalizeText, boundedEditDistance } from "./fuzzy";

describe("normalizeText", () => {
  it("folds case, punctuation and diacritics", () => {
    expect(normalizeText("AEX-Notify: Architectural Support")).toBe("aex notify architectural support");
    expect(normalizeText("Beyoncé")).toBe("beyonce");
  });
});

describe("boundedEditDistance", () => {
  it("measures small edits and gives up past the bound", () => {
    expect(boundedEditDistance("notify", "notfy", 2)).toBe(1);
    expect(boundedEditDistance("cat", "elephant", 1)).toBeGreaterThan(1);
  });
});

describe("fuzzyScore", () => {
  it("matches a partial word inside a hyphenated title", () => {
    // The case that started this: a substring the old filter never reached.
    expect(fuzzyMatches("notif", "AEX-Notify: Architectural Support for Atomic Exceptions")).toBe(true);
  });

  it("matches across the punctuation people leave out", () => {
    expect(fuzzyMatches("aexnotify", "AEX-Notify: Architectural Support")).toBe(true);
    expect(fuzzyMatches("aex notify", "AEX-Notify: Architectural Support")).toBe(true);
  });

  it("forgives a dropped or swapped character", () => {
    expect(fuzzyMatches("notfy", "AEX-Notify")).toBe(true);
    expect(fuzzyMatches("attenion is all you need", "Attention Is All You Need")).toBe(true);
  });

  it("matches words out of order", () => {
    expect(fuzzyMatches("need attention", "Attention Is All You Need")).toBe(true);
  });

  it("ranks a leading match above a buried one", () => {
    const lead = fuzzyScore("attention", "Attention Is All You Need");
    const buried = fuzzyScore("attention", "A Study of Sparse Attention Kernels");
    expect(lead).toBeGreaterThan(buried);
    expect(buried).toBeGreaterThan(0);
  });

  it("does not match unrelated text", () => {
    expect(fuzzyMatches("quantum", "Attention Is All You Need")).toBe(false);
    expect(fuzzyMatches("zzzz", "AEX-Notify")).toBe(false);
  });

  it("refuses a subsequence scattered across a title", () => {
    // a…r…t appear in order in this title; that is not a match.
    expect(fuzzyMatches("art", "A Really Tidy Paper")).toBe(false);
    expect(fuzzyMatches("aeiou", "Attention Is All You Need")).toBe(false);
  });

  it("ignores an empty query or empty text", () => {
    expect(fuzzyScore("", "anything")).toBe(0);
    expect(fuzzyScore("anything", "")).toBe(0);
  });
});

describe("looseIncludes", () => {
  it("ignores punctuation on both sides", () => {
    expect(looseIncludes("st pierre", "Marie St. Pierre")).toBe(true);
    expect(looseIncludes("10.1145/3576915", "10.1145/3576915.3616607")).toBe(true);
  });

  it("does not fuzz", () => {
    expect(looseIncludes("pierr", "Marie St. Pierre")).toBe(true);
    expect(looseIncludes("peirre", "Marie St. Pierre")).toBe(false);
  });
});

describe("fuzzyHighlight", () => {
  it("marks a contiguous match, preferring a word start", () => {
    expect(fuzzyHighlight("bert", "ColBERT and BERT")).toEqual([[12, 16]]);
    expect(fuzzyHighlight("colb", "ColBERT: Efficient")).toEqual([[0, 4]]);
  });

  it("marks each word of a multi-word query", () => {
    expect(fuzzyHighlight("dense qa", "Dense Passage Retrieval for Open-Domain QA")).toEqual([[0, 5], [40, 42]]);
  });

  it("tolerates punctuation and diacritics", () => {
    expect(fuzzyHighlight("self rag", "Self-RAG: Learning")).toEqual([[0, 8]]);
    expect(fuzzyHighlight("cafe", "Café culture")).toEqual([[0, 4]]);
  });

  it("falls back to a character subsequence, or nothing", () => {
    expect(fuzzyHighlight("flsh", "FlashAttention")).toEqual([[0, 2], [3, 5]]);
    expect(fuzzyHighlight("zzz", "FlashAttention")).toEqual([]);
  });
});
