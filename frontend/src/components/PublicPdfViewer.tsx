import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Document } from "react-pdf";
// Without this the text layer is drawn as visible, misplaced text under the
// page. The signed-in viewer imports it too; a logged-out reader never loads that.
import "react-pdf/dist/Page/TextLayer.css";
import VirtualPageList from "./pdf/VirtualPageList";
import CitedPassageSvg from "./pdf/CitedPassageSvg";
import { citedOutline, type CitedOutline } from "./pdf/citedPassage";
import { findMatchingItemIndices } from "./pdf/textMatching";
import { boundsOfItems, passageZoomTarget, spanBoxes } from "./pdf/columnZoom";
import MobileZoomBar from "./pdf/MobileZoomBar";
import { useIsPhone } from "../hooks/useMediaQuery";
import { usePdfZoomGestures } from "../hooks/usePdfZoomGestures";
import { useSmoothPdfZoom } from "../hooks/useSmoothPdfZoom";
import type { PdfDocument, TextItem } from "./pdf/types";
import { usePdfDocumentText, type ExtractedPageText } from "../hooks/usePdfDocumentText";
import { getPublicPdfObjectUrl } from "../lib/pdfCache";
import { pdfDocumentOptions, PDF_EXTERNAL_LINKS } from "../lib/pdfWorker";
import { bandInView, citationNavKey, citationScrollBehavior, pageInView } from "./pdf/citationNav";


const MIN_ZOOM = 1;
const MAX_ZOOM = 3;

/** CSS px left beside a column that has been zoomed to the width of the screen. */
const COLUMN_PADDING_PX = 16;

/** Tallest a passage may be, as a share of the viewport, and still be centred in it. */
const CENTERED_PASSAGE_MAX_RATIO = 0.8;

/** Where a passage too tall to centre starts, as a share of the viewport's height. */
const TALL_PASSAGE_ANCHOR_RATIO = 0.18;

/**
 * Longest the pages stay undrawn waiting for the jump to the passage, counted
 * from the document loading. Past it the reader gets the cited page as it is.
 */
const JUMP_HOLD_TIMEOUT_MS = 3000;

/** How long the jump's scroll waits for the pages to be laid out at its zoom. */
const JUMP_LAYOUT_TIMEOUT_MS = 1000;

/** The scroll that follows the jump's zoom, in PDF units of the cited page. */
interface PendingJump {
  pageIndex: number;
  left: number;
  top: number;
  /** Width of the band to centre across the screen; unset keeps the horizontal position. */
  width?: number;
  height: number;
  pageWidth: number;
  /** CSS width the page is drawn at once the jump's zoom lands. */
  expectedWidth: number;
  /**
   * A move within the document already on screen: it starts from where the
   * reader is, leaves a passage that is already in view where it is, and
   * flashes the outline where it lands.
   */
  inPlace: boolean;
}

/** A deliberately small PDF surface for public conversation links. It can
 * scroll through the cited source, opens on the cited passage (zoomed to its
 * column on a phone, where a fitted page is unreadable) and outlines it, but has no
 * annotations (neither the reader's highlights nor the PDF's own annotation
 * layer), imports, metadata actions, downloads, or authenticated document calls. */
