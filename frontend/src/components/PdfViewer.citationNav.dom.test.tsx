// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import type { PdfViewerProps } from "./pdf/types";

/*
 * A citation click into the paper already open moves the live viewer: the
 * document is not reloaded, the viewer not remounted, and the scroll starts
 * from where the reader is. pdf.js, the page list and the file cache are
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

vi.mock("../lib/pdfCache", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/pdfCache")>()),
  peekPdfObjectUrl: () => "blob:held",
  getPdfObjectUrl: () => { counters.fileFetches++; return Promise.resolve("blob:held"); },
  isPdfMissing: () => false,
}));

vi.mock("../lib/docMetadataCache", () => ({ fetchDocMetadata: () => Promise.resolve({}) }));
vi.mock("../lib/authFetch", () => ({ authFetch: () => Promise.resolve(new Response("[]", { status: 200 })) }));

vi.mock("../hooks/usePdfDocumentText", async () => {
  const { useEffect } = await import("react");
  return {
    usePdfDocumentText: (pdf: unknown, onPages: (pages: typeof PAGES) => void) => {
      useEffect(() => { if (pdf) onPages(PAGES); }, [pdf, onPages]);
    },
  };
});

vi.mock("../hooks/useEmbeddedAnnotations", () => ({
  useEmbeddedAnnotations: () => ({
    registerDocument: () => {},
    renderEpoch: 0,
    hiddenIds: new Set<string>(),
    offerImport: false,
    progress: null,
    freshCount: 0,
    importAll: () => {},
    dismiss: () => {},
  }),
}));

vi.mock("./pdf/ReadingModeOverlay", () => ({ default: () => null }));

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

const { default: PdfViewer } = await import("./PdfViewer");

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

async function render(props: Partial<PdfViewerProps>) {
  const all: PdfViewerProps = { docId: "d1", highlightText: "", hideMetaHeader: true, externalHighlights: [], ...props };
  if (!root) {
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  }
  act(() => root!.render(<PdfViewer key={all.docId} {...all} />));
  await settle();
}

/** The viewer's scrolling container: the one element that has been scrolled. */
function scrollRoot(): HTMLElement {
  let el: HTMLElement | null = host!.querySelector<HTMLElement>("[data-page]");
  while (el && el.scrollTop === 0 && el.parentElement) el = el.parentElement;
  return el ?? host!;
}

describe("PdfViewer citation navigation", () => {
  it("opens a citation on its passage", async () => {
    await render({ highlightText: sentence(2, 3), highlightPage: 2, highlightRequest: 1 });
    expect(counters.documentMounts).toBe(1);
    expect(scrolls).toHaveLength(1);
    // The passage's top (page 2, line 3) lands near the top of the pane.
    expect(scrolls[0].top).toBeGreaterThan(PAGE_H);
    expect(scrolls[0].top).toBeLessThan(2 * PAGE_H);
  });

  it("moves the open paper to another passage from where it is, without reloading it", async () => {
    await render({ highlightText: sentence(2, 3), highlightPage: 2, highlightRequest: 1 });
    const first = scrolls[0].top;
    expect(scrollRoot().scrollTop).toBe(first);

    await render({ highlightText: sentence(5, 2), highlightPage: 5, highlightRequest: 2 });
    expect(counters.documentMounts).toBe(1);
    expect(counters.fileFetches).toBe(1);
    // One scroll, straight from the first passage to the second: never back
    // through page one.
    expect(scrolls).toHaveLength(2);
    expect(scrolls[1].behavior).toBe("smooth");
    expect(scrolls[1].top).toBeGreaterThan(4 * PAGE_H);
    expect(scrolls[1].top).toBeLessThan(5 * PAGE_H);
    expect(scrolls.every((s) => s.top > 0)).toBe(true);
    // The new passage's outline flashes where it landed.
    expect(host!.querySelector(`[data-page="4"] .cited-passage--flash`)).not.toBeNull();
    expect(host!.querySelector(`[data-page="1"] .cited-passage`)).toBeNull();
  });

  it("leaves the page where it is when the cited passage is already on screen", async () => {
    await render({ highlightText: sentence(2, 3), highlightPage: 2, highlightRequest: 1 });
    expect(scrolls).toHaveLength(1);
    const flashBefore = host!.querySelector(`[data-page="1"] .cited-passage`);
    expect(flashBefore).not.toBeNull();

    // The same passage cited again from another sentence of the answer.
    await render({ highlightText: sentence(2, 3), highlightPage: 2, highlightRequest: 2 });
    expect(scrolls).toHaveLength(1);
    expect(counters.documentMounts).toBe(1);
    const flashed = host!.querySelector(`[data-page="1"] .cited-passage--flash`);
    expect(flashed).not.toBeNull();

    // A neighbouring line that is also on screen: no scroll either.
    await render({ highlightText: sentence(2, 4), highlightPage: 2, highlightRequest: 3 });
    expect(scrolls).toHaveLength(1);
  });

  it("jumps without animation for a reader who asked for reduced motion", async () => {
    await render({ highlightText: sentence(1, 1), highlightPage: 1, highlightRequest: 1 });
    reducedMotion = true;
    const before = scrolls.length;
    await render({ highlightText: sentence(6, 5), highlightPage: 6, highlightRequest: 2 });
    expect(scrolls.length).toBe(before + 1);
    expect(scrolls.at(-1)!.behavior).toBe("instant");
  });

  it("sends a quote it can't find to the cited page", async () => {
    await render({ highlightText: sentence(1, 1), highlightPage: 1, highlightRequest: 1 });
    const before = scrolls.length;
    await render({ highlightText: "A sentence that is on no page of this paper at all.", highlightPage: 4, highlightRequest: 2 });
    expect(scrolls.length).toBe(before + 1);
    expect(scrolls.at(-1)!.top).toBe(3 * PAGE_H);
  });

  it("opens another paper afresh", async () => {
    await render({ highlightText: sentence(2, 3), highlightPage: 2, highlightRequest: 1 });
    await render({ docId: "d2", highlightText: sentence(3, 1), highlightPage: 3, highlightRequest: 2 });
    expect(counters.documentMounts).toBe(2);
    expect(counters.fileFetches).toBe(2);
  });
});
