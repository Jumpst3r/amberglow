import { describe, expect, it } from "vitest";
import { questionScopeFor, scopeCandidateQuestions } from "./questionScope";

describe("questionScopeFor", () => {
  it("distinguishes the library, one collection, and multiple collections", () => {
    expect(questionScopeFor([])).toBe("library");
    expect(questionScopeFor(["Methods"])).toBe("collection");
    expect(questionScopeFor(["Methods", "Results"])).toBe("collections");
  });
});

describe("scopeCandidateQuestions", () => {
  it("rewrites the old single-study wording for a collection", () => {
    expect(scopeCandidateQuestions(["What does this study do?"], ["Methods"], 1)).toEqual([
      "What do the papers in this collection do?",
    ]);
  });

  it("leaves reusable questions as they are for the whole library", () => {
    expect(scopeCandidateQuestions(["What is the threat model?"], [], 1)).toEqual([
      "What is the threat model?",
    ]);
  });

  it("anchors reusable questions to a narrower scope", () => {
    expect(scopeCandidateQuestions(["What is the threat model?"], ["Methods"], 1)).toEqual([
      "Across this collection, what is the threat model?",
    ]);
  });

  it("drops ambiguous pronoun questions and supplies corpus fallbacks", () => {
    const questions = scopeCandidateQuestions(["How does it work?"], ["Methods"], 2);
    expect(questions).toEqual([
      "What are the main themes in this collection?",
      "What are the key findings across this collection?",
    ]);
  });
});

describe("paper scopes", () => {
  it("offers paper-level starts for one picked paper", () => {
    const qs = scopeCandidateQuestions(["What does this study do?"], [], 4, ["d1"]);
    expect(qs[0]).toBe("What is the main contribution of this paper?");
  });

  it("offers comparison starts for several picked papers", () => {
    const qs = scopeCandidateQuestions(["What benchmarks are used?"], [], 2, ["d1", "d2"]);
    expect(qs).toEqual(["How do these papers differ in their approach?", "Where do these papers agree or disagree?"]);
  });

  it("drops stored questions when papers are mixed with collections", () => {
    const qs = scopeCandidateQuestions(["What benchmarks are used?"], ["ML"], 4, ["d1"]);
    expect(qs.every((q) => q.includes("your selection") || q.includes("the selected papers"))).toBe(true);
  });
});

describe("variety", () => {
  const stored = [
    "Why does batch normalization speed up training?",
    "How does batch normalization reduce internal covariate shift?",
    "What is the threat model?",
    "Does batch normalization help small batches?",
  ];

  it("offers one question per topic, then questions about the whole library", () => {
    expect(scopeCandidateQuestions(stored, [], 4)).toEqual([
      "Why does batch normalization speed up training?",
      "What is the threat model?",
      "What are the main themes in your library?",
      "What are the key findings across your library?",
    ]);
  });

  it("keeps at least one library-wide start among three", () => {
    const qs = scopeCandidateQuestions(["What is the threat model?", "Which datasets are used for evaluation?", "How is latency measured?"], [], 3);
    expect(qs).toEqual([
      "What is the threat model?",
      "Which datasets are used for evaluation?",
      "What are the main themes in your library?",
    ]);
  });
});
