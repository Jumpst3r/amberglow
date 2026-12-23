// @vitest-environment jsdom
import type { PDFPageProxy } from "pdfjs-dist";
import { act, useRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ZOOM_SETTLED_EVENT } from "../../hooks/useSmoothPdfZoom";
import { SHARP_CLASS, createPageSharpener, sharpRatio, type PageSharpener } from "./sharpPages";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const drawings = vi.hoisted(() => [] as { page: number; width: number }[]);
vi.mock("react-pdf", () => ({
  Page: ({ pageNumber, width, children }: { pageNumber: number; width: number; children?: React.ReactNode }) => {
    drawings.push({ page: pageNumber, width });
    return <div className="react-pdf__Page"><canvas className="react-pdf__Page__canvas" />{children}</div>;
  },
}));
const { default: VirtualPageList } = await import("./VirtualPageList");

const box = (top: number, height: number) => ({ top, height, bottom: top + height, left: 0, right: 100, width: 100, x: 0, y: top }) as DOMRect;

beforeEach(() => { vi.useFakeTimers(); });
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.body.replaceChildren();
});

describe("VirtualPageList zoomed by scaling", () => {
  let root: Root;
  let observe: (entries: { index: number; isIntersecting: boolean }[]) => void;
  const noRenderer = () => undefined;
  const aspect = () => 1.5;

  function Surface({ width, drawWidth }: { width: number; drawWidth?: number }) {
    const scrollRootRef = useRef<HTMLDivElement>(null);
    const pageRefs = useRef(new Map<number, HTMLDivElement>());
    return (
      <div id="scroller" ref={scrollRootRef}>
        <VirtualPageList numPages={12} width={width} drawWidth={drawWidth} scrollRootRef={scrollRootRef} pageRefs={pageRefs} makePageRenderer={noRenderer} pageAspect={aspect} />
      </div>
    );
  }
  const render = (ui: React.ReactNode) => act(() => root.render(ui));
  const slots = () => [...document.querySelectorAll<HTMLElement>(".pdf-page-slot")];
  const drawn = () => slots().flatMap((slot, i) => (slot.querySelector(".react-pdf__Page") ? [i] : []));

  beforeEach(() => {
    vi.stubGlobal("IntersectionObserver", class {
      constructor(report: (entries: unknown[]) => void) {
        observe = (entries) => act(() => report(entries.map(({ index, isIntersecting }) => ({ target: slots()[index], isIntersecting }))));
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    });
    root = createRoot(document.body.appendChild(document.createElement("div")));
  });
  afterEach(() => { act(() => root.unmount()); });

  it("draws no page again for a new zoom, and gives it its room", () => {
    render(<Surface width={400} drawWidth={400} />);
    observe([{ index: 0, isIntersecting: true }]);
    drawings.length = 0;
    render(<Surface width={1000} drawWidth={400} />);
    expect(drawings).toEqual([]);
    expect(slots()[0].style.width).toBe("1000px");
    expect(slots()[0].style.height).toBe("1500px");
    expect(slots()[0].querySelector<HTMLElement>(".pdf-page-scale")!.style.transform).toBe("scale(2.5)");
  });

  it("draws pages at the new size where they are not scaled", () => {
    render(<Surface width={400} />);
    observe([{ index: 0, isIntersecting: true }]);
    drawings.length = 0;
    render(<Surface width={1000} />);
    expect(drawings).toContainEqual({ page: 1, width: 1000 });
    expect(document.querySelector(".pdf-page-scale")).toBeNull();
  });

  it("starts on pages that come into view only once the fingers lift", () => {
    render(<Surface width={400} drawWidth={400} />);
    observe([{ index: 0, isIntersecting: true }]);
    expect(drawn()).not.toContain(9);
    const scroller = document.getElementById("scroller")!;
    scroller.setAttribute("data-pdf-zooming", "");
    observe([{ index: 9, isIntersecting: true }]);
    expect(drawn()).not.toContain(9);
    scroller.removeAttribute("data-pdf-zooming");
    act(() => { scroller.dispatchEvent(new Event(ZOOM_SETTLED_EVENT)); });
    expect(drawn()).toContain(9);
  });
});

describe("page sharpener", () => {
  let scroller: HTMLElement;
  let sharpener: PageSharpener;
  let view: { drawWidth: number; width: number; drawnRatio: number };
  let renders: { page: number; canvas: HTMLCanvasElement; finish: () => Promise<void>; cancelled: boolean }[];

  const pageProxy = (page: number) => ({
    rotate: 0,
    getViewport: ({ scale }: { scale: number }) => ({ width: 600 * scale, height: 900 * scale }),
    render: ({ canvas }: { canvas: HTMLCanvasElement }) => {
      let done = () => {};
      let fail: (reason: Error) => void = () => {};
      const promise = new Promise<void>((resolve, reject) => { done = resolve; fail = reject; });
      const entry = {
        page, canvas, cancelled: false,
        finish: async () => { done(); await vi.advanceTimersByTimeAsync(0); },
      };
      renders.push(entry);
      return { promise, cancel: () => { entry.cancelled = true; fail(new Error("cancelled")); } };
    },
  }) as unknown as PDFPageProxy;
  const rest = () => vi.advanceTimersByTimeAsync(300);
  const touch = (type: string, fingers: number) =>
    scroller.dispatchEvent(Object.assign(new Event(type), { touches: Array.from({ length: fingers }) }));
  const shown = () => [...scroller.querySelectorAll<HTMLCanvasElement>(`.${SHARP_CLASS}`)].filter((c) => c.style.visibility !== "hidden");
  const ordinary = (i: number) => scroller.children[i].querySelector<HTMLElement>(".ordinary")!;

  beforeEach(() => {
    renders = [];
    vi.stubGlobal("devicePixelRatio", 3);
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({} as never);
    scroller = document.body.appendChild(document.createElement("div"));
    scroller.getBoundingClientRect = () => box(0, 800);
    const pages = new Map<number, HTMLElement>();
    // Page 1 fills the middle of the screen, page 0 its top edge, page 2 is below it.
    [-1100, 100, 1300].forEach((top, i) => {
      const slot = scroller.appendChild(document.createElement("div"));
      slot.getBoundingClientRect = () => box(top, 1190);
      const spare = `<canvas class="react-pdf__Page__canvas ${SHARP_CLASS}" style="visibility:hidden"></canvas>`;
      slot.innerHTML = `<div class="react-pdf__Page"><canvas class="react-pdf__Page__canvas ordinary"></canvas>${spare}${spare}</div>`;
      pages.set(i, slot);
    });
    view = { drawWidth: 400, width: 800, drawnRatio: 3 };
    sharpener = createPageSharpener(scroller, pages, () => view);
    for (const i of pages.keys()) sharpener.pageDrawn(i, pageProxy(i));
  });
  afterEach(() => { sharpener.destroy(); vi.restoreAllMocks(); });

  it("draws the pages in view one at a time, the middle one first, and shows each when done", async () => {
    expect(renders).toHaveLength(0);
    await rest();
    expect(renders.map((r) => r.page)).toEqual([1]);
    expect(shown()).toHaveLength(0);
    await renders[0].finish();
    expect(shown()).toEqual([renders[0].canvas]);
    expect(ordinary(1).style.opacity).toBe("0");
    expect(renders.map((r) => r.page)).toEqual([1, 0]);
    await renders[1].finish();
    expect(renders).toHaveLength(2);
  });

  it("drops the work when a finger comes down and takes it up again after", async () => {
    await rest();
    touch("touchstart", 1);
    expect(renders[0].cancelled).toBe(true);
    await rest();
    expect(renders).toHaveLength(1);
    expect(shown()).toHaveLength(0);
    expect(renders[0].canvas.width).toBe(0);
    touch("touchend", 0);
    await rest();
    expect(renders).toHaveLength(2);
  });

  it("goes back to the ordinary drawing at fit width, and when told to start over", async () => {
    await rest();
    await renders[0].finish();
    await renders[1].finish();
    expect(shown()).toHaveLength(2);
    view.width = 400;
    sharpener.update();
    await rest();
    expect(shown()).toHaveLength(0);
    expect(ordinary(1).style.opacity).toBe("");
    view.width = 800;
    sharpener.update();
    await rest();
    await renders[2].finish();
    expect(shown()).toHaveLength(1);
    sharpener.reset();
    expect(shown()).toHaveLength(0);
  });

  it("keeps a page within what a phone can hold", () => {
    const ratio = sharpRatio({ drawWidth: 400, width: 2000, drawnRatio: 3 }, 1.5, 3);
    expect(400 * ratio * 600 * ratio).toBeLessThanOrEqual(4_000_001);
    expect(sharpRatio({ drawWidth: 400, width: 480, drawnRatio: 3 }, 1.5, 3)).toBeCloseTo(3.6);
  });
});
