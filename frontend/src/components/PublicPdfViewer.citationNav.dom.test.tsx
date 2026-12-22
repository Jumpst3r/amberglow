// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";

/*
 * The public link's viewer, like the signed-in one: a citation click into
 * the paper already open moves it from where the reader is, without
 * reloading the paper. pdf.js, the page list and the file cache are
 * stood in for; the layout is a column of 800px pages in a 700px pane.
 */

const PAGE_W = 600;
const PAGE_H = 800;
const NUM_PAGES = 6;
const VIEW_H = 700;

/** Line `j` of page `i` (1-based), a sentence found on that page only. */
const sentence = (i: number, j: number) => `Page ${i} line ${j} discusses the measured write latency of replica number ${i * 10 + j}.`;

const PAGES = Array.from({ length: NUM_PAGES }, (_, pageIndex) => ({
  pageIndex,
  pageWidth: PAGE_W,
  pageHeight: PAGE_H,
  textContent: {
    items: Array.from({ length: 6 }, (_, j) => ({
      str: sentence(pageIndex + 1, j + 1),
      transform: [10, 0, 0, 10, 50, PAGE_H - 100 - j * 100],
      width: 480,
      height: 10,
    })),
  },
}));

const counters = { documentMounts: 0, fileFetches: 0 };
const scrolls: Array<{ top: number; behavior?: ScrollBehavior }> = [];

