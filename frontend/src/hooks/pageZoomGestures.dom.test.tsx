// @vitest-environment jsdom
import { act, useRef, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { usePdfDoubleTap } from "./usePdfDoubleTap";
import { isZooming, useSmoothPdfZoom } from "./useSmoothPdfZoom";
import { useSwipeDismiss } from "./useSwipeDismiss";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type Point = [number, number];

/** A touch event with these fingers down; `lifted` are the ones that just left. */
function touch(el: Element, type: string, fingers: Point[], lifted: Point[] = []) {
  const list = (points: Point[]) => points.map(([clientX, clientY]) => ({ clientX, clientY }));
  const event = Object.assign(new Event(type, { bubbles: true, cancelable: true }), {
    touches: list(fingers), changedTouches: list(lifted),
  });
  // The test's clock, not the machine's: a swipe is judged by its speed.
  Object.defineProperty(event, "timeStamp", { value: Date.now() });
  act(() => { el.dispatchEvent(event); });
}

let root: Root;
let host: HTMLElement;
let viewport: EventTarget & { scale: number };
const render = (ui: React.ReactNode) => act(() => root.render(ui));
const locked = () => document.documentElement.classList.contains("scroll-locked");

beforeEach(() => {
  vi.useFakeTimers();
  viewport = Object.assign(new EventTarget(), { scale: 1 });
  vi.stubGlobal("visualViewport", viewport);
  Element.prototype.scrollTo ??= () => {};
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("useSwipeDismiss", () => {
  function Sheet({ onDismiss, id = "sheet" }: { onDismiss: () => void; id?: string }) {
    const ref = useSwipeDismiss<HTMLDivElement>({ onDismiss, enabled: true, backDismiss: false });
    return <div id={id} ref={ref} />;
  }
  const pull = (sheet: Element) => {
    touch(sheet, "touchstart", [[100, 100]]);
    for (let y = 120; y <= 400; y += 40) { vi.advanceTimersByTime(16); touch(sheet, "touchmove", [[100, y]]); }
    touch(sheet, "touchend", [], [[100, 400]]);
    act(() => { vi.advanceTimersByTime(1000); });
  };

  it("closes on a pull down", () => {
    const onDismiss = vi.fn();
    render(<Sheet onDismiss={onDismiss} />);
    pull(document.getElementById("sheet")!);
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it("stays when a second finger makes it a pinch", () => {
    const onDismiss = vi.fn();
    render(<Sheet onDismiss={onDismiss} />);
    const sheet = document.getElementById("sheet")!;
    touch(sheet, "touchstart", [[100, 100]]);
    touch(sheet, "touchstart", [[100, 100], [100, 500]]);
    for (let y = 120; y <= 400; y += 40) touch(sheet, "touchmove", [[100, y], [100, 500]]);
    touch(sheet, "touchend", [], [[100, 400], [100, 500]]);
    act(() => { vi.advanceTimersByTime(1000); });
    expect(onDismiss).not.toHaveBeenCalled();
  });

  it("leaves one finger to move around a page that is pinched larger", () => {
    const onDismiss = vi.fn();
    render(<Sheet onDismiss={onDismiss} />);
    viewport.scale = 2;
    pull(document.getElementById("sheet")!);
    expect(onDismiss).not.toHaveBeenCalled();
  });

  it("holds the page behind still until the last sheet is gone", () => {
    const none = () => {};
    render(<><Sheet onDismiss={none} key="a" id="a" /><Sheet onDismiss={none} key="b" id="b" /></>);
    expect(locked()).toBe(true);
    render(<Sheet onDismiss={none} key="a" id="a" />);
    expect(locked()).toBe(true);
    render(null);
    expect(locked()).toBe(false);
  });
});

describe("useSwipeDismiss on a sheet at part height", () => {
  const FULL = 40, PART = 270;
  function Sheet({ onDismiss, onExpand }: { onDismiss: () => void; onExpand?: () => void }) {
    const ref = useSwipeDismiss<HTMLDivElement>({ onDismiss, onExpand, enabled: true, backDismiss: false });
    return <div id="sheet" ref={ref} />;
  }
  const setup = () => {
    const onDismiss = vi.fn(), onExpand = vi.fn();
    render(<Sheet onDismiss={onDismiss} onExpand={onExpand} />);
    const sheet = document.getElementById("sheet")!;
    // What the stylesheet does for `data-sheet-raised`.
    sheet.getBoundingClientRect = () => ({ top: sheet.hasAttribute("data-sheet-raised") ? FULL : PART }) as DOMRect;
    const y = () => (sheet.hasAttribute("data-sheet-raised") ? FULL : PART)
      + Number(/translate3d\(0(?:px)?, (-?[\d.]+)px/.exec(sheet.style.transform)?.[1] ?? 0);
    const move = (from: number, to: number, ms = 16) => {
      for (let i = 1; i <= 10; i++) { vi.advanceTimersByTime(ms); touch(sheet, "touchmove", [[100, from + ((to - from) * i) / 10]]); }
    };
    const lift = (rested = 0) => { vi.advanceTimersByTime(rested); touch(sheet, "touchend", [], [[100, 0]]); };
    touch(sheet, "touchstart", [[100, 600]]);
    return { sheet, y, move, lift, onDismiss, onExpand };
  };
  const wait = () => act(() => { vi.advanceTimersByTime(1000); });

  it("rises with the finger and stays at full height", () => {
    const { y, move, lift, onDismiss, onExpand } = setup();
    move(600, 580);
    const start = y();
    move(580, 480);
    expect(y()).toBe(start - 100);
    lift();
    expect(onExpand).toHaveBeenCalledTimes(1);
    wait();
    expect(y()).toBe(FULL);
    expect(onDismiss).not.toHaveBeenCalled();
  });

  it("goes back to part height after a small, slow pull up", () => {
    const { sheet, y, move, lift, onExpand } = setup();
    move(600, 550);
    lift(200);
    wait();
    expect(onExpand).not.toHaveBeenCalled();
    expect(y()).toBe(PART);
    expect(sheet.hasAttribute("data-sheet-raised")).toBe(false);
  });

  it("closes on a short flick down, once", () => {
    const { move, lift, onDismiss, onExpand } = setup();
    move(600, 650, 8);
    lift();
    wait();
    expect(onDismiss).toHaveBeenCalledTimes(1);
    expect(onExpand).not.toHaveBeenCalled();
  });
});

describe("usePdfDoubleTap", () => {
  function Surface({ onDoubleTap }: { onDoubleTap: () => void }) {
    const ref = useRef<HTMLDivElement>(null);
    usePdfDoubleTap({ enabled: true, scrollRef: ref, onDoubleTap });
    return <div id="pdf" ref={ref} />;
  }
  const setup = () => {
    const onDoubleTap = vi.fn();
    render(<Surface onDoubleTap={onDoubleTap} />);
    return { onDoubleTap, pdf: document.getElementById("pdf")! };
  };
  const tap = (el: Element) => {
    touch(el, "touchstart", [[100, 300]]);
    touch(el, "touchend", [], [[100, 300]]);
    vi.advanceTimersByTime(100);
  };

  it("takes two quick taps, and three as one double-tap", () => {
    const { onDoubleTap, pdf } = setup();
    tap(pdf); tap(pdf); tap(pdf);
    expect(onDoubleTap).toHaveBeenCalledTimes(1);
  });

  it("does not take quick flicks for taps", () => {
    const { onDoubleTap, pdf } = setup();
    for (let i = 0; i < 3; i++) {
      touch(pdf, "touchstart", [[100, 500]]);
      touch(pdf, "touchmove", [[100, 300]]);
      touch(pdf, "touchend", [], [[100, 300]]);
      vi.advanceTimersByTime(80);
    }
    expect(onDoubleTap).not.toHaveBeenCalled();
  });

  it("works right after a pinch whose fingers lifted together", () => {
    const { onDoubleTap, pdf } = setup();
    touch(pdf, "touchstart", [[100, 300]]);
    touch(pdf, "touchstart", [[100, 300], [200, 300]]);
    touch(pdf, "touchend", [], [[50, 300], [250, 300]]);
    tap(pdf); tap(pdf);
    expect(onDoubleTap).toHaveBeenCalledTimes(1);
  });
});

describe("useSmoothPdfZoom with two fingers", () => {
  const seen: number[] = [];
  function Surface() {
    const scrollRef = useRef<HTMLDivElement>(null);
    const contentRef = useRef<HTMLDivElement>(null);
    const [zoom, setZoom] = useState(1);
    seen.push(zoom);
    useSmoothPdfZoom({ enabled: true, touch: true, scrollRef, contentRef, getZoom: () => zoom, setZoom, minZoom: 1, maxZoom: 3 });
    return <div id="pdf" ref={scrollRef}><div id="pages" ref={contentRef} /></div>;
  }
  const pinch = (el: Element, from: number, to: number) => {
    const at = (gap: number): Point[] => [[200 - gap / 2, 300], [200 + gap / 2, 300]];
    touch(el, "touchstart", at(from));
    touch(el, "touchmove", at((from + to) / 2));
    touch(el, "touchmove", at(to));
  };

  it("redraws nothing until the fingers lift, then lands on the pinched size", () => {
    seen.length = 0;
    render(<Surface />);
    const pdf = document.getElementById("pdf")!;
    const pages = document.getElementById("pages")!;
    pinch(pdf, 100, 200);
    // Followed with the next frame, however often the fingers report.
    expect(pages.style.transform).toBe("");
    act(() => { vi.advanceTimersByTime(20); });
    expect(new Set(seen)).toEqual(new Set([1]));
    expect(isZooming(pdf)).toBe(true);
    expect(pages.style.transform).toContain("scale(2)");
    touch(pdf, "touchend", [], [[100, 300], [300, 300]]);
    expect(seen.at(-1)).toBeCloseTo(2);
    expect(pages.style.transform).toBe("");
    expect(isZooming(pdf)).toBe(false);
  });

  it("stops at the largest and smallest size", () => {
    render(<Surface />);
    const pdf = document.getElementById("pdf")!;
    pinch(pdf, 50, 400);
    touch(pdf, "touchend", []);
    expect(seen.at(-1)).toBeCloseTo(3);
    pinch(pdf, 400, 20);
    touch(pdf, "touchend", []);
    expect(seen.at(-1)).toBeCloseTo(1);
  });
});
