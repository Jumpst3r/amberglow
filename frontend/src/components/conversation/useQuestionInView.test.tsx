// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, useRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { useQuestionInView } from "./useQuestionInView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  vi.restoreAllMocks();
});

/** Each question's top in the window; all are 30px tall, under a 50px bar. */
function questionFor(tops: Record<string, number>): string {
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    const q = this.dataset.question;
    const [top, height] = q ? [tops[q], 30] : this.id === "bar" ? [0, 50] : [0, 0];
    return { top, bottom: top + height } as DOMRect;
  });
  function Page() {
    const col = useRef<HTMLDivElement | null>(null);
    const bar = useRef<HTMLDivElement | null>(null);
    const { question } = useQuestionInView(col, bar, true);
    return (
      <div ref={col}>
        <div id="bar" ref={bar}>{question ?? "none"}</div>
        {Object.keys(tops).map((q) => <div key={q} className="conversation-query" data-question={q} />)}
      </div>
    );
  }
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<Page />));
  return host.querySelector("#bar")!.textContent!;
}

describe("useQuestionInView", () => {
  it("names the question of the answer being read once it has scrolled away", () => {
    expect(questionFor({ first: -400, second: 600 })).toBe("first");
  });

  it("names nothing while a follow-up just asked stands near the top, with the answer before it ending above", () => {
    expect(questionFor({ first: -400, second: 140 })).toBe("none");
  });
});
