import { describe, it, expect } from "vitest";
import { attachOrphanSups } from "./AnswerRenderer";
import { citationKey, replaceCiteMarkersWithElements } from "../../utils/citationHelpers";

const SUP = '<sup data-cite="1">1</sup>';

describe("attachOrphanSups", () => {
  it("slots the citation before trailing punctuation", () => {
    expect(attachOrphanSups("Attention weighs tokens.", SUP)).toBe(`Attention weighs tokens${SUP}.`);
  });

  it("appends to prose without punctuation", () => {
    expect(attachOrphanSups("Attention weighs tokens  ", SUP)).toBe(`Attention weighs tokens${SUP}`);
  });

  it("never touches a closing code fence", () => {
    const md = "Use the retriever:\n\n```python\ndocs = r.search(q)\n```";
    const out = attachOrphanSups(md, SUP);
    expect(out).toBe(`Use the retriever${SUP}:\n\n\`\`\`python\ndocs = r.search(q)\n\`\`\``);
    expect(out.endsWith("```")).toBe(true);
  });

  it("uses the prose before the last of several fences", () => {
    const md = "First.\n\n```\na\n```\n\nThen.\n\n```\nb\n```";
    const out = attachOrphanSups(md, SUP);
    expect(out).toContain(`Then${SUP}.`);
    expect(out).toContain("First.");
    expect(out.endsWith("```")).toBe(true);
  });

  it("gives a fence-only part its own citation paragraph", () => {
    const md = "```\ncode\n```";
    expect(attachOrphanSups(md, SUP)).toBe(`${md}\n\n${SUP}`);
  });
});


describe("replaceCiteMarkersWithElements", () => {
  const refs = [{ source_index: 1, quote: "q" }];
  const map = new Map([[citationKey(1, "q"), 1]]);
  const key = (md: string) => replaceCiteMarkersWithElements(md, refs, map, "ab12").replace(/<sup[^>]*>1<\/sup>/g, "¹");

  it("pulls the citation mark against the word it follows", () => {
    expect(key("self-attention, where {cite:0}.")).toBe("self-attention, where¹.");
  });

  it("keeps a marker that opens a line where it is", () => {
    expect(key("- item\n  {cite:0} text")).toBe("- item\n  ¹ text");
  });
});
