import type React from "react";
import { memo, useCallback, useEffect, useRef, useState } from "react";
import type { PDFPageProxy } from "pdfjs-dist";
import { Page } from "react-pdf";
import { ZOOM_SETTLED_EVENT, isZooming } from "../../hooks/useSmoothPdfZoom";
import { releasePagePicture } from "./pageBackdrop";
import { SHARP_CLASS, createPageSharpener, type PageSharpener } from "./sharpPages";
import type { TextContent } from "./types";

/**
 * Windowed page list for a react-pdf `<Document>`.
 *
 * Every page keeps a placeholder box in the DOM — so scroll height, the page-ref
 * registry and scroll-to-page keep working for the whole document — but only the
 * pages near the viewport mount a `<Page>`. That matters because each rendered
 * page is a canvas whose backing store lives in GPU memory: a 40-page paper at
 * fit-width on a 2× display costs several hundred MB of VRAM when every page is
 * mounted at once. Unmounting a page zeroes its canvas, which releases those
 * graphics resources immediately.
 */

/** Fallback page aspect (height / width) for pages that have never rendered — US Letter. */
const DEFAULT_ASPECT = 11 / 8.5;

/**
 * Extra scroll-root heights kept rendered above and below the viewport. Big enough
 * that ordinary scrolling lands on a painted page, small enough to keep the number
 * of live canvases bounded.
 */
const OVERSCAN_RATIO = 0.75;
const OVERSCAN_ROOT_MARGIN = `${OVERSCAN_RATIO * 100}% 0px`;

/**
 * Canvas budget for the whole window, in device pixels. A backing store costs
 * ~4 bytes per pixel of GPU memory, so 32M pixels is ~128MB — an upper bound the
 * window only approaches when many pages fit on screen at once.
 */
const WINDOW_CANVAS_PIXELS = 32_000_000;

/**
 * Per-page share of that budget. At 300% zoom on a 2× display a single page would
 * otherwise ask for well over 100MB on its own.
 */
const MAX_CANVAS_PIXELS = 8_000_000;

/** Pages always rendered around the middle of the window, budget or not. */
const MIN_RENDERED_PAGES = 3;

/** Ceiling on canvases alive at once, whatever the viewport height or zoom. */
const MAX_RENDERED_PAGES = 12;

/** Pages beyond the window's edge that stay mounted until the reader is clearly past them. */
const RETAIN_PAGES = 2;

/** Pages rendered on mount, before the observer's first callback arrives. */
const INITIAL_WINDOW = [0, 1];

/**
 * Device-pixel ratio to render a page at: the display's own ratio, reduced when
 * that would blow the per-page pixel budget (large page × high zoom × retina).
 */
function canvasDevicePixelRatio(cssWidth: number, aspect: number): number {
  const base = (typeof window !== "undefined" && window.devicePixelRatio) || 1;
  const cssPixels = Math.max(1, cssWidth * cssWidth * aspect);
  const budgeted = Math.sqrt(MAX_CANVAS_PIXELS / cssPixels);
  return Math.max(0.5, Math.min(base, budgeted));
}

function sameSet(a: Set<number>, b: Set<number>): boolean {
  if (a.size !== b.size) return false;
  for (const v of a) if (!b.has(v)) return false;
  return true;
}

/** Two, so that a sharper picture can be drawn while the last one shows. Theirs
 *  is the page canvas's class too, for the theme filters. */
const SPARE_CANVASES = [0, 1].map((n) => (
  <canvas key={n} className={`react-pdf__Page__canvas ${SHARP_CLASS}`} width={0} height={0} style={{ visibility: "hidden" }} aria-hidden="true" />
));

interface PageDrawingProps {
  pageIndex: number;
  width: number;
  rotate?: number;
  aspect: number;
  annotations: boolean;
  /** Zoomed by scaling, and sharpened at rest (see sharpPages). */
  scaled: boolean;
  customTextRenderer: ReturnType<VirtualPageListProps["makePageRenderer"]>;
  renderPageOverlay: VirtualPageListProps["renderPageOverlay"];
  onDrawn: (pageIndex: number, page: PDFPageProxy | null) => void;
  onGetText: (pageIndex: number, textContent: TextContent) => void;
}

