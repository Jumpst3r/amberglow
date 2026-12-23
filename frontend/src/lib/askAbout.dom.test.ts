// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { aboutRequest, passageText, selectedPassage } from "./askAbout";

function fragment(html: string): DocumentFragment {
  const t = document.createElement("template");
  t.innerHTML = html;
  return t.content;
}

function select(from: Node, to: Node) {
  const range = document.createRange();
  range.setStart(from, 0);
  range.setEnd(to, to.childNodes.length);
  const sel = window.getSelection()!;
  sel.removeAllRanges();
  sel.addRange(range);
  return sel;
}

afterEach(() => { document.body.innerHTML = ""; });

describe("passageText", () => {
  it("leaves out citation numbers, figures and controls", () => {
    expect(passageText(fragment('<p>Reads are fast<sup class="citation-ref">1</sup>.</p><figure>Figure 2 <button>Ask</button></figure>'))).toBe("Reads are fast.");
  });

  it("gives formulas as they were written, once", () => {
    const formula = '<span class="katex"><span class="katex-mathml"><math><semantics><mi>x</mi><annotation encoding="application/x-tex">x^2</annotation></semantics></math></span><span class="katex-html">x2</span></span>';
    expect(passageText(fragment(`<p>It grows as ${formula} does.</p>`))).toBe("It grows as $x^2$ does.");
  });

  it("keeps items and rows apart", () => {
    expect(passageText(fragment("<ul><li>One</li><li>Two</li></ul><table><tr><td>a</td><td>b</td></tr></table>"))).toBe("One\nTwo\na b");
  });

  it("cuts what the server would not keep", () => {
    expect(passageText(fragment(`<p>${"word ".repeat(400)}</p>`)).length).toBeLessThanOrEqual(1200);
  });
});

describe("selectedPassage", () => {
  it("takes a selection inside one saved answer only", () => {
    document.body.innerHTML = '<div id="r"><div class="answer-text" data-conversation="c1"><p id="a">First words.</p><p id="b">Second words.</p></div><div class="answer-text"><p id="live">Being written.</p></div><p id="q">A question</p></div>';
    const root = document.getElementById("r")!;
    const el = (id: string) => document.getElementById(id)!;
    expect(selectedPassage(root, select(el("a"), el("b")))?.about).toEqual({ text: "First words.\nSecond words.", conversation_id: "c1" });
    expect(selectedPassage(root, select(el("live"), el("live")))).toBeNull();
    expect(selectedPassage(root, select(el("q"), el("q")))).toBeNull();
    expect(selectedPassage(root, select(el("b"), el("live")))).toBeNull();
    const sel = select(el("a"), el("a"));
    sel.setBaseAndExtent(el("a").firstChild!, 2, el("b").firstChild!, 4);
    expect(selectedPassage(root, sel)?.about.text).toBe("First words.\nSecond");
    window.getSelection()!.removeAllRanges();
    expect(selectedPassage(root, window.getSelection())).toBeNull();
  });
});

describe("aboutRequest", () => {
  it("sends what names the thing, not how it is shown", () => {
    expect(aboutRequest({ doc_id: "d", figure: "figure-2", label: "Figure 2", paper: "P" })).toEqual({ doc_id: "d", figure: "figure-2" });
    expect(aboutRequest({ text: "t", conversation_id: "c" })).toEqual({ text: "t", conversation_id: "c" });
  });
});