export default function PublicPdfViewer({ token, docId, page, highlightText, request }: {
  token: string;
  docId: string;
  page?: number;
  /** The quote the citation points at; outlined on the page it is found on. */
  highlightText?: string;
  /**
   * Changes with every citation click. The viewer is kept per paper, and a new
   * quote, page or request moves it there from where the reader is.
   */
  request?: number;
}) {
  const rootRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const pageRefs = useRef<Map<number, HTMLDivElement>>(new Map());
  const [blobUrl, setBlobUrl] = useState<string | null>(null);
  const [numPages, setNumPages] = useState(0);
  const [pdf, setPdf] = useState<PdfDocument | null>(null);
  const [width, setWidth] = useState(760);
  const [error, setError] = useState(false);
  /** Every page's text and size, filled in by the background text pass. */
  const [pages, setPages] = useState<Map<number, { items: TextItem[]; width: number; height: number }>>(() => new Map());
  const isPhone = useIsPhone();
  /** Relative to fit-width. Moved by the jump to the passage, a pinch and the zoom pill. */
  const [zoom, setZoom] = useState(1);
  const pageWidth = Math.round(width * zoom);
  // A citation opens on its passage: until the jump has landed the pages stay
  // placeholders, so the cited page is the first thing drawn, once, at the
  // jump's zoom. The viewer is kept per paper, so this is the first citation's.
  const [hold, setHold] = useState(() => !!highlightText?.trim());
  const pendingJumpRef = useRef<PendingJump | null>(null);
  const jumpedRef = useRef(false);
  const [jumpRequest, setJumpRequest] = useState(0);
  // Set once the viewer is sent to a second citation: from then on a citation
  // moves the open document from where the reader is.
  const inPlaceRef = useRef(false);
  const navKeyRef = useRef<string | null>(null);
  // Bumped with every citation request, so a repeated click is sent again.
  const [nav, setNav] = useState(0);
  // Bumped when a move in place lands, to replay the outline's flash.
  const [flash, setFlash] = useState(0);
  // The page the text pass starts from: the one the viewer opened on. A later
  // citation doesn't restart the pass.
  const [textFirstPage] = useState(() => (highlightText?.trim() ? page : undefined));

  // Declared before the effects that place the page, so they see the move.
  useEffect(() => {
    const key = citationNavKey(highlightText, page, request);
    if (navKeyRef.current === key) return;
    if (navKeyRef.current !== null) inPlaceRef.current = true;
    navKeyRef.current = key;
    jumpedRef.current = false;
    setNav((n) => n + 1);
  }, [highlightText, page, request]);

  useEffect(() => {
    let cancelled = false;
    setBlobUrl(null);
    setNumPages(0);
    setPdf(null);
    setPages(new Map());
    setError(false);
    getPublicPdfObjectUrl(token, docId)
      .then((url) => { if (!cancelled) setBlobUrl(url); })
      .catch(() => { if (!cancelled) setError(true); });
    return () => { cancelled = true; };
  }, [token, docId]);

  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    const measure = () => setWidth(Math.max(280, Math.min(900, root.clientWidth - 32)));
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(root);
    return () => observer.disconnect();
  }, []);

  usePdfDocumentText(pdf, useCallback((batch: ExtractedPageText[]) => {
    setPages((prev) => {
      const next = new Map(prev);
      for (const p of batch) {
        const items = p.textContent.items.filter((item): item is TextItem => "str" in item);
        next.set(p.pageIndex, { items, width: p.pageWidth, height: p.pageHeight });
      }
      return next;
    });
  }, []), textFirstPage);

  const pageAspect = useCallback((pageIndex: number) => {
    // Pages of a paper share a size almost without exception, so one the text
    // pass hasn't reached borrows the first size that is known.
    const p = pages.get(pageIndex) ?? pages.values().next().value;
    return p && p.width > 0 ? p.height / p.width : undefined;
  }, [pages]);

  // The quote's outline, on the cited page if it is there, else on the first
  // page it is found on (a source's page number can be off by one).
  const outline = useMemo<{ pageIndex: number; outline: CitedOutline; indices: Set<number> } | null>(() => {
    const text = highlightText?.trim();
    if (!text) return null;
    const order = [...pages.keys()].sort((a, b) => a - b);
    const cited = page ? page - 1 : -1;
    if (order.includes(cited)) order.unshift(cited);
    for (const idx of order) {
      const p = pages.get(idx)!;
      const indices = findMatchingItemIndices(p.items, text);
      if (indices.size === 0) continue;
      const o = citedOutline(p.items, p, indices);
      if (o) return { pageIndex: idx, outline: o, indices };
    }
    return null;
  }, [highlightText, pages, page]);

  /** Put the top of the cited page at the top of the viewer. */
  const openOnCitedPage = useCallback(() => {
    const root = rootRef.current;
    const el = page ? pageRefs.current.get(page - 1) : undefined;
    // Scroll the viewer only. scrollIntoView would also move every scrolling
    // ancestor: where this viewer sits inside a longer page, the page jumped.
    if (root && el) root.scrollTop += el.getBoundingClientRect().top - root.getBoundingClientRect().top;
  }, [page]);

  // Open at the cited page, then move to the passage once it has been found.
  // Only on opening: a later citation moves from where the reader is.
  useEffect(() => { if (numPages && !inPlaceRef.current) openOnCitedPage(); }, [numPages, openOnCitedPage]);

  // The passage has been found: zoom to its column on a phone, and queue the
  // scroll that centres it. Once per citation, so later text batches and
  // resizes don't drag a reader who has scrolled away back to the quote.
  useEffect(() => {
    if (!outline || jumpedRef.current) return;
    const p = pages.get(outline.pageIndex);
    if (!p) return;
    const boxes = spanBoxes(p.items, p.height);
    const passage = boundsOfItems(boxes, outline.indices);
    if (!passage) return;
    jumpedRef.current = true;
    const target = isPhone
      ? passageZoomTarget({ boxes, passage, pageWidth: p.width, fitWidth: width, padding: COLUMN_PADDING_PX, maxZoom: MAX_ZOOM })
      : null;
    const nextZoom = target ? target.zoom : zoom;
    pendingJumpRef.current = {
      pageIndex: outline.pageIndex,
      left: target ? target.left : 0,
      top: passage.top,
      width: target?.width,
      height: passage.bottom - passage.top,
      pageWidth: p.width,
      expectedWidth: Math.round(width * nextZoom),
      inPlace: inPlaceRef.current,
    };
    setZoom(nextZoom);
    setJumpRequest((n) => n + 1);
    // `nav` re-sends a repeated click on the same passage.
  }, [outline, pages, isPhone, width, zoom, nav]);

  // Run the queued scroll once the pages have been laid out at the jump's zoom.
  useEffect(() => {
    if (!pendingJumpRef.current) return;
    const deadline = performance.now() + JUMP_LAYOUT_TIMEOUT_MS;
    let frame = requestAnimationFrame(function apply() {
      const jump = pendingJumpRef.current;
      const root = rootRef.current;
      if (!jump || !root) return;
      const rect = pageRefs.current.get(jump.pageIndex)
        ?.querySelector<HTMLElement>(".react-pdf__Page, .pdf-page-placeholder")
        ?.getBoundingClientRect();
      const timedOut = performance.now() > deadline;
      if (rect && rect.width > 0 && (timedOut || Math.abs(rect.width - jump.expectedWidth) <= 2)) {
        const scale = rect.width / jump.pageWidth;
        const rootRect = root.getBoundingClientRect();
        const height = jump.height * scale;
        // Centred down the screen; a passage taller than it starts near the top.
        const above = height <= root.clientHeight * CENTERED_PASSAGE_MAX_RATIO
          ? (root.clientHeight - height) / 2
          : root.clientHeight * TALL_PASSAGE_ANCHOR_RATIO;
        const passageTop = rect.top + jump.top * scale - rootRect.top;
        const top = Math.max(0, root.scrollTop + passageTop - above);
        if (jump.inPlace && bandInView(passageTop, passageTop + height, root.clientHeight)) {
          // The passage is on screen already: leave the page where it is.
        } else if (jump.width === undefined) root.scrollTo({ top, behavior: jump.inPlace ? citationScrollBehavior() : "instant" });
        else {
          // Centred across the screen when the band fits it at this zoom.
          const bandWidth = jump.width * scale;
          const beside = bandWidth <= root.clientWidth ? (root.clientWidth - bandWidth) / 2 : COLUMN_PADDING_PX / 2;
          root.scrollTo({
            left: Math.max(0, root.scrollLeft + rect.left + jump.left * scale - rootRect.left - beside),
            top,
            behavior: "instant",
          });
        }
        pendingJumpRef.current = null;
        setHold(false);
        if (jump.inPlace) setFlash((n) => n + 1);
        return;
      }
      if (!timedOut) frame = requestAnimationFrame(apply);
      else { pendingJumpRef.current = null; setHold(false); }
    });
    return () => cancelAnimationFrame(frame);
  }, [jumpRequest, pageWidth, pages]);

  // No passage to jump to (the quote matched nowhere, or the text is taking
  // too long): show the cited page rather than hold a blank pane.
  const allPagesRead = numPages > 0 && pages.size >= numPages;
  useEffect(() => {
    if (!hold || !pdf) return;
    const giveUp = () => {
      if (jumpedRef.current) return;
      openOnCitedPage();
      setHold(false);
    };
    if (allPagesRead && !outline) { giveUp(); return; }
    const timer = window.setTimeout(giveUp, JUMP_HOLD_TIMEOUT_MS);
    return () => window.clearTimeout(timer);
  }, [hold, pdf, allPagesRead, outline, openOnCitedPage]);

  // A move in place whose quote is on no page (or that has none) goes to the
  // page the source names, unless that page is the one being read.
  useEffect(() => {
    if (!inPlaceRef.current || jumpedRef.current || !page || !numPages) return;
    if (highlightText?.trim() && (outline || !allPagesRead)) return;
    const root = rootRef.current;
    const el = pageRefs.current.get(page - 1);
    if (!root || !el) return;
    jumpedRef.current = true;
    const rootTop = root.getBoundingClientRect().top;
    const rect = el.getBoundingClientRect();
    if (!pageInView(rect.top - rootTop, rect.bottom - rootTop, root.clientHeight)) {
      root.scrollTo({ top: Math.max(0, root.scrollTop + rect.top - rootTop), behavior: citationScrollBehavior() });
    }
  }, [nav, page, numPages, highlightText, outline, allPagesRead]);

  usePdfZoomGestures({
    enabled: isPhone,
    scrollRef: rootRef,
    getZoom: useCallback(() => zoom, [zoom]),
    setZoom,
    minZoom: MIN_ZOOM,
    maxZoom: MAX_ZOOM,
  });
  // Desktop trackpad pinch / Ctrl+wheel: previewed as a transform, laid out once it settles.
  useSmoothPdfZoom({
    enabled: !isPhone,
    scrollRef: rootRef,
    contentRef,
    getZoom: useCallback(() => zoom, [zoom]),
    setZoom,
    minZoom: MIN_ZOOM,
    maxZoom: MAX_ZOOM,
  });
  const zoomStep = (delta: number) => {
    setZoom((z) => Math.round(Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, z + delta)) * 100) / 100);
  };

  const renderOverlay = useCallback((pageIndex: number, rotate: number) => (
    // Re-keyed per flash, so the outline's animation plays again.
    outline && outline.pageIndex === pageIndex ? <CitedPassageSvg key={flash} outline={outline.outline} rotate={rotate} flash={flash > 0} /> : null
  ), [outline, flash]);

  return (
    <div className="public-pdf-viewer-wrap">
    <div className="public-pdf-viewer" ref={rootRef} aria-label="Shared source PDF">
      {error && <p className="public-pdf-viewer__message">This source PDF is no longer available.</p>}
      {!error && !blobUrl && <p className="public-pdf-viewer__message">Loading source PDF…</p>}
      {blobUrl && (
        <div ref={contentRef}>
        <Document
          file={blobUrl}
          options={pdfDocumentOptions()}
          {...PDF_EXTERNAL_LINKS}
          suspense={false}
          onLoadSuccess={(doc) => { setNumPages(doc.numPages); setPdf(doc as PdfDocument); }}
          onLoadError={() => setError(true)}
        >
          <VirtualPageList
            numPages={numPages}
            width={pageWidth}
            scrollRootRef={rootRef}
            pageRefs={pageRefs}
            makePageRenderer={() => undefined}
            renderPageOverlay={renderOverlay}
            annotations={false}
            pageAspect={pageAspect}
            hold={hold}
          />
        </Document>
        </div>
      )}
    </div>
    {isPhone && blobUrl && (
      <MobileZoomBar
        zoom={zoom}
        onZoomIn={() => zoomStep(0.25)}
        onZoomOut={() => zoomStep(-0.25)}
        onFitWidth={() => setZoom(MIN_ZOOM)}
      />
    )}
    </div>
  );
}
