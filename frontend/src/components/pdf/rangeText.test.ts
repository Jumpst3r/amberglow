// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { joinSpace, rangeText } from "./rangeText";

/** A text layer as pdf.js draws it: one span per run, a <br> at each line end. */
function layer(html: string): HTMLElement {
  const el = document.createElement("div");
  el.className = "textLayer";
  el.innerHTML = html;
  document.body.appendChild(el);
  return el;
}

function wholeRange(el: HTMLElement): Range {
  const r = document.createRange();
  r.selectNodeContents(el);
  return r;
}

describe("rangeText", () => {
  it("reads a line break as a space", () => {
    const el = layer('<span>Sensors</span><br><span>A. Example, B. Sample</span><br><span>Abstract. We study</span>');
    expect(rangeText(wholeRange(el))).toBe("Sensors A. Example, B. Sample Abstract. We study");
  });

  it("joins a word hyphenated across lines without a space", () => {
    const el = layer('<span>low energy-</span><br><span>aware routing</span>');
    expect(rangeText(wholeRange(el))).toBe("low energy-aware routing");
  });

  it("adds no space inside a line", () => {
    const el = layer('<span>energy</span><span>-aware routing</span>');
    expect(rangeText(wholeRange(el))).toBe("energy-aware routing");
  });

  it("honours the range's offsets", () => {
    const el = layer('<span>alpha beta</span><br><span>gamma delta</span>');
    const r = document.createRange();
    r.setStart(el.firstChild!.firstChild!, 6);
    r.setEnd(el.lastChild!.firstChild!, 5);
    expect(rangeText(r)).toBe("beta gamma");
  });

  it("reads a range inside one text node", () => {
    const el = layer("<span>alpha beta</span>");
    const r = document.createRange();
    r.setStart(el.firstChild!.firstChild!, 0);
    r.setEnd(el.firstChild!.firstChild!, 5);
    expect(rangeText(r)).toBe("alpha");
  });
});

describe("joinSpace", () => {
  it("separates two words", () => {
    expect(joinSpace("Sample", "Abstract")).toBe(" ");
  });

  it("adds nothing where the text has its own space or punctuation", () => {
    expect(joinSpace("energy", "-aware")).toBe("");
    expect(joinSpace("we study ", "energy")).toBe("");
    expect(joinSpace("energy", " routing")).toBe("");
    expect(joinSpace("", "energy")).toBe("");
  });
});
