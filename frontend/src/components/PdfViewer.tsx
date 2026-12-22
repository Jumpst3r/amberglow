import { useEffect, useState, useCallback, useRef, useMemo, startTransition, memo } from "react";
import { authFetch } from "../lib/authFetch";
import { Document, type DocumentProps } from "react-pdf";
import "react-pdf/dist/Page/AnnotationLayer.css";
import "react-pdf/dist/Page/TextLayer.css";

import type { PdfViewerProps, PdfDocument, TextItem, TextContent, DocMetadata } from "./pdf/types";
import { findMatchingItemIndices, findMatchingItemRanges, findSearchItemIndices, type ItemRanges } from "./pdf/textMatching";
import { makePageRenderer } from "./pdf/pageRenderer";
import VirtualPageList from "./pdf/VirtualPageList";
import MetadataHeader from "./pdf/MetadataHeader";
import SearchBar from "./pdf/SearchBar";
import ReadingModeOverlay from "./pdf/ReadingModeOverlay";
import { useBackDismiss } from "../hooks/useBackDismiss";
import AnnotationToolbar from "./pdf/AnnotationToolbar";
import AnnotationCard from "./pdf/AnnotationCard";
import HighlightGutter from "./pdf/HighlightGutter";
import { usePdfHighlights } from "../hooks/usePdfHighlights";
import { useEmbeddedAnnotations } from "../hooks/useEmbeddedAnnotations";
import { downloadPdfWithAnnotations } from "../lib/pdfAnnotations/download";
import { BackIcon, CloseIcon, ImportIcon } from "./pdf/annotationIcons";
import { useIsPhone, PHONE_QUERY } from "../hooks/useMediaQuery";
import { usePdfZoomGestures } from "../hooks/usePdfZoomGestures";
import { useSmoothPdfZoom } from "../hooks/useSmoothPdfZoom";
import { usePdfDocumentText, type ExtractedPageText } from "../hooks/usePdfDocumentText";
import { getCachedUserEmail } from "../lib/currentUser";
import { getPdfObjectUrl, isPdfMissing, peekPdfObjectUrl, pdfStreamSource, putPdfBytes } from "../lib/pdfCache";
import PdfLoadError, { type PdfLoadFailure } from "./pdf/PdfLoadError";
import { pdfDocumentOptions, PDF_EXTERNAL_LINKS } from "../lib/pdfWorker";
import { fetchDocMetadata } from "../lib/docMetadataCache";
import { onPdfReadingThemeChange, readPdfReadingTheme, type PdfReadingTheme } from "../lib/pdfViewingPrefs";
import type { Citation } from "../types/library";
import ReferenceCard, { type ReferencePreview, type ReferenceCardState } from "./pdf/ReferenceCard";
import { extractReferenceDoi, citationForReferenceText, resolveInternalLink, destinationPoint, classifyDestinationName, classifySourceText } from "./pdf/citationLinks";
import { readLinkSource, linkDestinationName, type LinkSource } from "./pdf/linkSource";
import { boundsOfItems, columnFitZoom, detectColumnBounds, passageZoomTarget, spanBoxes } from "./pdf/columnZoom";
import CitedPassageSvg from "./pdf/CitedPassageSvg";
import { citedOutline, type CitedOutline } from "./pdf/citedPassage";
import MobileZoomBar from "./pdf/MobileZoomBar";
import { useTextLayerSelection } from "./pdf/useTextLayerSelection";
import { bandInView, citationNavKey, citationScrollBehavior, pageInView } from "./pdf/citationNav";


/** Structural equality for the chunk-highlight map, so re-deriving it doesn't re-trigger scrolls. */
function sameHighlightMap(a: Map<number, Set<number>>, b: Map<number, Set<number>>): boolean {
  if (a.size !== b.size) return false;
  for (const [page, items] of a) {
    const other = b.get(page);
    if (!other || other.size !== items.size) return false;
    for (const idx of items) if (!other.has(idx)) return false;
  }
  return true;
}

type PdfItemClick = Parameters<NonNullable<DocumentProps["onItemClick"]>>[0];

/** Where an internal link leads, on the surface it was clicked on. */
interface LinkJump {
  surface: "inline" | "reading";
  pageNumber: number;
  dest: unknown;
}

/** Where the reader was before following a link, so they can go back. */
interface LinkReturn {
  surface: "inline" | "reading";
  top: number;
  left: number;
}

function previewFromCitation(citation: Citation): ReferencePreview {
  return {
    title: citation.parsed_title || citation.raw_reference || "Untitled reference",
    authors: citation.parsed_authors || "",
    year: citation.parsed_year || "",
    venue: "",
    doi: citation.reference_doi || "",
    matchedDocId: citation.matched_doc_id,
  };
}

function previewFromRawReference(rawReference: string): ReferencePreview {
  const compact = rawReference.replace(/\s+/g, " ").trim();
  return {
    title: compact || "Untitled reference",
    authors: "",
    year: /\b(?:18|19|20)\d{2}\b/.exec(compact)?.[0] ?? "",
    venue: "",
    doi: extractReferenceDoi(compact),
    matchedDocId: null,
  };
}

interface ResolvedReferencePreviewResponse {
  title?: string;
  authors?: string;
  year?: string;
  venue?: string;
  doi?: string;
  abstract?: string;
  cited_by_count?: number;
  matched_doc_id?: string | null;
  openalex_checked?: boolean;
}

function previewFromResolvedReference(rawReference: string, resolved: ResolvedReferencePreviewResponse): ReferencePreview {
  const fallback = previewFromRawReference(rawReference);
  return {
    title: resolved.title?.trim() || fallback.title,
    authors: resolved.authors?.trim() || "",
    year: resolved.year?.trim() || fallback.year,
    venue: resolved.venue?.trim() || "",
    doi: resolved.doi?.trim() || fallback.doi,
    abstract: resolved.abstract?.trim() || "",
    citedByCount: typeof resolved.cited_by_count === "number" ? resolved.cited_by_count : undefined,
    matchedDocId: resolved.matched_doc_id ?? null,
    openAlexChecked: resolved.openalex_checked === true,
  };
}

/** Starting zoom for reading mode — see the `zoom` state for why it varies. */
const DEFAULT_ZOOM =
  typeof window !== "undefined" && window.matchMedia(PHONE_QUERY).matches ? 1 : 0.5;

/** Zoom range the phone gestures, the zoom bar and the inline pane's pinch work in. */
const MIN_PHONE_ZOOM = 1;
const MAX_PHONE_ZOOM = 3;

/** Zoom range of reading mode's toolbar, shortcuts and desktop pinch. */
const MIN_READING_ZOOM = 0.25;
const MAX_READING_ZOOM = 3;

/** A zoom this close to fit-width counts as fitted, for the double-tap toggle. */
const FIT_EPSILON = 0.05;

/**
 * Where in the viewport a passage being jumped to is placed, as a share of its
 * height, when it can't be centred: on a desktop pane, or a passage too tall
 * to fit the screen, whose first lines are then what the reader needs.
 */
const CITATION_ANCHOR_RATIO = 0.18;

/** Tallest a passage may be, as a share of the viewport, and still be centred in it. */
const CENTERED_PASSAGE_MAX_RATIO = 0.8;

/**
 * Longest the inline pages stay undrawn waiting for a citation jump, counted
 * from the document loading. The jump normally lands within a few hundred
 * milliseconds; past this (no match, a page whose text won't parse) the reader
 * gets the document from the top rather than a blank pane.
 */
const CITATION_HOLD_TIMEOUT_MS = 3000;

/** CSS px left beside a column that has been zoomed to the width of the screen. */
const COLUMN_PADDING_PX = 16;

/**
 * Where a double-tap lands when the page's columns can't be read: a scan with no
 * text layer, or a page whose text the background pass hasn't reached. Half the
 * page across is about a column's worth on a two-column paper.
 */
const DOUBLE_TAP_FALLBACK_ZOOM = 2;

/**
 * How long a queued scroll waits for the pages to be laid out at the new zoom
 * before it scrolls anyway, using the geometry as it then stands. A slow phone
 * can take well over a second to commit a zoom while it is also drawing pages
 * and extracting text; giving up instead would leave the reader zoomed in on
 * the top of page one.
 */
const FOCUS_LAYOUT_TIMEOUT_MS = 2500;

/** Which of the viewer's two scrolling surfaces a zoom or a scroll applies to. */
type PdfSurface = "inline" | "reading";

/**
 * A column the viewer is on its way to: the zoom has been set, and the scroll
 * follows once the pages have been laid out at their new width.
 */
interface PendingColumnFocus {
  surface: PdfSurface;
  pageIndex: number;
  /** Left edge of the column and top of the passage, in PDF units. */
  columnLeft: number;
  top: number;
  /**
   * Width of the column and height of the passage, in PDF units, for a jump
   * that centres its target: each axis is centred when the target fits the
   * screen on it, and otherwise starts at `columnLeft` / `anchorRatio`.
   */
  columnWidth?: number;
  height?: number;
  /** The page's own width in PDF units, which the CSS scale is derived from. */
  pageWidth: number;
  /** CSS width the page will be drawn at once the new zoom lands. */
  expectedWidth: number;
  /** Share of the viewport's height the passage should come to rest at. */
  anchorRatio: number;
  /**
   * Only scroll vertically, and smoothly. For a jump that keeps the zoom it
   * found (a desktop citation jump): there is no re-layout to wait for, and the
   * reader's horizontal position is theirs.
   */
  verticalOnly?: boolean;
  /**
   * Height of the passage in PDF units, for a move within a document already
   * on screen: when the passage is wholly in view the scroll is skipped, so a
   * citation of the passage being read doesn't move the page.
   */
  keepIfVisibleHeight?: number;
  /** Flash the passage's outline once the scroll has landed (a move in place). */
  flash?: boolean;
}