vi.mock("react-pdf", async () => {
  const { useEffect } = await import("react");
  function Document({ children, onLoadSuccess }: { children: React.ReactNode; onLoadSuccess?: (pdf: unknown) => void }) {
    useEffect(() => {
      counters.documentMounts++;
      onLoadSuccess?.({ numPages: NUM_PAGES, getDownloadInfo: () => new Promise(() => {}) });
      // Mount-only, like pdf.js loading a file once.
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []);
    return <div>{children}</div>;
  }
  return { Document, Page: () => null, pdfjs: { GlobalWorkerOptions: {} } };
});

vi.mock("../lib/pdfWorker", () => ({ pdfDocumentOptions: () => ({}), PDF_EXTERNAL_LINKS: {} }));

vi.mock("../lib/pdfCache", () => ({
  getPublicPdfObjectUrl: () => { counters.fileFetches++; return Promise.resolve("blob:held"); },
}));

vi.mock("../hooks/usePdfDocumentText", async () => {
  const { useEffect } = await import("react");
  return {
    usePdfDocumentText: (pdf: unknown, onPages: (pages: typeof PAGES) => void) => {
      useEffect(() => { if (pdf) onPages(PAGES); }, [pdf, onPages]);
    },
  };
});

// The page column: every page a placeholder of the stated size, laid out
// against the scroll root's scrollTop, and the overlay drawn inside it.
vi.mock("./pdf/VirtualPageList", () => ({
  default: function VirtualPageList({ numPages, width, scrollRootRef, pageRefs, renderPageOverlay }: {
    numPages: number;
    width: number;
    scrollRootRef: React.RefObject<HTMLDivElement | null>;
    pageRefs: React.MutableRefObject<Map<number, HTMLDivElement>>;
    renderPageOverlay?: (pageIndex: number, rotate: number) => React.ReactNode;
  }) {
    const height = (width / PAGE_W) * PAGE_H;
    const boxAt = (i: number) => () => {
      const top = i * height - (scrollRootRef.current?.scrollTop ?? 0);
      return { top, bottom: top + height, left: 0, right: width, width, height, x: 0, y: top, toJSON: () => ({}) } as DOMRect;
    };
    return (
      <div>
        {Array.from({ length: numPages }, (_, i) => (
          <div
            key={i}
            data-page={i}
            ref={(el) => {
              if (!el) { pageRefs.current.delete(i); return; }
              pageRefs.current.set(i, el);
              el.getBoundingClientRect = boxAt(i);
              el.scrollIntoView = () => {};
            }}
          >
            <div className="pdf-page-placeholder" ref={(el) => { if (el) el.getBoundingClientRect = boxAt(i); }} />
            {renderPageOverlay?.(i, 0)}
          </div>
        ))}
      </div>
    );
  },
}));

let reducedMotion = false;
function installMatchMedia() {
window.matchMedia = ((query: string) => ({
    matches: query.includes("reduced-motion") ? reducedMotion : false,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    onchange: null,
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
}
installMatchMedia();

const { default: PublicPdfViewer } = await import("./PublicPdfViewer");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

beforeEach(() => {
  counters.documentMounts = 0;
  counters.fileFetches = 0;
  scrolls.length = 0;
  reducedMotion = false;
  installMatchMedia();
  globalThis.requestAnimationFrame = (cb: FrameRequestCallback) => setTimeout(() => cb(performance.now()), 4) as unknown as number;
  globalThis.cancelAnimationFrame = (id: number) => clearTimeout(id);
  globalThis.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  globalThis.IntersectionObserver = class {
    observe() {} unobserve() {} disconnect() {} takeRecords() { return []; }
  } as unknown as typeof IntersectionObserver;
  // The scroll root is the one element that scrolls: record its scrolls and
  // apply them at once (a smooth scroll's end point is what matters here).
  Object.defineProperty(HTMLElement.prototype, "clientHeight", { configurable: true, get() { return VIEW_H; } });
  Object.defineProperty(HTMLElement.prototype, "clientWidth", { configurable: true, get() { return PAGE_W; } });
  HTMLElement.prototype.scrollTo = function (this: HTMLElement, arg?: ScrollToOptions | number) {
    if (typeof arg !== "object" || arg === null) return;
    if (arg.top !== undefined) { scrolls.push({ top: arg.top, behavior: arg.behavior }); this.scrollTop = arg.top; }
  } as typeof HTMLElement.prototype.scrollTo;
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

// Effects queued inside one act() run when it ends, so step through several:
// each lets the next stage (load, text, match, jump, scroll) run.
const settle = async () => {
  for (let i = 0; i < 12; i++) await act(async () => { await new Promise((r) => setTimeout(r, 10)); });
};

interface Props { docId?: string; page?: number; highlightText?: string; request?: number }
async function render(props: Props) {
  const all = { docId: "d1", highlightText: "", ...props };
  if (!root) {
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  }
  act(() => root!.render(<PublicPdfViewer key={all.docId} token="t" {...all} />));
  await settle();
}

/** The viewer's scrolling container: the one element that has been scrolled. */
function scrollRoot(): HTMLElement {
  let el: HTMLElement | null = host!.querySelector<HTMLElement>("[data-page]");
  while (el && el.scrollTop === 0 && el.parentElement) el = el.parentElement;
  return el ?? host!;
}

describe("PublicPdfViewer citation navigation", () => {
  it("moves the open paper to another passage from where it is, without reloading it", async () => {
    await render({ highlightText: sentence(2, 3), page: 2, request: 1 });
    expect(counters.documentMounts).toBe(1);
    const opened = scrollRoot().scrollTop;
    // Pages are drawn a little narrower than PAGE_W here (the pane's padding),
    // so positions are checked by page rather than to the pixel.
    expect(opened).toBeGreaterThan(PAGE_H / 2);
    expect(opened).toBeLessThan(2 * PAGE_H);
    const before = scrolls.length;

    await render({ highlightText: sentence(5, 2), page: 5, request: 2 });
    expect(counters.documentMounts).toBe(1);
    expect(counters.fileFetches).toBe(1);
    const moves = scrolls.slice(before);
    expect(moves).toHaveLength(1);
    expect(moves[0].behavior).toBe("smooth");
    expect(moves[0].top).toBeGreaterThan(3.5 * PAGE_H);
    expect(moves[0].top).toBeLessThan(5 * PAGE_H);
    expect(host!.querySelector(`[data-page="4"] .cited-passage--flash`)).not.toBeNull();
  });

  it("leaves the page where it is when the cited passage is already on screen", async () => {
    await render({ highlightText: sentence(2, 3), page: 2, request: 1 });
    const before = scrolls.length;
    await render({ highlightText: sentence(2, 3), page: 2, request: 2 });
    expect(scrolls.length).toBe(before);
    expect(host!.querySelector(`[data-page="1"] .cited-passage--flash`)).not.toBeNull();
  });
});