/** One drawn page. Memoized: it is redrawn for its own reasons, not for its neighbours'. */
const PageDrawing = memo(function PageDrawing({
  pageIndex, width, rotate, aspect, annotations, scaled, customTextRenderer, renderPageOverlay, onDrawn, onGetText,
}: PageDrawingProps) {
  const placeholder = <div className="pdf-page-placeholder" style={{ width, height: Math.round(width * aspect) }} aria-hidden="true" />;
  return (
    // Opt out of react-pdf's Suspense mode: a page mounting as it scrolls into
    // the window would otherwise suspend to the nearest <Suspense> boundary —
    // the lazy-load one wrapping the whole viewer — and blank it until
    // getPage() resolves. The placeholder props below only apply without it.
    <Page
      suspense={false}
      pageNumber={pageIndex + 1}
      width={width}
      rotate={rotate}
      devicePixelRatio={canvasDevicePixelRatio(width, aspect)}
      loading={placeholder}
      noData={placeholder}
      error={placeholder}
      onRenderSuccess={(page) => onDrawn(pageIndex, page as unknown as PDFPageProxy)}
      onRenderError={() => onDrawn(pageIndex, null)}
      onGetTextSuccess={(tc) => onGetText(pageIndex, tc as TextContent)}
      customTextRenderer={customTextRenderer}
      renderAnnotationLayer={annotations}
    >
      {scaled && SPARE_CANVASES}
      {renderPageOverlay?.(pageIndex, rotate ?? 0)}
    </Page>
  );
});

interface VirtualPageListProps {
  numPages: number;
  /** CSS width each page is shown at. */
  width: number;
  /**
   * Draw every page at this width and scale it to `width`, so that a zoom
   * redraws nothing: not the canvases, and not the hundreds of text spans a
   * dense page lays over them. The pages in view are sharpened once the
   * surface rests (see sharpPages). Without it, pages are drawn at `width`.
   */
  drawWidth?: number;
  rotate?: number;
  /** Scrollable ancestor the pages live in — used as the IntersectionObserver root. */
  scrollRootRef: React.RefObject<HTMLDivElement | null>;
  /** Shared page-element registry, keyed by page index (used for scroll-to-page). */
  pageRefs: React.MutableRefObject<Map<number, HTMLDivElement>>;
  /** Extra work when a page element mounts/unmounts (reading mode's pending scroll restore). */
  onPageRef?: (pageIndex: number, el: HTMLDivElement | null) => void;
  /**
   * False while this list is covered by something else (reading mode open over the
   * inline viewer): placeholders keep the scroll position, no canvas stays alive.
   */
  active?: boolean;
  onGetTextSuccess?: (pageIndex: number, textContent: TextContent) => void;
  /** The same function for a page until what it draws changes: a new one rebuilds the text layer. */
  makePageRenderer: (pageIndex: number) => ((props: { str: string; itemIndex: number }) => string) | undefined;
  /** Drawn inside each rendered page, over its text layer (the cited-passage box). */
  renderPageOverlay?: (pageIndex: number, rotate: number) => React.ReactNode;
  /** Draw the PDF's own annotation layer (its links and notes). Off for public share links. */
  annotations?: boolean;
  /** Bump to draw the mounted pages afresh (the set of PDF annotations to leave out changed). */
  renderEpoch?: number;
  /**
   * A page's aspect (height / width) as the PDF itself states it, where known.
   * Lets a page that has never been drawn reserve its true box, so a scroll
   * worked out against placeholders still holds once the pages render.
   */
  pageAspect?: (pageIndex: number) => number | undefined;
  /**
   * True while the viewer is about to jump somewhere else (a citation opening
   * on its passage): every page stays a placeholder, so nothing is drawn at the
   * top of the document only to be thrown away. On release the window is taken
   * from where the surface is then scrolled to.
   */
  hold?: boolean;
}