function PdfViewerInner({
  docId,
  highlightText,
  highlightPage,
  highlightRequest,
  externalHighlights,
  onHighlightsChange,
  scrollToPage,
  onScrollToPageDone,
  autoReadingMode,
  hideMetaHeader = false,
  floatingReadButton = false,
  readingModeRequest = 0,
  onReadingModeExit,
  doi,
}: PdfViewerProps) {
  // The inline pane and its full-screen overlay deliberately use the same
  // preference. A reader who chooses Light must get Light wherever this PDF
  // is visible, not just after pressing the reading-mode button.
  const [viewTheme, setViewTheme] = useState<PdfReadingTheme>(readPdfReadingTheme);
  useEffect(() => onPdfReadingThemeChange(setViewTheme), []);
  const [referenceCitations, setReferenceCitations] = useState<Citation[] | null>(null);
  const [referenceCard, setReferenceCard] = useState<{ card: ReferenceCardState; target: LinkJump } | null>(null);
  const [linkReturn, setLinkReturn] = useState<LinkReturn | null>(null);
  const referenceCardOpen = referenceCard !== null;
  const [importedReferenceDois, setImportedReferenceDois] = useState<Set<string>>(new Set());
  const pendingCitationLinkRef = useRef<LinkSource | null>(null);
  const referenceCitationsRef = useRef<Citation[] | null>(null);
  const citationRequestRef = useRef<{ docId: string; promise: Promise<Citation[]> } | null>(null);
  const resolvedReferencePreviewRef = useRef(new Map<string, ReferencePreview>());
  const citationResolveAbortRef = useRef<AbortController | null>(null);
  const citationResolutionIdRef = useRef(0);
  const docIdRef = useRef(docId);
  // What the inline viewer opens: the cached blob, or on a cold open the
  // file's URL, which pdf.js streams by Range so page 1 draws before a large
  // paper has finished downloading. `blobUrl` is the whole file once held;
  // the reading overlay opens that, so a streamed paper is not fetched twice.
  const [file, setFile] = useState<string | { url: string } | null>(null);
  const [blobUrl, setBlobUrl] = useState<string | null>(null);
  const streamingRef = useRef(false);
  // Set once a streamed file is whole. Until then the background text pass
  // waits: reading every page would ask for each by Range, ahead of the
  // stream that is already bringing them.
  const [streamComplete, setStreamComplete] = useState(false);
  const autoReadingRef = useRef(autoReadingMode);
  autoReadingRef.current = autoReadingMode;
  // Why the file could not be opened, if it could not: a paper whose file
  // is gone ("missing", a 404) is told apart from a load that failed.
  const [failure, setFailure] = useState<PdfLoadFailure | null>(null);
  const error = failure !== null;
  // Bumped by "Try again" to run the load afresh.
  const [loadAttempt, setLoadAttempt] = useState(0);
  const retryLoad = useCallback(() => setLoadAttempt((n) => n + 1), []);
  const [numPages, setNumPages] = useState<number>(0);
  // The loaded pdf.js document, kept so page text can be extracted without rendering.
  const [pdfProxy, setPdfProxy] = useState<PdfDocument | null>(null);
  const pdfProxyRef = useRef<PdfDocument | null>(null);
  const [highlightMap, setHighlightMap] = useState<Map<number, Set<number>>>(new Map());
  // The quote `highlightMap` was matched for. A new quote reaches the render
  // before its matches do, and a jump must not take the old quote's passage.
  const [highlightMapText, setHighlightMapText] = useState("");
  const [containerWidth, setContainerWidth] = useState<number>(600);
  const [metadata, setMetadata] = useState<DocMetadata | null>(null);
  const [copied, setCopied] = useState(false);

  // Search state
  const [searchVisible, setSearchVisible] = useState(false);
  const [searchQuery, setSearchQuery] = useState("");
  // Page text items: stored in a ref to avoid re-rendering the viewer on every text-content fetch.
  // `pageItemsVersion` is bumped only when content actually changes, so dependent memos still react.
  const pageItemsRef = useRef<Map<number, TextItem[]>>(new Map());
  const [pageItemsVersion, setPageItemsVersion] = useState(0);
  // Per-page cache of cited-chunk matches, keyed by the items array and query it was computed from.
  const chunkMatchCacheRef = useRef<Map<number, { items: TextItem[]; text: string; result: Set<number> }>>(new Map());
  const [hitIdx, setHitIdx] = useState(0);
  const [prevSearchHitsLength, setPrevSearchHitsLength] = useState(0);

  // Reading mode state.
  //
  // A reading page is drawn at `readingBodyWidth * zoom`, so 1.0 is fit-width
  // and 0.5 is the half-column that suits a wide desktop pane. A phone has no
  // width to give away (half of 390px is a 195px page), so a narrow viewport
  // starts fitted. Read once at mount rather than tracked: this is the starting
  // zoom, and re-deriving it on rotation would throw away the reader's choice.
  const [readingMode, setReadingMode] = useState(false);
  const [zoom, setZoom] = useState(DEFAULT_ZOOM);
  // The inline viewer starts at the pane's width. On a phone that fit-width
  // page is the one thing the surface cannot stay at — this is what pinch,
  // double-tap and a jumped-to citation move; on a desktop, a trackpad pinch
  // or Ctrl+wheel moves it.
  const [inlineZoom, setInlineZoom] = useState(1);
  const [readingClosing, setReadingClosing] = useState(false);
  const readingBodyRef = useRef<HTMLDivElement>(null);
  const readingContentRef = useRef<HTMLDivElement>(null);
  const [readingBodyWidth, setReadingBodyWidth] = useState<number>(800);

  const containerRef = useRef<HTMLDivElement>(null);
  // The viewer's own box. The selection toolbar and the annotation card are
  // portaled to the page; they are kept inside this box when they fit, so in
  // a side pane they don't spill over the list beside it.
  const wrapRef = useRef<HTMLDivElement>(null);
  const inlineContentRef = useRef<HTMLDivElement>(null);
  const pageRefs = useRef<Map<number, HTMLDivElement>>(new Map());
  const readingPageRefs = useRef<Map<number, HTMLDivElement>>(new Map());
  const searchInputRef = useRef<HTMLInputElement>(null);
  const lastVisiblePageIndexRef = useRef(0);
  const hasChunkHighlightRef = useRef(false);
  // Page sizes in PDF units, which is the space the text items are positioned
  // in — needed to turn an item's coordinates into a column and a scroll offset.
  const pageDimsRef = useRef<Map<number, { width: number; height: number }>>(new Map());
  const pendingColumnFocusRef = useRef<PendingColumnFocus | null>(null);
  // Bumped with every queued scroll, so one that keeps the current zoom (no
  // re-layout to wait for) still runs.
  const [focusRequest, setFocusRequest] = useState(0);
  // Surfaces that have already been sent to the cited passage, so a later
  // resize (a keyboard opening, a rotation) doesn't drag the reader back to it.
  const citationFocusedRef = useRef<Set<PdfSurface>>(new Set());
  // A citation opens on its passage, not on page one: until the jump has
  // landed, the inline pages stay placeholders (see VirtualPageList's `hold`),
  // so the first pages are not drawn at fit-width only to be redrawn at the
  // jump's zoom before the cited page is.
  const [citationHold, setCitationHold] = useState(() => !!highlightText?.trim());
  const releaseCitationHold = useCallback(() => setCitationHold(false), []);
  // Set once the viewer is sent to a second citation: from then on a citation
  // moves the open document from where the reader is instead of opening it.
  const inPlaceRef = useRef(false);
  const navKeyRef = useRef<string | null>(null);
  // Bumped with every citation request, so a repeated click on the same
  // passage is sent again (and flashes it) even though no prop but the
  // request changed.
  const [citationNav, setCitationNav] = useState(0);
  // Bumped when a move in place lands, to replay the outline's flash.
  const [citationFlash, setCitationFlash] = useState(0);
  // The page the background text pass starts from: the one the viewer opened
  // on. A later citation doesn't restart the pass (it would re-read every
  // page); the pass reaches its page in turn, and the jump waits for that.
  const [textFirstPage] = useState(() => (highlightText?.trim() ? highlightPage : undefined));

  // React-PDF keeps the first onItemClick callback it receives. Keep that
  // callback stable and read changing document state through refs instead.
  docIdRef.current = docId;
  pdfProxyRef.current = pdfProxy;
  referenceCitationsRef.current = referenceCitations;

  // Annotation management: the selection toolbar, the card over saved marks, and CRUD.
  const isPhone = useIsPhone();
  useTextLayerSelection();

  const hl = usePdfHighlights({
    docId,
    externalHighlights,
    onHighlightsChange,
    pageItemsRef,
    containerRef,
    readingBodyRef,
    readingMode,
    bibtexKey: metadata?.bibtex_key,
  });

  // Annotations that arrived inside the PDF file, made in another app.
  const embedded = useEmbeddedAnnotations({
    docId,
    pdf: pdfProxy,
    highlights: hl.userHighlights,
    onImported: hl.addHighlights,
  });

  // Fetch document metadata.
  useEffect(() => {
    if (!docId) return;
    startTransition(() => setMetadata(null));
    fetchDocMetadata<DocMetadata>(docId)
      .then((data) => { if (data) setMetadata(data); })
      .catch(() => {});
  }, [docId]);

  // Only fetch bibliography rows when the reader follows an in-PDF citation.
  useEffect(() => {
    citationResolveAbortRef.current?.abort();
    citationResolveAbortRef.current = null;
    setReferenceCitations(null);
    setReferenceCard(null);
    setLinkReturn(null);
    setImportedReferenceDois(new Set());
    referenceCitationsRef.current = null;
    citationRequestRef.current = null;
    resolvedReferencePreviewRef.current.clear();
    citationResolutionIdRef.current += 1;
  }, [docId]);

  // Measure container width.
  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    if (el.offsetWidth) setContainerWidth(el.offsetWidth);
    const ro = new ResizeObserver((entries) => {
      const width = entries[0]?.contentRect.width;
      if (width) setContainerWidth(width);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // Measure reading body width.
  useEffect(() => {
    if (!readingMode) return;
    const el = readingBodyRef.current;
    if (!el) return;
    if (el.offsetWidth) setReadingBodyWidth(el.offsetWidth);
    const ro = new ResizeObserver((entries) => {
      const width = entries[0]?.contentRect.width;
      if (width) setReadingBodyWidth(width);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [readingMode]);

  // Open directly into reading mode when requested (e.g. double-clicking a library card).
  useEffect(() => {
    if (autoReadingMode) setReadingMode(true);
  }, [autoReadingMode, docId]);
  // Only a bump after mount opens it: the host's counter outlives this viewer
  // (it is re-keyed per citation), and a fresh viewer must not start full-screen.
  const seenReadingRequestRef = useRef(readingModeRequest);
  useEffect(() => {
    if (readingModeRequest === seenReadingRequestRef.current) return;
    seenReadingRequestRef.current = readingModeRequest;
    if (readingModeRequest > 0) setReadingMode(true);
  }, [readingModeRequest]);

  const exitCallbackRef = useRef(onReadingModeExit);
  exitCallbackRef.current = onReadingModeExit;
  const closeReadingMode = useCallback(() => {
    if (!readingMode || readingClosing) return;
    setReadingClosing(true);
    setTimeout(() => {
      setReadingMode(false);
      setReadingClosing(false);
      exitCallbackRef.current?.();
    }, 200);
  }, [readingMode, readingClosing]);
  // On a phone reading mode is a screen of its own: back leaves it rather than
  // the page under it.
  useBackDismiss(isPhone && readingMode ? 1 : 0, closeReadingMode);

  // Desktop pinch / Ctrl+wheel: previewed as a transform and laid out once it
  // settles (see useSmoothPdfZoom). On a phone, usePdfZoomGestures below owns
  // touch pinch instead, and the reading-mode buttons fall back to plain steps.
  const zoomReading = useSmoothPdfZoom({
    enabled: !isPhone && readingMode,
    scrollRef: readingBodyRef,
    contentRef: readingContentRef,
    getZoom: useCallback(() => zoom, [zoom]),
    setZoom,
    minZoom: MIN_READING_ZOOM,
    maxZoom: MAX_READING_ZOOM,
  });

  useSmoothPdfZoom({
    enabled: !isPhone && !readingMode,
    scrollRef: containerRef,
    contentRef: inlineContentRef,
    getZoom: useCallback(() => inlineZoom, [inlineZoom]),
    setZoom: setInlineZoom,
    minZoom: MIN_PHONE_ZOOM,
    maxZoom: MAX_PHONE_ZOOM,
  });

  // Lock body scroll in reading mode.
  useEffect(() => {
    if (!readingMode) return;
    const prev = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => { document.body.style.overflow = prev; };
  }, [readingMode]);

  // Fetch PDF blob via the shared cache — preloaded docs resolve instantly.
  // The cache owns the object URLs (LRU-revoked), so nothing to revoke here.
  useEffect(() => {
    pageItemsRef.current = new Map();
    pageDimsRef.current.clear();
    pendingColumnFocusRef.current = null;
    citationFocusedRef.current.clear();
    // Another paper opens like the first one did, not as a move within this one.
    inPlaceRef.current = false;
    setInlineZoom(1);
    chunkMatchCacheRef.current.clear();
    startTransition(() => { setFailure(null); setFile(null); setBlobUrl(null); setStreamComplete(false); setPdfProxy(null); setNumPages(0); setHighlightMap(new Map()); setPageItemsVersion((v) => v + 1); setHitIdx(0); });
    streamingRef.current = false;
    if (!docId) return;
    // Held or already on its way (a preload): wait for the blob.
    // Opening straight into reading mode also takes the blob, since the
    // overlay draws from it and streaming first would fetch the file twice.
    if (!peekPdfObjectUrl(docId) && !autoReadingRef.current) {
      streamingRef.current = true;
      startTransition(() => setFile(pdfStreamSource(docId)));
      return;
    }
    let cancelled = false;
    getPdfObjectUrl(docId)
      .then((url) => { if (!cancelled) { setFile(url); setBlobUrl(url); } })
      .catch((err) => { console.error("PDF Fetch Error:", err); if (!cancelled) setFailure(isPdfMissing(err) ? "missing" : "failed"); });
    return () => { cancelled = true; };
  }, [docId, loadAttempt]);

  // A streamed open keeps the whole file once pdf.js has it, for the reading
  // overlay and the next open.
  const keepStreamedBytes = useCallback((pdf: PdfDocument) => {
    if (!streamingRef.current) return;
    const forDoc = docIdRef.current;
    // Only once the stream has delivered the whole file: getData() before that
    // asks for every missing chunk by Range at once, downloading most of the
    // file a second time beside the stream. getDownloadInfo() waits without
    // fetching.
    void pdf.getDownloadInfo()
      .then(() => { if (docIdRef.current === forDoc) setStreamComplete(true); return pdf.getData(); })
      .then((bytes) => putPdfBytes(forDoc, bytes))
      .then((url) => { if (docIdRef.current === forDoc) setBlobUrl(url); })
      .catch(() => { /* the overlay falls back to fetching it */ });
  }, []);

  // A streamed open that fails (a 401, a proxy that drops Range) retries the
  // whole file through authFetch, which also raises the session-expired
  // prompt on a 401.
  const handleInlineLoadError = useCallback((err: Error) => {
    // A load react-pdf cancelled itself (it restarts as its inputs settle) is
    // not a failure. Treated as one, it would start a second, whole-file
    // download alongside the stream.
    if (err?.name === "AbortException") return;
    if (streamingRef.current) {
      streamingRef.current = false;
      const forDoc = docIdRef.current;
      getPdfObjectUrl(forDoc)
        .then((url) => { if (docIdRef.current === forDoc) { setFile(url); setBlobUrl(url); } })
        .catch((e) => { console.error("PDF Fetch Error:", e); if (docIdRef.current === forDoc) setFailure(isPdfMissing(e) ? "missing" : "failed"); });
      return;
    }
    console.error("PDF load error:", err);
    setFailure("failed");
  }, []);

  // Reading mode opened over a streaming viewer before the file was whole:
  // the overlay needs the blob, so fetch it rather than wait on the stream.
  useEffect(() => {
    if (!readingMode || blobUrl || !docId) return;
    let cancelled = false;
    getPdfObjectUrl(docId)
      .then((url) => { if (!cancelled) setBlobUrl(url); })
      .catch((err) => { if (!cancelled) setFailure(isPdfMissing(err) ? "missing" : "failed"); });
    return () => { cancelled = true; };
  }, [readingMode, blobUrl, docId, loadAttempt]);

  const registerEmbeddedDocument = embedded.registerDocument;
  const handleDocumentLoad = useCallback((pdf: PdfDocument) => {
    registerEmbeddedDocument(pdf);
    setNumPages(pdf.numPages);
    setPdfProxy(pdf);
    keepStreamedBytes(pdf);
  }, [registerEmbeddedDocument, keepStreamedBytes]);

  const highlightsForExportRef = useRef(hl.userHighlights);
  highlightsForExportRef.current = hl.userHighlights;
  const handleDownloadAnnotated = useCallback(() => {
    void downloadPdfWithAnnotations(docId, highlightsForExportRef.current);
  }, [docId]);

  // Store a page's text items. Returns true when the stored items actually changed,
  // so redundant deliveries (a re-render of the same page, or the background
  // extraction re-reporting a page a canvas already reported) don't churn memos.
  const recordPageItems = useCallback((pageIndex: number, textContent: TextContent): boolean => {
    const textItems = textContent.items.filter((item): item is TextItem => "str" in item);
    const existing = pageItemsRef.current.get(pageIndex);
    let changed = !existing || existing.length !== textItems.length;
    if (!changed && existing) {
      for (let i = 0; i < existing.length; i++) {
        if (existing[i].str !== textItems[i].str) { changed = true; break; }
      }
    }
    if (changed) pageItemsRef.current.set(pageIndex, textItems);
    return changed;
  }, []);

  const handleGetTextSuccess = useCallback((pageIndex: number, textContent: TextContent) => {
    if (recordPageItems(pageIndex, textContent)) setPageItemsVersion((v) => v + 1);
  }, [recordPageItems]);

  // Only the pages near the viewport are rendered, so page text can't come from the
  // canvas path alone — pull it from the pdf.js document for the whole file.
  // A citation jump needs its page's text now; anything else can wait for a
  // streamed file to finish arriving (see streamComplete).
  const textPassReady = !streamingRef.current || streamComplete || !!highlightText?.trim();
  usePdfDocumentText(
    textPassReady ? pdfProxy : null,
    useCallback((pages: ExtractedPageText[]) => {
      let changed = false;
      for (const page of pages) {
        if (!pageDimsRef.current.has(page.pageIndex)) changed = true;
        pageDimsRef.current.set(page.pageIndex, { width: page.pageWidth, height: page.pageHeight });
        if (recordPageItems(page.pageIndex, page.textContent)) changed = true;
      }
      if (changed) setPageItemsVersion((v) => v + 1);
    }, [recordPageItems]),
    // The cited page first: the jump below waits on its text and nothing else.
    textFirstPage,
  );

  const statedPageAspect = useCallback((pageIndex: number) => {
    // Pages of a paper share a size almost without exception, so one that the
    // text pass hasn't reached borrows the first size that is known.
    const dims = pageDimsRef.current.get(pageIndex) ?? pageDimsRef.current.values().next().value;
    return dims && dims.width > 0 ? dims.height / dims.width : undefined;
    // `pageItemsVersion` is what says the sizes above may have arrived.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pageItemsVersion]);

  /**
   * End the hold with no passage to jump to: the quote matched nowhere, or the
   * text is taking too long. The page the source names is still a better place
   * to start than page one. A match that turns up afterwards still gets its jump.
   */
  const openOnCitedPage = useCallback(() => {
    if (!citationFocusedRef.current.has("inline") && !pendingColumnFocusRef.current && highlightPage !== undefined) {
      pageRefs.current.get(highlightPage - 1)?.scrollIntoView({ behavior: "instant", block: "start" });
    }
    setCitationHold(false);
  }, [highlightPage]);

  // Give up holding the pages back once the jump has had its chance.
  useEffect(() => {
    if (!citationHold || !pdfProxy) return;
    const timer = window.setTimeout(openOnCitedPage, CITATION_HOLD_TIMEOUT_MS);
    return () => window.clearTimeout(timer);
  }, [citationHold, pdfProxy, openOnCitedPage]);
  useEffect(() => { if (error || readingMode) releaseCitationHold(); }, [error, readingMode, releaseCitationHold]);

  // A new citation is a new jump: whichever surface is open gets sent to it.
  // After the first, the jump starts from wherever the reader is.
  useEffect(() => {
    const key = citationNavKey(highlightText, highlightPage, highlightRequest);
    if (navKeyRef.current === key) return;
    if (navKeyRef.current !== null) inPlaceRef.current = true;
    navKeyRef.current = key;
    citationFocusedRef.current.clear();
    setCitationNav((n) => n + 1);
  }, [highlightText, highlightPage, highlightRequest]);

  // Closing reading mode arms it again, because re-opening it is how a reader
  // gets back to the quote: the scroll-restore on entry stands aside whenever
  // there is a cited chunk, leaving this the only thing that places the page.
  useEffect(() => { if (!readingMode) citationFocusedRef.current.delete("reading"); }, [readingMode]);

  // Cited-chunk highlight, derived from the extracted text of every page rather than
  // from whichever pages happen to be rendered.
  useEffect(() => {
    const text = highlightText?.trim() ?? "";
    setHighlightMapText(text);
    if (!text) {
      chunkMatchCacheRef.current.clear();
      setHighlightMap((prev) => (prev.size === 0 ? prev : new Map()));
      return;
    }
    const next = new Map<number, Set<number>>();
    for (const pageIdx of [...pageItemsRef.current.keys()].sort((a, b) => a - b)) {
      const items = pageItemsRef.current.get(pageIdx)!;
      const cached = chunkMatchCacheRef.current.get(pageIdx);
      const indices = cached && cached.items === items && cached.text === text
        ? cached.result
        : findMatchingItemIndices(items, text);
      chunkMatchCacheRef.current.set(pageIdx, { items, text, result: indices });
      if (indices.size > 0) next.set(pageIdx, indices);
    }
    setHighlightMap((prev) => (sameHighlightMap(prev, next) ? prev : next));
    // Every page read and the quote on none of them: stop waiting for a jump.
    if (next.size === 0 && citationHold && numPages > 0 && pageItemsRef.current.size >= numPages) openOnCitedPage();
  }, [highlightText, pageItemsVersion, citationHold, numPages, openOnCitedPage]);

  // The cited passage as outlines per page, drawn over the text layer. Needs
  // the page's size, which arrives with the background text pass — the same
  // pass that bumps `pageItemsVersion`, so the outline appears as soon as the
  // geometry does.
  const citedOutlines = useMemo(() => {
    const out = new Map<number, CitedOutline>();
    for (const [pageIdx, indices] of highlightMap) {
      const items = pageItemsRef.current.get(pageIdx);
      const dims = pageDimsRef.current.get(pageIdx);
      if (!items || !dims) continue;
      const outline = citedOutline(items, dims, indices);
      if (outline) out.set(pageIdx, outline);
    }
    return out;
    // `pageItemsVersion` is what says the refs above changed.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [highlightMap, pageItemsVersion]);

  const renderCitedPassage = useCallback((pageIndex: number, rotate: number) => {
    const outline = citedOutlines.get(pageIndex);
    // Re-keyed per flash, so the outline's animation plays again.
    return outline ? <CitedPassageSvg key={citationFlash} outline={outline} rotate={rotate} flash={citationFlash > 0} /> : null;
  }, [citedOutlines, citationFlash]);

  // Scroll to page requested by parent.
  useEffect(() => {
    if (!scrollToPage) return;
    const pageIdx = scrollToPage - 1;
    let attempts = 0;
    const tryScroll = () => {
      const el = readingMode ? readingPageRefs.current.get(pageIdx) : pageRefs.current.get(pageIdx);
      if (el) { el.scrollIntoView({ behavior: "smooth", block: "start" }); onScrollToPageDone?.(); return; }
      if (++attempts < 20) setTimeout(tryScroll, 100); else onScrollToPageDone?.();
    };
    tryScroll();
  }, [scrollToPage, readingMode, onScrollToPageDone]);

  // ── Column zoom (phone) ────────────────────────────────────────────────
  //
  // A page fitted to a phone draws a 9pt body face at about 5.5px. What a
  // reader actually needs across the screen is the column the passage is set
  // in, so these three pieces — the surface's own geometry, the column under a
  // point, and the scroll that follows the zoom — put one there.

  /** The scrolling element and fit-width baseline of one of the two surfaces. */
  const surfaceGeometry = useCallback((surface: PdfSurface) => {
    const root = surface === "reading" ? readingBodyRef.current : containerRef.current;
    if (!root) return null;
    // The measured state value is what feeds the render, so the page will land
    // at exactly `fitWidth * zoom`; clientWidth is only the fallback for the
    // first jump, before the observer has reported.
    const measured = surface === "reading" ? readingBodyWidth : containerWidth;
    const fitWidth = measured || root.clientWidth;
    return { root, fitWidth };
  }, [containerWidth, readingBodyWidth]);

  /**
   * Set a surface's zoom and queue the scroll that lands `columnLeft` (PDF
   * units) against the left edge of the screen with `top` at `anchorRatio` down
   * it. `expectedWidth` is how the scroll knows the pages have been laid out at
   * the new zoom, so it has to be exactly what the render will produce.
   */
  const zoomTo = useCallback((
    surface: PdfSurface,
    nextZoom: number,
    focus: Omit<PendingColumnFocus, "surface" | "expectedWidth">,
  ) => {
    const geometry = surfaceGeometry(surface);
    if (!geometry) return;
    pendingColumnFocusRef.current = {
      ...focus,
      surface,
      expectedWidth: Math.max(100, Math.round(geometry.fitWidth * nextZoom)),
    };
    if (surface === "reading") setZoom(nextZoom); else setInlineZoom(nextZoom);
    setFocusRequest((n) => n + 1);
  }, [surfaceGeometry]);

  /**
   * Zoom the column holding `targetX` (PDF units on `pageIndex`) to the width of
   * the surface, and queue the scroll that brings `targetTop` into view.
   *
   * Returns false when the page's geometry isn't known yet or the text around
   * the target reads as no column at all — the caller then falls back to the
   * plain scroll it would have done.
   */
  const focusColumn = useCallback((
    surface: PdfSurface,
    pageIndex: number,
    targetX: number,
    targetTop: number,
    anchorRatio: number,
  ): boolean => {
    const geometry = surfaceGeometry(surface);
    const dims = pageDimsRef.current.get(pageIndex);
    const items = pageItemsRef.current.get(pageIndex);
    if (!geometry || !dims || !items || items.length === 0) return false;
    const column = detectColumnBounds(spanBoxes(items, dims.height), dims.width, targetX);
    if (!column) return false;
    zoomTo(surface, columnFitZoom({
      columnWidth: column.right - column.left,
      pageWidth: dims.width,
      fitWidth: geometry.fitWidth,
      padding: COLUMN_PADDING_PX,
      maxZoom: MAX_PHONE_ZOOM,
    }), {
      pageIndex,
      columnLeft: column.left,
      top: targetTop,
      pageWidth: dims.width,
      anchorRatio,
    });
    return true;
  }, [surfaceGeometry, zoomTo]);

  /**
   * Run the queued scroll once the pages have actually been laid out at the new
   * width. The page element is a placeholder until its canvas renders, but the
   * placeholder already reserves the right box, so its width is what says
   * whether the zoom has landed.
   */
  useEffect(() => {
    if (!pendingColumnFocusRef.current) return;
    const deadline = performance.now() + FOCUS_LAYOUT_TIMEOUT_MS;
    let frame = requestAnimationFrame(function apply() {
      const focus = pendingColumnFocusRef.current;
      if (!focus) return;
      const root = focus.surface === "reading" ? readingBodyRef.current : containerRef.current;
      const slot = (focus.surface === "reading" ? readingPageRefs : pageRefs).current.get(focus.pageIndex);
      const box = slot?.querySelector<HTMLElement>(".react-pdf__Page, .pdf-page-placeholder") ?? null;
      const rect = box?.getBoundingClientRect();
      const timedOut = performance.now() > deadline;
      // The scroll below is worked out from the page's drawn width, so it is
      // right at whatever width the page has: waiting for the expected one only
      // avoids scrolling against a layout that is about to change. Past the
      // deadline, scroll against the layout there is rather than not at all.
      if (root && rect && rect.width > 0 && (timedOut || Math.abs(rect.width - focus.expectedWidth) <= 2)) {
        const scale = rect.width / focus.pageWidth;
        const rootRect = root.getBoundingClientRect();
        // Both offsets are deltas against the element's current position, so
        // they hold wherever the surface happens to be scrolled to. `instant`
        // is explicit because reading mode's body scrolls smoothly by default,
        // and an animation that starts before the pages have finished laying
        // out at the new zoom gets cancelled halfway.
        const targetHeight = (focus.height ?? 0) * scale;
        const above = focus.height !== undefined && targetHeight <= root.clientHeight * CENTERED_PASSAGE_MAX_RATIO
          ? (root.clientHeight - targetHeight) / 2
          : root.clientHeight * focus.anchorRatio;
        const passageTop = rect.top + focus.top * scale - rootRect.top;
        const top = Math.max(0, root.scrollTop + passageTop - above);
        const targetWidth = (focus.columnWidth ?? 0) * scale;
        const beside = focus.columnWidth !== undefined && targetWidth <= root.clientWidth
          ? (root.clientWidth - targetWidth) / 2
          : COLUMN_PADDING_PX / 2;
        const alreadyInView = focus.keepIfVisibleHeight !== undefined
          && bandInView(passageTop, passageTop + focus.keepIfVisibleHeight * scale, root.clientHeight);
        if (alreadyInView) { /* the passage is on screen: leave the page where it is */ }
        else if (focus.verticalOnly) root.scrollTo({ top, behavior: citationScrollBehavior() });
        else root.scrollTo({
          left: Math.max(0, root.scrollLeft + rect.left + focus.columnLeft * scale - rootRect.left - beside),
          top,
          behavior: "instant",
        });
        pendingColumnFocusRef.current = null;
        if (focus.flash) setCitationFlash((n) => n + 1);
        if (focus.surface === "inline") releaseCitationHold();
        return;
      }
      if (!timedOut) frame = requestAnimationFrame(apply);
      else {
        pendingColumnFocusRef.current = null;
        if (focus.surface === "inline") releaseCitationHold();
      }
    });
    return () => cancelAnimationFrame(frame);
  }, [inlineZoom, zoom, readingMode, numPages, pageItemsVersion, focusRequest, containerWidth, readingBodyWidth, releaseCitationHold]);

  /**
   * Send a surface to the cited passage — at column zoom on a phone. Runs once
   * per surface per citation: a later resize must not drag a reader who has
   * since scrolled away back to the quote.
   */
  const scrollToCitedChunk = useCallback((surface: PdfSurface): void => {
    if (highlightMap.size === 0 || citationFocusedRef.current.has(surface)) return;
    // Matches still being worked out for a quote that has just changed.
    if (highlightMapText !== (highlightText?.trim() ?? "")) return;
    // The source names the page the passage is on. Until that page's text is
    // in, a match elsewhere may only be one of the quote's sentences turning up
    // on another page, so wait for it; once it is in, prefer its match.
    const citedIndex = highlightPage !== undefined ? highlightPage - 1 : -1;
    let pageIndex: number;
    if (highlightMap.has(citedIndex)) {
      pageIndex = citedIndex;
    } else if (citedIndex >= 0 && citedIndex < numPages && !pageItemsRef.current.has(citedIndex)) {
      return;
    } else {
      [pageIndex] = highlightMap.keys();
    }
    const items = pageItemsRef.current.get(pageIndex);
    const dims = pageDimsRef.current.get(pageIndex);
    // The page's size comes from the background text pass, which may not have
    // reached this page yet even though its canvas has reported its text.
    // Waiting for it costs a beat; jumping without it lands on the page's top,
    // which on a phone leaves the passage below the fold.
    if (!items || !dims) return;
    const geometry = surfaceGeometry(surface);
    if (!geometry) return;
    citationFocusedRef.current.add(surface);
    const boxes = spanBoxes(items, dims.height);
    const passage = boundsOfItems(boxes, highlightMap.get(pageIndex) ?? []);
    if (!passage) {
      (surface === "reading" ? readingPageRefs : pageRefs).current.get(pageIndex)?.scrollIntoView({ behavior: citationScrollBehavior(), block: "start" });
      releaseCitationHold();
      return;
    }
    const inPlace = inPlaceRef.current;
    const focus = { pageIndex, top: passage.top, pageWidth: dims.width, anchorRatio: CITATION_ANCHOR_RATIO, flash: inPlace };
    if (isPhone) {
      // A fitted page is unreadable on a phone: zoom the passage's column to
      // the width of the screen.
      const target = passageZoomTarget({
        boxes,
        passage,
        pageWidth: dims.width,
        fitWidth: geometry.fitWidth,
        padding: COLUMN_PADDING_PX,
        maxZoom: MAX_PHONE_ZOOM,
      });
      // Centred on the screen: down it always (a passage taller than the
      // screen starts near the top instead), across it when the band is
      // narrower than the screen even at this zoom.
      zoomTo(surface, target.zoom, { ...focus, columnLeft: target.left, columnWidth: target.width, height: passage.bottom - passage.top });
      return;
    }
    // Keep the reader's zoom and bring the passage itself into view, not just
    // its page: on a short pane a passage low on the page would be off-screen.
    // A move in place leaves a passage that is already on screen where it is.
    zoomTo(surface, surface === "reading" ? zoom : inlineZoom, {
      ...focus,
      columnLeft: 0,
      verticalOnly: true,
      keepIfVisibleHeight: inPlace ? passage.bottom - passage.top : undefined,
    });
    // `pageItemsVersion` is what says the page geometry above may have arrived;
    // `citationNav` re-sends a repeated click on the same passage.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [highlightMap, highlightMapText, highlightText, highlightPage, numPages, isPhone, zoomTo, surfaceGeometry, zoom, inlineZoom, pageItemsVersion, releaseCitationHold, citationNav]);

  // A move in place whose quote is on no page (or that has none) can still go
  // to the page the source names, unless that page is the one being read.
  useEffect(() => {
    if (!inPlaceRef.current || readingMode || numPages === 0 || highlightPage === undefined) return;
    if (citationFocusedRef.current.has("inline")) return;
    const text = highlightText?.trim() ?? "";
    if (text && (highlightMapText !== text || highlightMap.size > 0 || pageItemsRef.current.size < numPages)) return;
    const root = containerRef.current;
    const el = pageRefs.current.get(highlightPage - 1);
    if (!root || !el) return;
    citationFocusedRef.current.add("inline");
    const rootTop = root.getBoundingClientRect().top;
    const rect = el.getBoundingClientRect();
    if (!pageInView(rect.top - rootTop, rect.bottom - rootTop, root.clientHeight)) {
      root.scrollTo({ top: Math.max(0, root.scrollTop + rect.top - rootTop), behavior: citationScrollBehavior() });
    }
    // `pageItemsVersion` says more pages' text has been read.
  }, [highlightText, highlightPage, highlightMap, highlightMapText, numPages, readingMode, pageItemsVersion, citationNav]);

  // Scroll to chunk-highlight match.
  useEffect(() => {
    if (readingMode) return;
    scrollToCitedChunk("inline");
  }, [scrollToCitedChunk, readingMode]);

  useEffect(() => {
    if (!readingMode) return;
    scrollToCitedChunk("reading");
  }, [scrollToCitedChunk, readingMode]);

  useEffect(() => { hasChunkHighlightRef.current = highlightMap.size > 0; }, [highlightMap]);

  // Track topmost visible page.
  useEffect(() => {
    if (readingMode || numPages === 0) return;
    const container = containerRef.current;
    if (!container) return;
    const visiblePages = new Set<number>();
    const observer = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        const pageIdx = parseInt((entry.target as HTMLElement).dataset.pvPageIdx ?? "-1", 10);
        if (pageIdx < 0) continue;
        if (entry.isIntersecting) visiblePages.add(pageIdx); else visiblePages.delete(pageIdx);
      }
      if (visiblePages.size > 0) lastVisiblePageIndexRef.current = Math.min(...visiblePages);
    }, { root: container, threshold: 0 });
    for (const [pageIdx, el] of pageRefs.current) { el.dataset.pvPageIdx = String(pageIdx); observer.observe(el); }
    return () => observer.disconnect();
  }, [readingMode, numPages]);

  // Restore scroll on reading mode entry.
  useEffect(() => {
    if (!readingMode || hasChunkHighlightRef.current) return;
    const pageIdx = lastVisiblePageIndexRef.current;
    if (pageIdx === 0) return;
    let attempts = 0;
    const tryScroll = () => {
      const el = readingPageRefs.current.get(pageIdx);
      if (el) { el.scrollIntoView({ behavior: "instant", block: "start" }); return; }
      if (++attempts < 20) setTimeout(tryScroll, 100);
    };
    tryScroll();
  }, [readingMode]);

  const searchHits = useMemo(() => {
    if (!searchQuery.trim()) return [];
    const hits: Array<{ pageIdx: number; items: Set<number> }> = [];
    for (const [pageIdx, items] of [...pageItemsRef.current.entries()].sort((a, b) => a[0] - b[0])) {
      const matched = findSearchItemIndices(items, searchQuery);
      if (matched.size > 0) hits.push({ pageIdx, items: matched });
    }
    return hits;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [searchQuery, pageItemsVersion]);

  // User highlight map. Cache key is (pageIdx, selected_text) so zoom/resize re-fetches
  // (which leave content identical) don't force re-matching every saved highlight.
  const hlCacheRef = useRef<Map<string, { pageIdx: number; selectedText: string; result: ItemRanges }>>(new Map());
  // Per-page Map identity is preserved when the page's render-relevant content (id, color,
  // style, user_id, character ranges) is unchanged — so a highlight added/deleted on one page doesn't
  // bust the renderer cache for every other page and make all highlights blink.
  const prevPageMapRef = useRef<Map<number, Map<string, ItemRanges>>>(new Map());
  const prevPageSigRef = useRef<Map<number, string>>(new Map());
  const userHighlightMap = useMemo(() => {
    const map = new Map<number, Map<string, ItemRanges>>();
    const newCache = new Map<string, { pageIdx: number; selectedText: string; result: ItemRanges }>();
    const newSigs = new Map<number, string>();
    const byPage = new Map<number, typeof hl.userHighlights>();
    for (const h of hl.userHighlights) {
      const pi = h.page_number - 1;
      let bucket = byPage.get(pi);
      if (!bucket) { bucket = []; byPage.set(pi, bucket); }
      bucket.push(h);
    }
    for (const [pageIdx, hs] of byPage) {
      const items = pageItemsRef.current.get(pageIdx);
      if (!items) continue;
      const sorted = [...hs].sort((a, b) => a.id.localeCompare(b.id));
      const inner = new Map<string, ItemRanges>();
      const sigParts: string[] = [];
      for (const h of sorted) {
        const cached = hlCacheRef.current.get(h.id);
        const ranges = (cached && cached.pageIdx === pageIdx && cached.selectedText === h.selected_text)
          ? cached.result
          : findMatchingItemRanges(items, h.selected_text, { contextBefore: h.context_before, contextAfter: h.context_after });
        newCache.set(h.id, { pageIdx, selectedText: h.selected_text, result: ranges });
        if (ranges.size === 0) continue;
        inner.set(h.id, ranges);
        const rangeList = [...ranges].sort((a, b) => a[0] - b[0]).map(([idx, [from, to]]) => `${idx}:${from}-${to}`);
        sigParts.push(`${h.id}|${h.color}|${h.style}|${h.user_id ?? ""}|${h.note?.trim() ? "n" : ""}|${rangeList.join(",")}`);
      }
      if (inner.size === 0) continue;
      const sig = sigParts.join(";");
      const prevSig = prevPageSigRef.current.get(pageIdx);
      const prevInner = prevPageMapRef.current.get(pageIdx);
      map.set(pageIdx, prevSig === sig && prevInner ? prevInner : inner);
      newSigs.set(pageIdx, sig);
    }
    hlCacheRef.current = newCache;
    prevPageMapRef.current = map;
    prevPageSigRef.current = newSigs;
    return map;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hl.userHighlights, pageItemsVersion]);

  const readingPageWidth = useMemo(() => Math.max(100, Math.round(readingBodyWidth * zoom)), [readingBodyWidth, zoom]);
  const inlinePageWidth = useMemo(
    () => Math.max(100, Math.round(containerWidth * inlineZoom)),
    [containerWidth, inlineZoom],
  );

  /**
   * Zoom to the column under a double-tap, or back out to the whole page when
   * one is already filling the screen. The tapped point keeps its place on
   * screen, so the gesture reads as moving closer rather than jumping.
   */
  const handleDoubleTap = useCallback((surface: PdfSurface, point: { clientX: number; clientY: number }) => {
    const geometry = surfaceGeometry(surface);
    if (!geometry) return;
    const currentZoom = surface === "reading" ? zoom : inlineZoom;
    const anchorRatio = Math.min(0.9, Math.max(0.05,
      (point.clientY - geometry.root.getBoundingClientRect().top) / (geometry.root.clientHeight || 1)));
    const slot = document.elementFromPoint(point.clientX, point.clientY)?.closest<HTMLElement>(".pdf-page-slot");
    const pageIndex = Number(slot?.dataset.vpIdx ?? "-1");
    const box = slot?.querySelector<HTMLElement>(".react-pdf__Page, .pdf-page-placeholder");
    const dims = Number.isInteger(pageIndex) && pageIndex >= 0 ? pageDimsRef.current.get(pageIndex) : undefined;
    if (!box || !dims) return;
    const rect = box.getBoundingClientRect();
    const targetTop = ((point.clientY - rect.top) / (rect.height || 1)) * dims.height;
    if (currentZoom > MIN_PHONE_ZOOM + FIT_EPSILON) {
      // Back to the whole page, keeping the tapped line where it was.
      zoomTo(surface, MIN_PHONE_ZOOM, {
        pageIndex,
        columnLeft: 0,
        top: targetTop,
        pageWidth: dims.width,
        anchorRatio,
      });
      return;
    }
    const targetX = ((point.clientX - rect.left) / (rect.width || 1)) * dims.width;
    if (focusColumn(surface, pageIndex, targetX, targetTop, anchorRatio)) return;
    // No column to be had: a scanned page carries no text at all, and a page the
    // background extraction hasn't reached yet carries none *yet*. Either way a
    // double-tap is a request to get closer, so move in on the tapped point
    // rather than leaving the gesture inert.
    zoomTo(surface, DOUBLE_TAP_FALLBACK_ZOOM, {
      pageIndex,
      columnLeft: Math.max(0, targetX - dims.width / (2 * DOUBLE_TAP_FALLBACK_ZOOM)),
      top: targetTop,
      pageWidth: dims.width,
      anchorRatio,
    });
  }, [surfaceGeometry, focusColumn, zoomTo, zoom, inlineZoom]);

  usePdfZoomGestures({
    enabled: isPhone && !readingMode,
    scrollRef: containerRef,
    getZoom: useCallback(() => inlineZoom, [inlineZoom]),
    setZoom: setInlineZoom,
    minZoom: MIN_PHONE_ZOOM,
    maxZoom: MAX_PHONE_ZOOM,
    onDoubleTap: useCallback((point: { clientX: number; clientY: number }) => handleDoubleTap("inline", point), [handleDoubleTap]),
  });

  usePdfZoomGestures({
    enabled: isPhone && readingMode,
    scrollRef: readingBodyRef,
    getZoom: useCallback(() => zoom, [zoom]),
    setZoom,
    minZoom: MIN_PHONE_ZOOM,
    maxZoom: MAX_PHONE_ZOOM,
    onDoubleTap: useCallback((point: { clientX: number; clientY: number }) => handleDoubleTap("reading", point), [handleDoubleTap]),
  });

  if (prevSearchHitsLength !== searchHits.length) { setPrevSearchHitsLength(searchHits.length); setHitIdx(0); }

  // Scroll to active search hit.
  useEffect(() => {
    if (readingMode || searchHits.length === 0) return;
    const hit = searchHits[hitIdx];
    if (hit) pageRefs.current.get(hit.pageIdx)?.scrollIntoView({ behavior: "smooth", block: "start" });
  }, [hitIdx, searchHits, readingMode]);

  useEffect(() => {
    if (!readingMode || searchHits.length === 0) return;
    const hit = searchHits[hitIdx];
    if (hit) readingPageRefs.current.get(hit.pageIdx)?.scrollIntoView({ behavior: "smooth", block: "start" });
  }, [hitIdx, searchHits, readingMode]);

  // Sorted (page, then created_at) view of own highlights — used for j/k navigation.
  const navHighlights = useMemo(() => {
    const own = hl.userHighlights.filter((h) => {
      const me = getCachedUserEmail();
      return !me || h.user_id === me || !h.user_id;
    });
    return [...own].sort((a, b) => a.page_number - b.page_number || a.created_at.localeCompare(b.created_at));
  }, [hl.userHighlights]);
  const navIdxRef = useRef(-1);

  /** Scroll to a saved highlight and briefly flash its mark(s). */
  const focusHighlight = useCallback((hlId: string, pageNumber: number) => {
    const refs = readingMode ? readingPageRefs.current : pageRefs.current;
    refs.get(pageNumber - 1)?.scrollIntoView({ behavior: "smooth", block: "start" });
    // Flash: poll for the marks, because the target page may still be scrolling
    // into view, rendering its canvas and painting its text layer.
    let attempts = 0;
    const tryFlash = () => {
      const root = readingMode ? readingBodyRef.current : containerRef.current;
      const marks = root?.querySelectorAll<HTMLElement>(`mark[data-hl-id="${CSS.escape(hlId)}"]`);
      if (!marks || marks.length === 0) {
        if (++attempts < 10) window.setTimeout(tryFlash, 200);
        return;
      }
      marks.forEach((m) => m.classList.add("user-hl--flash"));
      window.setTimeout(() => marks.forEach((m) => m.classList.remove("user-hl--flash")), 900);
    };
    window.setTimeout(tryFlash, 350);
  }, [readingMode]);

  // Keyboard shortcuts.
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      const isTextInput = (() => {
        const t = e.target as HTMLElement | null;
        if (!t) return false;
        const tag = t.tagName;
        return tag === "INPUT" || tag === "TEXTAREA" || t.isContentEditable;
      })();

      if ((e.ctrlKey || e.metaKey) && e.key === "f") { e.preventDefault(); setSearchVisible(true); setTimeout(() => searchInputRef.current?.focus(), 50); }
      if (e.key === "Escape") {
        // An open annotation surface owns Escape; the hook closes it.
        if (hl.hasOpenSurface) { /* handled by usePdfHighlights */ }
        else if (searchVisible) { setSearchVisible(false); setSearchQuery(""); }
        else if (readingMode) closeReadingMode();
      }
      if (readingMode && (e.ctrlKey || e.metaKey)) {
        if (e.key === "=") { e.preventDefault(); zoomReading((z) => z + 0.1); }
        else if (e.key === "-") { e.preventDefault(); zoomReading((z) => z - 0.1); }
        else if (e.key === "0") { e.preventDefault(); zoomReading(0.5); }
      }

      // Cmd/Ctrl+H — annotate instantly in the last-used color and style.
      if ((e.ctrlKey || e.metaKey) && (e.key === "h" || e.key === "H") && !isTextInput) {
        const sel = window.getSelection();
        if (sel && !sel.isCollapsed && sel.rangeCount > 0) {
          e.preventDefault();
          hl.quickAnnotateSelection();
        }
      }

      // j/k highlight navigation (when not editing text and no modifier).
      if ((e.key === "j" || e.key === "k") && !isTextInput && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey) {
        if (navHighlights.length === 0) return;
        e.preventDefault();
        const dir = e.key === "j" ? 1 : -1;
        const next = (navIdxRef.current + dir + navHighlights.length) % navHighlights.length;
        navIdxRef.current = next < 0 ? navHighlights.length - 1 : next;
        const target = navHighlights[navIdxRef.current];
        if (target) focusHighlight(target.id, target.page_number);
      }
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [searchVisible, readingMode, closeReadingMode, hl, navHighlights, focusHighlight, zoomReading]);

  // Escape in reading mode closes only the reader. The detail pane and the
  // library page also listen for Escape on the document, so this claims the
  // key in the capture phase, before they see it (and before React re-renders
  // away the reader, which would let a later listener think it was already gone).
  useEffect(() => {
    if (!readingMode) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (hl.hasOpenSurface || (e.target instanceof Element && e.target.closest(".anno-toolbar, .anno-card"))) return;
      e.stopPropagation();
      e.preventDefault();
      // This runs before the reference card's own listener (window capture
      // precedes document capture), so close the card here, not the reader.
      if (referenceCardOpen) setReferenceCard(null);
      else if (searchVisible) { setSearchVisible(false); setSearchQuery(""); }
      else closeReadingMode();
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [readingMode, hl.hasOpenSurface, searchVisible, closeReadingMode, referenceCardOpen]);

  function handleCopyBibtexKey() {
    if (!metadata?.bibtex_key) return;
    navigator.clipboard.writeText(metadata.bibtex_key).then(() => { setCopied(true); setTimeout(() => setCopied(false), 2000); });
  }

  function handleSearchKeyDown(e: React.KeyboardEvent<HTMLInputElement>) {
    if (e.key === "Enter") { e.preventDefault(); if (searchHits.length === 0) return; if (e.shiftKey) setHitIdx((i) => (i - 1 + searchHits.length) % searchHits.length); else setHitIdx((i) => (i + 1) % searchHits.length); }
    if (e.key === "Escape") { setSearchVisible(false); setSearchQuery(""); }
  }

  // Per-page renderer cache. The page text layer is re-emitted only when the renderer
  // *reference* changes, so we keep references stable per page when nothing affecting that
  // specific page has changed. Tooltip note keystrokes don't appear in the fingerprint
  // (note doesn't affect rendering), so typing in the note panel doesn't repaint pages.
  const rendererCacheRef = useRef<Map<number, { inputs: unknown[]; fn: ReturnType<typeof makePageRenderer> }>>(new Map());
  const currentUserId = getCachedUserEmail();
  function buildPageRenderer(i: number) {
    const pageHighlight = highlightMap.get(i);
    const pageSearchItems = searchHits.find((h) => h.pageIdx === i)?.items;
    const activeSearchHit = searchHits[hitIdx];
    const isActiveSearchPage = activeSearchHit?.pageIdx === i;
    const pageUserHighlights = userHighlightMap.get(i);
    const draft = hl.draft;
    const draftOnPage = draft && draft.pageNumber - 1 === i;
    const draftColor = draftOnPage ? draft.color : null;
    const draftStyle = draftOnPage ? draft.style : null;
    const draftPending = draftOnPage ? draft.pendingItems : null;
    const draftText = draftOnPage ? draft.selectedText : null;
    const pinnedId = hl.card?.mode === "pinned" ? hl.card.stack[hl.card.stackIndex] : null;
    // Page-scoped: a global value here would bust every page's renderer cache on
    // every pin, and react-pdf re-emitting each text layer makes the whole
    // document's annotations blink.
    const activeHighlightId = pinnedId && pageUserHighlights?.has(pinnedId) ? pinnedId : null;

    // `pageUserHighlights` identity is preserved across unrelated changes (see userHighlightMap
    // memo), so it's the only user-highlight signal we need here. Including the full
    // `hl.userHighlights` array would bust the cache for every page on any add/delete and
    // cause all highlights to visually blink while react-pdf re-emits the text layer.
    const inputs: unknown[] = [
      pageHighlight,
      pageSearchItems,
      isActiveSearchPage,
      isActiveSearchPage ? hitIdx : null,
      searchQuery,
      pageUserHighlights,
      draftColor,
      draftStyle,
      draftPending,
      draftText,
      currentUserId,
      activeHighlightId,
    ];
    const cached = rendererCacheRef.current.get(i);
    if (cached && cached.inputs.length === inputs.length && cached.inputs.every((v, idx) => v === inputs[idx])) {
      return cached.fn;
    }
    const fn = makePageRenderer({ pageIndex: i, highlightMap, searchHits, hitIdx, searchQuery, userHighlightMap, userHighlights: hl.userHighlights, draft: hl.draft, currentUserId, activeHighlightId });
    rendererCacheRef.current.set(i, { inputs, fn });
    return fn;
  }

  const handleSearchPrev = useCallback(() => setHitIdx((i) => (i - 1 + searchHits.length) % searchHits.length), [searchHits.length]);
  const handleSearchNext = useCallback(() => setHitIdx((i) => (i + 1) % searchHits.length), [searchHits.length]);
  const handleSearchClose = useCallback(() => { setSearchVisible(false); setSearchQuery(""); }, []);

  const recordCitationLink = useCallback((event: PointerEvent) => {
    const target = event.target;
    if (!(target instanceof Element)) return;
    // Internal links are drawn as href="#"; external ones keep their URL and
    // open the browser's way, untouched.
    const link = target.closest<HTMLAnchorElement>(".annotationLayer a[href^='#']");
    if (!link) return;
    const surface = readingBodyRef.current?.contains(link) ? "reading" : "inline";
    pendingCitationLinkRef.current = readLinkSource(link, surface);
  }, []);

  /** Scroll a surface to an internal destination: the exact spot on the page, not just its top. */
  const jumpToDestination = useCallback(async (jump: LinkJump, remember: boolean) => {
    const root = jump.surface === "reading" ? readingBodyRef.current : containerRef.current;
    const slot = (jump.surface === "reading" ? readingPageRefs : pageRefs).current.get(jump.pageNumber - 1);
    if (!root || !slot) return;
    const box = slot.querySelector<HTMLElement>(".react-pdf__Page, .pdf-page-placeholder") ?? slot;
    let offset = 0;
    const point = destinationPoint(jump.dest);
    const pdf = pdfProxyRef.current;
    if (pdf && point.y !== null) {
      try {
        const page = await pdf.getPage(jump.pageNumber);
        const [x0, , x1, y1] = page.view;
        const scale = box.getBoundingClientRect().width / Math.max(1, x1 - x0);
        offset = Math.max(0, (y1 - point.y) * scale);
      } catch { /* the top of the page is still the right page */ }
    }
    if (remember) setLinkReturn({ surface: jump.surface, top: root.scrollTop, left: root.scrollLeft });
    const rootRect = root.getBoundingClientRect();
    const rect = box.getBoundingClientRect();
    root.scrollTo({ top: Math.max(0, root.scrollTop + rect.top - rootRect.top + offset - 32), behavior: "smooth" });
  }, []);

  const returnFromLink = useCallback(() => {
    setLinkReturn((previous) => {
      if (!previous) return null;
      const root = previous.surface === "reading" ? readingBodyRef.current : containerRef.current;
      root?.scrollTo({ top: previous.top, left: previous.left, behavior: "smooth" });
      return null;
    });
  }, []);

  // A return point belongs to the surface it was left on.
  useEffect(() => { setLinkReturn(null); }, [readingMode]);

  /** The document's parsed bibliography, fetched once and shared by every click. */
  const loadReferenceCitations = useCallback((activeDocId: string): Promise<Citation[]> => {
    const cached = referenceCitationsRef.current;
    if (cached) return Promise.resolve(cached);
    if (citationRequestRef.current?.docId === activeDocId) return citationRequestRef.current.promise;
    const promise = authFetch(`/api/user/documents/${activeDocId}/citations`, { credentials: "include" })
      .then(async (response) => {
        if (!response.ok) throw new Error(`Citation lookup failed: ${response.status}`);
        const data = await response.json();
        return Array.isArray(data) ? data as Citation[] : [];
      })
      .then((rows) => {
        // Keep this cache even if the reader clicked another reference while
        // it was loading: it belongs to the document, not that interaction.
        if (docIdRef.current === activeDocId) {
          referenceCitationsRef.current = rows;
          setReferenceCitations(rows);
        }
        return rows;
      });
    citationRequestRef.current = { docId: activeDocId, promise };
    // A failed read remains retryable on the next click instead of becoming
    // a cached empty bibliography.
    void promise.catch(() => {
      if (citationRequestRef.current?.promise === promise) citationRequestRef.current = null;
    });
    return promise;
  }, []);

  const handleInternalPdfLink = useCallback(async ({ pageNumber, dest }: PdfItemClick) => {
    // React-PDF's supported internal-link override receives the true PDF
    // destination, even though its DOM anchor is deliberately rendered as '#'.
    // Every internal link comes through here, so anything that is not a
    // citation (a figure, a section, an equation, a footnote) must still go
    // where it points.
    const source = pendingCitationLinkRef.current;
    pendingCitationLinkRef.current = null;
    const jump: LinkJump = { surface: source?.surface ?? (readingBodyRef.current ? "reading" : "inline"), pageNumber, dest };
    const anchor = source?.rect ?? { left: window.innerWidth / 2, top: 96, width: 1, height: 1 };
    const marker = source && /^\[?\s*\d{1,3}/.test(source.text) ? source.number : null;
    const resolutionId = ++citationResolutionIdRef.current;
    const activeDocId = docIdRef.current;
    const stale = () => docIdRef.current !== activeDocId || citationResolutionIdRef.current !== resolutionId;
    // Only one uncached reference can be resolving at a time. The identity
    // fallback can involve an LLM and two metadata sources; letting a card the
    // reader has already moved past finish wastes the per-user budget.
    citationResolveAbortRef.current?.abort();
    citationResolveAbortRef.current = null;
    setReferenceCard(null);

    const pdf = pdfProxyRef.current;
    if (!pdf) { void jumpToDestination(jump, true); return; }
    const show = (card: ReferenceCardState) => setReferenceCard({ card, target: jump });

    const destName = await linkDestinationName(pdf, source?.pageNumber ?? null, source?.annotationId ?? null);
    if (stale()) return;
    // Open the card on the click when the link plainly is a citation; the
    // page scan that settles the rest takes a moment on a long paper.
    if (classifyDestinationName(destName) === "reference" || classifySourceText(source?.text ?? "") === "reference") {
      show({ status: "loading", anchor, marker });
    }

    const target = await resolveInternalLink(pdf, {
      pageNumber,
      dest,
      destName,
      sourcePageNumber: source?.pageNumber ?? null,
      sourceText: source?.text ?? "",
      citationNumber: source?.number ?? null,
    });
    if (stale()) return;
    if (target.kind === "navigate") {
      setReferenceCard(null);
      void jumpToDestination(jump, true);
      return;
    }
    const rawReference = target.rawReference;
    if (!rawReference) {
      show({ status: "unavailable", anchor, marker, message: "This reference couldn't be read from the PDF." });
      return;
    }
    show({ status: "loading", anchor, marker, rawReference });

    // The citation-table round trip is shared across clicks.
    const citationsPromise = loadReferenceCitations(activeDocId);

    // A DOI printed in the bibliography is already a stable identity: OpenAlex
    // enriches the card from it, so it never waits on the citation table or
    // spends the identity fallback. The table still supplies an in-library
    // match when it has one.
    if (extractReferenceDoi(rawReference)) {
      show({ status: "ready", anchor, marker, rawReference, reference: previewFromRawReference(rawReference) });
      void citationsPromise.then((rows) => {
        if (stale()) return;
        const matched = citationForReferenceText(rawReference, rows);
        if (matched?.reference_doi) show({ status: "ready", anchor, marker, rawReference, reference: previewFromCitation(matched) });
      }, () => {});
      return;
    }

    const citations = await citationsPromise.catch(() => []);
    if (stale()) return;
    const citation = citationForReferenceText(rawReference, citations);
    let reference = citation?.reference_doi ? previewFromCitation(citation) : null;
    if (!reference) {
      const cacheKey = rawReference.toLowerCase().replace(/\s+/g, " ").trim();
      reference = resolvedReferencePreviewRef.current.get(cacheKey) ?? null;
      if (!reference) {
        const controller = new AbortController();
        citationResolveAbortRef.current = controller;
        try {
          const response = await authFetch(`/api/user/documents/${activeDocId}/resolve-reference`, {
            method: "POST",
            credentials: "include",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ raw_reference: rawReference }),
            signal: controller.signal,
          });
          if (!response.ok) throw new Error(`Reference resolution failed: ${response.status}`);
          const data = await response.json() as ResolvedReferencePreviewResponse;
          if (stale()) return;
          reference = previewFromResolvedReference(rawReference, data);
          resolvedReferencePreviewRef.current.set(cacheKey, reference);
        } catch {
          if (controller.signal.aborted) return;
          // The card can still give the reader the exact bibliography entry
          // if the optional LLM/metadata fallback is unavailable.
          reference = citation ? previewFromCitation(citation) : previewFromRawReference(rawReference);
        } finally {
          if (citationResolveAbortRef.current === controller) citationResolveAbortRef.current = null;
        }
      }
    }
    if (stale()) return;
    show({ status: "ready", anchor, marker, rawReference, reference });
  }, [jumpToDestination, loadReferenceCitations]);

  // Remember the source marker but let React-PDF handle the click through its
  // LinkService; Document.onItemClick below is the supported override point.
  useEffect(() => {
    const targets = [containerRef.current, readingBodyRef.current].filter((el): el is HTMLDivElement => !!el);
    for (const target of targets) target.addEventListener("pointerdown", recordCitationLink, true);
    return () => { for (const target of targets) target.removeEventListener("pointerdown", recordCitationLink, true); };
  }, [recordCitationLink, readingMode]);

  const zoomStep = useCallback((delta: number) => {
    setInlineZoom((z) => Math.round(Math.min(MAX_PHONE_ZOOM, Math.max(MIN_PHONE_ZOOM, z + delta)) * 100) / 100);
  }, []);

  return (
    <div ref={wrapRef} className={`pdf-viewer-wrap pdf-viewer-wrap--theme-${viewTheme}${isPhone && inlineZoom > 1.01 ? " pdf-viewer-wrap--zoomed" : ""}`}>
      {!hideMetaHeader && <MetadataHeader metadata={metadata} copied={copied} onCopyBibtexKey={handleCopyBibtexKey} onEnterReadingMode={() => setReadingMode(true)} />}
      {hideMetaHeader && floatingReadButton && !readingMode && (
        <button
          type="button"
          className="pdf-float-read-btn"
          onClick={() => setReadingMode(true)}
          title="Reading mode (full screen)"
          aria-label="Enter reading mode"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <polyline points="15 3 21 3 21 9" />
            <polyline points="9 21 3 21 3 15" />
            <line x1="21" y1="3" x2="14" y2="10" />
            <line x1="3" y1="21" x2="10" y2="14" />
          </svg>
        </button>
      )}
      <SearchBar visible={searchVisible} query={searchQuery} hitIdx={hitIdx} totalHits={searchHits.length} inputRef={searchInputRef} onQueryChange={setSearchQuery} onKeyDown={handleSearchKeyDown} onPrev={handleSearchPrev} onNext={handleSearchNext} onClose={handleSearchClose} />

      {/* The pages and the marker strip beside them share one box, so the strip
          spans the pages and not the header above them. */}
      <div className="pdf-viewer-stage">
        <HighlightGutter
          highlights={hl.userHighlights}
          numPages={numPages}
          activeId={hl.card ? hl.card.stack[hl.card.stackIndex] : null}
          onJump={(h) => focusHighlight(h.id, h.page_number)}
        />
        <div className="pdf-viewer-container" ref={containerRef}>
          {failure && <PdfLoadError failure={failure} doi={doi} onRetry={retryLoad} />}
          {!file && !error && <div style={{ padding: 20 }}>Loading PDF...</div>}
          {file && !failure && (
            <div ref={inlineContentRef}>
              {/* error="": a failed load is told by PdfLoadError above, not by
                  react-pdf's own bare line. */}
              <Document file={file} options={pdfDocumentOptions()} {...PDF_EXTERNAL_LINKS} suspense={false} error="" onLoadSuccess={handleDocumentLoad} onItemClick={handleInternalPdfLink} onLoadError={handleInlineLoadError}>
                <VirtualPageList
                  numPages={numPages}
                  width={inlinePageWidth}
                  scrollRootRef={containerRef}
                  pageRefs={pageRefs}
                  // Reading mode draws its own copy of the document on top; keeping this
                  // one's canvases alive underneath would double the viewer's VRAM.
                  active={!readingMode}
                  onGetTextSuccess={handleGetTextSuccess}
                  makePageRenderer={buildPageRenderer}
                  renderPageOverlay={renderCitedPassage}
                  pageAspect={statedPageAspect}
                  hold={citationHold}
                  renderEpoch={embedded.renderEpoch}
                />
              </Document>
            </div>
          )}
        </div>
      </div>

      {isPhone && !readingMode && file && (
        <MobileZoomBar
          zoom={inlineZoom}
          onZoomIn={() => zoomStep(0.25)}
          onZoomOut={() => zoomStep(-0.25)}
          onFitWidth={() => setInlineZoom(MIN_PHONE_ZOOM)}
        />
      )}

      <ReadingModeOverlay readingMode={readingMode} readingClosing={readingClosing} blobUrl={blobUrl} failure={failure} doi={doi} onRetry={retryLoad} numPages={numPages} readingPageWidth={readingPageWidth} metadata={metadata} zoom={zoom} docId={docId} searchVisible={searchVisible} searchQuery={searchQuery} hitIdx={hitIdx} totalHits={searchHits.length} searchInputRef={searchInputRef} onSearchQueryChange={setSearchQuery} onSearchKeyDown={handleSearchKeyDown} onSearchPrev={handleSearchPrev} onSearchNext={handleSearchNext} onSearchClose={handleSearchClose} onSearchToggle={() => { setSearchVisible((v) => !v); setTimeout(() => searchInputRef.current?.focus(), 50); }} onClose={closeReadingMode} onZoomIn={() => zoomReading((z) => z + 0.1)} onZoomOut={() => zoomReading((z) => z - 0.1)} onZoomReset={() => zoomReading(DEFAULT_ZOOM)} onFitWidth={() => zoomReading(1.0)} onSetNumPages={setNumPages} onDocumentLoad={registerEmbeddedDocument} renderEpoch={embedded.renderEpoch} annotationCount={hl.userHighlights.length} onDownloadAnnotated={handleDownloadAnnotated} onSetError={(failed) => setFailure(failed ? "failed" : null)} onInternalPdfLink={handleInternalPdfLink} onGetTextSuccess={handleGetTextSuccess} makePageRenderer={buildPageRenderer} renderPageOverlay={renderCitedPassage} pageAspect={statedPageAspect} readingBodyRef={readingBodyRef} readingContentRef={readingContentRef} readingPageRefs={readingPageRefs} />

      {referenceCard && (
        <ReferenceCard
          state={referenceCard.card}
          collection={metadata?.collection || undefined}
          alreadyImported={referenceCard.card.status === "ready" && !!referenceCard.card.reference.doi && importedReferenceDois.has(referenceCard.card.reference.doi.toLowerCase())}
          onImported={(doi) => setImportedReferenceDois((previous) => new Set(previous).add(doi.toLowerCase()))}
          onShowInPaper={() => void jumpToDestination(referenceCard.target, true)}
          onClose={() => setReferenceCard(null)}
        />
      )}

      {linkReturn && (
        <div className={`pdf-link-back${linkReturn.surface === "reading" ? " pdf-link-back--reading" : ""}`} role="group" aria-label="Return from link">
          <button type="button" className="pdf-link-back__go" onClick={returnFromLink} title="Back to where you were reading">
            <BackIcon size={14} />
            <span>Back</span>
          </button>
          <button type="button" className="pdf-link-back__dismiss" onClick={() => setLinkReturn(null)} aria-label="Dismiss" title="Dismiss">
            <CloseIcon size={11} />
          </button>
        </div>
      )}

      {hl.draft && (
        <AnnotationToolbar
          draft={hl.draft}
          saving={hl.saving}
          error={hl.saveError}
          measureAnchor={hl.measureDraftAnchor}
          compact={isPhone}
          copied={hl.copied}
          onStyleChange={hl.pickDraftStyle}
          onColorPick={hl.pickDraftColor}
          onNoteToggle={hl.toggleDraftNote}
          onNoteChange={hl.setDraftNote}
          onCommit={() => hl.commitDraft()}
          onCancel={hl.closeDraft}
          onCopy={hl.copyDraftQuote}
          onAnnotateAll={hl.annotateAllOnPage}
          boundsRef={readingMode ? undefined : wrapRef}
        />
      )}

      {hl.card && hl.cardHighlight && (
        <AnnotationCard
          card={hl.card}
          highlight={hl.cardHighlight}
          measureAnchor={hl.measureCardAnchor}
          compact={isPhone}
          copied={hl.copied}
          currentUserId={getCachedUserEmail()}
          bibtexKey={metadata?.bibtex_key}
          onHoverEnter={hl.holdCardOpen}
          onHoverLeave={hl.releaseCard}
          onPin={hl.promoteCard}
          onClose={hl.closeCard}
          onCycle={hl.cycleCard}
          onColorChange={(color) => hl.cardHighlight && hl.setHighlightColor(hl.cardHighlight, color)}
          onStyleChange={(style) => hl.cardHighlight && hl.setHighlightStyle(hl.cardHighlight, style)}
          onNoteSave={(note) => hl.cardHighlight && hl.setHighlightNote(hl.cardHighlight, note)}
          onDelete={() => hl.cardHighlight && hl.deleteHighlightById(hl.cardHighlight.id)}
          onCopy={() => hl.cardHighlight && hl.copyHighlightQuote(hl.cardHighlight)}
          boundsRef={readingMode ? undefined : wrapRef}
        />
      )}

      {embedded.hiddenIds.size > 0 && (
        // The baked-in copy of an imported annotation is hidden; its hover
        // popup in pdf.js's own layer has to go with it.
        <style>{`${[...embedded.hiddenIds].flatMap((id) => [id, `popup_${id}`]).map((id) => `.annotationLayer [data-annotation-id="${CSS.escape(id)}"]`).join(",")}{display:none !important}`}</style>
      )}

      {embedded.offerImport && (
        <div className="anno-offer" role="status" aria-live="polite">
          <span className="anno-offer__icon" aria-hidden="true"><ImportIcon size={15} /></span>
          {embedded.progress ? (
            <span className="anno-offer__text">
              Importing {embedded.progress.done} of {embedded.progress.total}…
              <span className="anno-offer__bar" aria-hidden="true">
                <span style={{ width: `${(embedded.progress.done / Math.max(1, embedded.progress.total)) * 100}%` }} />
              </span>
            </span>
          ) : (
            <>
              <span className="anno-offer__text">
                <span><strong>{embedded.freshCount} annotation{embedded.freshCount === 1 ? "" : "s"}</strong> came with this PDF</span>
                <span className="anno-offer__sub">Import to edit, search and export {embedded.freshCount === 1 ? "it" : "them"} here.</span>
              </span>
              <button type="button" className="anno-offer__primary" onClick={() => void embedded.importAll()}>Import</button>
              <button type="button" className="anno-offer__dismiss" onClick={embedded.dismiss} aria-label="Dismiss" title="Not now">
                <CloseIcon size={13} />
              </button>
            </>
          )}
        </div>
      )}

      {hl.fetchError && (
        <div className="anno-banner" role="alert">
          <span>Couldn't load annotations: {hl.fetchError}</span>
          <button className="anno-banner__btn" onClick={hl.retryFetchHighlights}>Retry</button>
        </div>
      )}

      {hl.pendingDelete && (
        <div className="anno-toast" role="status" aria-live="polite">
          <span className="anno-toast__text">Annotation deleted</span>
          <button className="anno-toast__btn" onClick={hl.undoDelete}>Undo</button>
        </div>
      )}
    </div>
  );
}

/** Memoize so parent re-renders don't re-render the whole PDF text layer.
 * `externalHighlights` is shallow-compared by item refs so a parent that re-creates the
 * array (e.g. on every fetch) doesn't bust the memo when items are unchanged.
 */
const PdfViewer = memo(PdfViewerInner, (prev, next) => {
  if (prev.docId !== next.docId) return false;
  if (prev.highlightText !== next.highlightText) return false;
  if (prev.highlightPage !== next.highlightPage) return false;
  if (prev.highlightRequest !== next.highlightRequest) return false;
  if (prev.scrollToPage !== next.scrollToPage) return false;
  if (prev.onHighlightsChange !== next.onHighlightsChange) return false;
  if (prev.onScrollToPageDone !== next.onScrollToPageDone) return false;
  if (prev.autoReadingMode !== next.autoReadingMode) return false;
  if (prev.hideMetaHeader !== next.hideMetaHeader) return false;
  if (prev.floatingReadButton !== next.floatingReadButton) return false;
  if (prev.readingModeRequest !== next.readingModeRequest) return false;
  if (prev.onReadingModeExit !== next.onReadingModeExit) return false;
  const a = prev.externalHighlights;
  const b = next.externalHighlights;
  if (a === b) return true;
  if (!a || !b) return false;
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
  return true;
});
export default PdfViewer;