export default function VirtualPageList({
  numPages,
  width,
  drawWidth,
  rotate,
  scrollRootRef,
  pageRefs,
  onPageRef,
  active = true,
  onGetTextSuccess,
  makePageRenderer,
  renderPageOverlay,
  annotations = true,
  pageAspect,
  hold = false,
  renderEpoch = 0,
}: VirtualPageListProps) {
  // Pages whose canvas is mounted.
  const [rendered, setRendered] = useState<Set<number>>(() => new Set(INITIAL_WINDOW));
  // Measured aspect (height / width) per page, learned as pages render. Unmeasured
  // pages fall back to the first measured one, then to US Letter.
  const [aspects, setAspects] = useState<Map<number, number>>(() => new Map());
  const fallbackAspect = aspects.values().next().value ?? DEFAULT_ASPECT;
  // The PDF's own page sizes describe the unrotated page.
  const statedAspect = rotate ? undefined : pageAspect;
  /**
   * The stated aspect wins over the measured one: the two differ by a rounded
   * pixel, and switching between them as pages render would move every page
   * below by that pixel — enough, over twenty pages, to shift a passage the
   * viewer has just been scrolled to.
   */
  const aspectOf = (pageIndex: number) => statedAspect?.(pageIndex) ?? aspects.get(pageIndex) ?? fallbackAspect;
  // Live view of the sizing inputs, so the observer callback can budget GPU memory
  // without being re-created (and re-observing every page) as they change.
  const pageWidth = drawWidth ?? width;
  const sizingRef = useRef({ width: pageWidth, aspectOf });
  sizingRef.current = { width: pageWidth, aspectOf };
  // Pages stay placeholders until a hold is released (see `hold`).
  const [released, setReleased] = useState(!hold);
  const intersectingRef = useRef<Set<number>>(new Set());
  const observerRef = useRef<IntersectionObserver | null>(null);
  // Kept in a ref so an inline callback from the caller doesn't re-create the ref
  // callback below, which would detach and re-attach every page element on render.
  const onPageRefRef = useRef(onPageRef);
  onPageRefRef.current = onPageRef;

  /** GPU cost of rendering one page, in device pixels. */
  const pageCanvasPixels = useCallback((pageIndex: number) => {
    const { width: cssWidth, aspectOf: aspectFor } = sizingRef.current;
    const aspect = aspectFor(pageIndex);
    const ratio = canvasDevicePixelRatio(cssWidth, aspect);
    return cssWidth * cssWidth * aspect * ratio * ratio;
  }, []);

  const recomputeRendered = useCallback(() => {
    const visible = [...intersectingRef.current].sort((a, b) => a - b);
    // Nothing reported yet, or the reader is mid-fling between observed pages:
    // keep what's mounted rather than blanking the view.
    if (visible.length === 0) return;
    // Render outwards from the middle of the window, stopping at the GPU budget.
    const centre = visible[Math.floor(visible.length / 2)];
    const byDistance = [...visible].sort((a, b) => Math.abs(a - centre) - Math.abs(b - centre) || a - b);
    const next = new Set<number>();
    let pixels = 0;
    for (const pageIndex of byDistance) {
      const cost = pageCanvasPixels(pageIndex);
      if (next.size >= MIN_RENDERED_PAGES && (next.size >= MAX_RENDERED_PAGES || pixels + cost > WINDOW_CANVAS_PIXELS)) break;
      next.add(pageIndex);
      pixels += cost;
    }
    // Hysteresis: a page that just left the window stays mounted while it is within
    // a couple of pages of it and the budget allows, so scrolling back over it shows
    // the drawn canvas instead of a blank placeholder waiting on a fresh render.
    setRendered((prev) => {
      const merged = new Set(next);
      let keptPixels = pixels;
      const lo = visible[0] - RETAIN_PAGES;
      const hi = visible[visible.length - 1] + RETAIN_PAGES;
      for (const pageIndex of [...prev].sort((a, b) => Math.abs(a - centre) - Math.abs(b - centre))) {
        if (merged.has(pageIndex) || pageIndex < lo || pageIndex > hi) continue;
        const cost = pageCanvasPixels(pageIndex);
        if (merged.size >= MAX_RENDERED_PAGES || keptPixels + cost > WINDOW_CANVAS_PIXELS) break;
        merged.add(pageIndex);
        keptPixels += cost;
      }
      return sameSet(prev, merged) ? prev : merged;
    });
  }, [pageCanvasPixels]);

  // Observe the placeholder boxes: they exist for every page whether or not its
  // canvas is mounted, so the window grows back as the reader scrolls.
  useEffect(() => {
    if (!active || numPages === 0) return;
    const root = scrollRootRef.current ?? null;
    const observer = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          const idx = Number((entry.target as HTMLElement).dataset.vpIdx ?? "-1");
          if (!Number.isInteger(idx) || idx < 0) continue;
          if (entry.isIntersecting) intersectingRef.current.add(idx);
          else intersectingRef.current.delete(idx);
        }
        // Fingers on the page: what comes into view is drawn once they lift.
        if (!isZooming(root)) recomputeRendered();
      },
      { root, rootMargin: OVERSCAN_ROOT_MARGIN, threshold: 0 },
    );
    observerRef.current = observer;
    for (const el of pageRefs.current.values()) observer.observe(el);
    const intersecting = intersectingRef.current;
    root?.addEventListener(ZOOM_SETTLED_EVENT, recomputeRendered);
    return () => {
      root?.removeEventListener(ZOOM_SETTLED_EVENT, recomputeRendered);
      observer.disconnect();
      observerRef.current = null;
      intersecting.clear();
    };
  }, [active, numPages, scrollRootRef, pageRefs, recomputeRendered]);

  // Releasing a hold: the observer may not have reported the scroll that came
  // with the release yet, so read the window straight from the layout rather
  // than mount the pages it last saw (the top of the document) for a frame.
  useEffect(() => {
    if (hold || released) return;
    const root = scrollRootRef.current;
    if (root) {
      const rootRect = root.getBoundingClientRect();
      const margin = rootRect.height * OVERSCAN_RATIO;
      const visible: number[] = [];
      for (const [pageIndex, el] of pageRefs.current) {
        const rect = el.getBoundingClientRect();
        if (rect.bottom >= rootRect.top - margin && rect.top <= rootRect.bottom + margin) visible.push(pageIndex);
      }
      if (visible.length > 0) {
        intersectingRef.current.clear();
        for (const pageIndex of visible) intersectingRef.current.add(pageIndex);
        setRendered(new Set());
        recomputeRendered();
      }
    }
    setReleased(true);
  }, [hold, released, scrollRootRef, pageRefs, recomputeRendered]);

  // Inactive (covered by reading mode): drop every canvas — the placeholders hold
  // the scroll position. Re-seed a window when the list is shown again.
  useEffect(() => {
    setRendered((prev) => {
      if (!active) return prev.size === 0 ? prev : new Set();
      return prev.size === 0 ? new Set(INITIAL_WINDOW) : prev;
    });
  }, [active]);

  // A rotation change invalidates every measured aspect.
  useEffect(() => {
    setAspects((prev) => (prev.size === 0 ? prev : new Map()));
  }, [rotate]);

  const registerPage = useCallback(
    (pageIndex: number) => (el: HTMLDivElement | null) => {
      const observer = observerRef.current;
      const previous = pageRefs.current.get(pageIndex);
      if (previous && previous !== el) observer?.unobserve(previous);
      if (el) {
        el.dataset.vpIdx = String(pageIndex);
        pageRefs.current.set(pageIndex, el);
        observer?.observe(el);
      } else {
        pageRefs.current.delete(pageIndex);
        intersectingRef.current.delete(pageIndex);
      }
      onPageRefRef.current?.(pageIndex, el);
    },
    [pageRefs],
  );

  /**
   * Record how tall a page actually rendered, so its placeholder reserves the same
   * box once the canvas is dropped. Measured from the DOM rather than the page
   * viewport so rotation and any page-level CSS are already accounted for.
   */
  const measurePage = useCallback(
    (pageIndex: number) => {
      const el = pageRefs.current.get(pageIndex);
      const drawn = drawWidth === undefined ? el : el?.querySelector<HTMLElement>(".react-pdf__Page");
      if (!drawn?.offsetHeight || !pageWidth) return;
      const aspect = drawn.offsetHeight / pageWidth;
      setAspects((prev) => {
        const known = prev.get(pageIndex);
        if (known !== undefined && Math.abs(known - aspect) < 0.002) return prev;
        const next = new Map(prev);
        next.set(pageIndex, aspect);
        return next;
      });
    },
    [pageRefs, drawWidth, pageWidth],
  );

  const sharpenerRef = useRef<PageSharpener | null>(null);
  const viewRef = useRef({ drawWidth: pageWidth, width, rotate, drawnRatio: 1 });
  viewRef.current = { drawWidth: pageWidth, width, rotate, drawnRatio: canvasDevicePixelRatio(pageWidth, fallbackAspect) };
  const scaled = drawWidth !== undefined;
  useEffect(() => {
    const root = scrollRootRef.current;
    if (!scaled || !active || !root) return;
    const sharpener = createPageSharpener(root, pageRefs.current, () => viewRef.current);
    sharpenerRef.current = sharpener;
    return () => { sharpenerRef.current = null; sharpener.destroy(); };
  }, [scaled, active, scrollRootRef, pageRefs, numPages]);
  useEffect(() => { sharpenerRef.current?.update(); }, [width]);
  useEffect(() => { sharpenerRef.current?.reset(); }, [pageWidth, rotate, renderEpoch]);

  const latestRef = useRef({ measurePage, onGetTextSuccess });
  latestRef.current = { measurePage, onGetTextSuccess };
  const onDrawn = useCallback((pageIndex: number, page: PDFPageProxy | null) => {
    releasePagePicture(pageRefs.current.get(pageIndex));
    if (!page) return;
    latestRef.current.measurePage(pageIndex);
    sharpenerRef.current?.pageDrawn(pageIndex, page);
  }, [pageRefs]);
  const onGetText = useCallback((pageIndex: number, textContent: TextContent) => {
    latestRef.current.onGetTextSuccess?.(pageIndex, textContent);
  }, []);

  if (numPages === 0) return null;

  return (
    <>
      {Array.from({ length: numPages }, (_, i) => {
        const aspect = aspectOf(i);
        const content = released && rendered.has(i) ? (
          <PageDrawing
            key={renderEpoch}
            pageIndex={i}
            width={pageWidth}
            rotate={rotate}
            aspect={aspect}
            annotations={annotations}
            scaled={scaled}
            customTextRenderer={makePageRenderer(i)}
            renderPageOverlay={renderPageOverlay}
            onDrawn={onDrawn}
            onGetText={onGetText}
          />
        ) : (
          <div
            className="pdf-page-placeholder"
            style={{ width: pageWidth, height: Math.round(pageWidth * aspect) }}
            aria-hidden="true"
          />
        );
        return (
          // As wide as its page: a zoomed page is wider than the pane, and a slot
          // left at the pane's width is scrolled out of view sideways once the
          // reader pans to a right-hand column — the observer then reports the
          // page as off-screen and its canvas is never mounted.
          <div
            key={i}
            ref={registerPage(i)}
            className={`pdf-page-slot${scaled ? " pdf-page-slot--scaled" : ""}`}
            style={scaled ? { width, height: Math.round(width * aspect) } : { minWidth: width }}
          >
            {scaled ? (
              <div className="pdf-page-scale" style={{ width: pageWidth, transform: width === pageWidth ? undefined : `scale(${width / pageWidth})` }}>
                {content}
              </div>
            ) : content}
          </div>
        );
      })}
    </>
  );
}
