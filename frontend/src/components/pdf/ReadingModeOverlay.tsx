import type React from "react";
import { Suspense, lazy, useCallback, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Document, type DocumentProps } from "react-pdf";
import type { TextContent, DocMetadata, PdfDocument } from "./types";
import AnnoMenu from "./AnnoMenu";
import { DownloadIcon, StyleIcon } from "./annotationIcons";
import VirtualPageList from "./VirtualPageList";
import SearchBar from "./SearchBar";
import LazyPaneFallback from "../LazyPaneFallback";
import PdfLoadError, { type PdfLoadFailure } from "./PdfLoadError";
import { NotesSkeleton } from "../library/Skeletons";

// The notes editor (TipTap + Yjs) is fetched when the notes panel opens.
const DocPaneNotes = lazy(() => import("../library/DocPaneNotes"));
// The paper chat (markdown + KaTeX) is fetched when the chat panel opens.
// Preloaded once reading mode is up, so opening the chat does not wait on its code.
const PaperChatPane = lazyWithPreload(() => import("./PaperChatPane"));
import { authFetch } from "../../lib/authFetch";
import { lazyWithPreload } from "../../lib/lazyWithPreload";
import { pdfDocumentOptions, PDF_EXTERNAL_LINKS } from "../../lib/pdfWorker";
import { whenIdle } from "../../lib/idle";
import { onPdfReadingThemeChange, readPdfReadingTheme, writePdfReadingTheme, type PdfReadingTheme } from "../../lib/pdfViewingPrefs";

const NOTES_CLOSE_DURATION_MS = 220;
const NOTES_PANE_DEFAULT = 440;
const NOTES_PANE_MIN = 280;
const NOTES_PANE_MAX = 900;
const NOTES_PANE_KEY = "pdf-reading-notes-pane-w";

interface ReadingModeOverlayProps {
  readingMode: boolean;
  readingClosing: boolean;
  blobUrl: string | null;
  /** Why the file could not be opened, if it could not. */
  failure: PdfLoadFailure | null;
  /** The paper's DOI, for the missing-file message. */
  doi?: string;
  onRetry: () => void;
  numPages: number;
  readingPageWidth: number;
  /** Phone: the fit width, which pages are drawn at however far they are zoomed. */
  readingDrawWidth?: number;
  metadata: DocMetadata | null;
  zoom: number;
  docId: string;
  // Search props
  searchVisible: boolean;
  searchQuery: string;
  hitIdx: number;
  totalHits: number;
  searchInputRef: React.RefObject<HTMLInputElement | null>;
  onSearchQueryChange: (query: string) => void;
  onSearchKeyDown: (e: React.KeyboardEvent<HTMLInputElement>) => void;
  onSearchPrev: () => void;
  onSearchNext: () => void;
  onSearchClose: () => void;
  onSearchToggle: () => void;
  // Callbacks
  onClose: () => void;
  onZoomIn: () => void;
  onZoomOut: () => void;
  onZoomReset: () => void;
  onFitWidth: () => void;
  onSetNumPages: (n: number) => void;
  /** Reading mode loads its own copy of the document; this hands it over before its pages draw. */
  onDocumentLoad?: (pdf: PdfDocument) => void;
  /** Bump to draw the mounted pages afresh. */
  renderEpoch?: number;
  /** Saved annotations on this paper, for the download menu. */
  annotationCount?: number;
  onDownloadAnnotated?: () => void;
  onSetError: (error: boolean) => void;
  onInternalPdfLink: NonNullable<DocumentProps["onItemClick"]>;
  onGetTextSuccess: (pageIndex: number, textContent: TextContent) => void;
  makePageRenderer: (pageIndex: number) => ((props: { str: string; itemIndex: number }) => string) | undefined;
  renderPageOverlay?: (pageIndex: number, rotate: number) => React.ReactNode;
  pageAspect?: (pageIndex: number) => number | undefined;
  readingBodyRef: React.RefObject<HTMLDivElement | null>;
  /** The element holding the pages, which a pinch in progress scales. */
  readingContentRef: React.RefObject<HTMLDivElement | null>;
  readingPageRefs: React.MutableRefObject<Map<number, HTMLDivElement>>;
}

const READING_LAST_PAGE_PREFIX = "pdf-last-page:";
const READING_MAX_PAGE_PREFIX = "pdf-max-page:";
const READING_PROGRESS_DEBOUNCE_MS = 1500;
const READING_ROTATION_PREFIX = "pdf-rotation:";

/**
 * How far down the reading view the line sits that decides which page the
 * reader is on. A third leaves room for a page to be entered — a citation jump
 * places the quoted passage near the top — without a page that is merely on
 * its way off the screen still claiming the indicator.
 */
const READING_LINE_RATIO = 1 / 3;

export default function ReadingModeOverlay({
  readingMode,
  readingClosing,
  blobUrl,
  failure,
  doi,
  onRetry,
  numPages,
  readingPageWidth,
  readingDrawWidth,
  metadata,
  zoom,
  docId,
  searchVisible,
  searchQuery,
  hitIdx,
  totalHits,
  searchInputRef,
  onSearchQueryChange,
  onSearchKeyDown,
  onSearchPrev,
  onSearchNext,
  onSearchClose,
  onSearchToggle,
  onClose,
  onZoomIn,
  onZoomOut,
  onZoomReset,
  onFitWidth,
  onSetNumPages,
  onDocumentLoad,
  renderEpoch,
  annotationCount = 0,
  onDownloadAnnotated,
  onSetError,
  onInternalPdfLink,
  onGetTextSuccess,
  makePageRenderer,
  renderPageOverlay,
  pageAspect,
  readingBodyRef,
  readingContentRef,
  readingPageRefs,
}: ReadingModeOverlayProps) {
  const [notesOpen, setNotesOpen] = useState(false);
  const [notesClosing, setNotesClosing] = useState(false);
  const notesCloseTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  // Chat shares the right-hand rail with notes: opening one closes the other.
  const [chatOpen, setChatOpen] = useState(false);
  const [chatClosing, setChatClosing] = useState(false);
  const chatCloseTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  // Theme is shared by every mounted PDF surface and mirrored to the account.
  // A viewer opened in the conversation therefore changes in lockstep with one
  // open in the library, rather than only noticing the saved value next mount.
  const [theme, setTheme] = useState<PdfReadingTheme>(readPdfReadingTheme);
  useEffect(() => {
    return onPdfReadingThemeChange(setTheme);
  }, []);
  const selectTheme = useCallback((next: PdfReadingTheme) => {
    setTheme(next);
    writePdfReadingTheme(next);
  }, []);

  // Page rotation in 90° increments (per-document, persisted).
  const rotationKey = `${READING_ROTATION_PREFIX}${docId}`;
  const [rotation, setRotation] = useState<number>(() => {
    try {
      const v = parseInt(localStorage.getItem(rotationKey) ?? "0", 10);
      return Number.isFinite(v) ? ((v % 360) + 360) % 360 : 0;
    } catch { return 0; }
  });
  useEffect(() => {
    try { localStorage.setItem(rotationKey, String(rotation)); } catch { /* ignore */ }
  }, [rotation, rotationKey]);
  const rotateRight = useCallback(() => setRotation((r) => (r + 90) % 360), []);
  const rotateLeft = useCallback(() => setRotation((r) => (r + 270) % 360), []);
  const rotateReset = useCallback(() => setRotation(0), []);

  // High-contrast palette preset (boosts highlight alpha for users finding 0.30 too faint).
  const [highContrast, setHighContrast] = useState<boolean>(() => {
    try { return localStorage.getItem("pdf-hl-high-contrast") === "1"; } catch { return false; }
  });
  useEffect(() => {
    try { localStorage.setItem("pdf-hl-high-contrast", highContrast ? "1" : "0"); } catch { /* ignore */ }
  }, [highContrast]);

  // ── Page indicator + go-to-page ────────────────────────────
  const [currentPage, setCurrentPage] = useState(1);
  const [pageInputOpen, setPageInputOpen] = useState(false);
  const [pageInputValue, setPageInputValue] = useState("");
  const pageInputRef = useRef<HTMLInputElement | null>(null);

  const goToPage = useCallback((pageNum: number) => {
    const n = Math.max(1, Math.min(numPages, Math.round(pageNum)));
    const el = readingPageRefs.current.get(n - 1);
    if (el) el.scrollIntoView({ behavior: "smooth", block: "start" });
  }, [numPages, readingPageRefs]);

  const submitPageInput = useCallback(() => {
    const n = parseInt(pageInputValue, 10);
    if (Number.isFinite(n)) goToPage(n);
    setPageInputOpen(false);
    setPageInputValue("");
  }, [pageInputValue, goToPage]);

  useEffect(() => {
    if (pageInputOpen) {
      setPageInputValue(String(currentPage));
      setTimeout(() => { pageInputRef.current?.focus(); pageInputRef.current?.select(); }, 0);
    }
  }, [pageInputOpen, currentPage]);

  // ── Display popover ────────────────────────────────────────
  const [displayOpen, setDisplayOpen] = useState(false);
  const displayWrapRef = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    if (!displayOpen) return;
    const onDown = (e: MouseEvent) => {
      if (!displayWrapRef.current) return;
      if (!displayWrapRef.current.contains(e.target as Node)) setDisplayOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [displayOpen]);

  // ── Last-read page restore (race-free, ref-callback driven) ─
  const lastPageKey = `${READING_LAST_PAGE_PREFIX}${docId}`;
  const pendingRestoreRef = useRef<number | null>(null);
  useEffect(() => {
    if (!readingMode) { pendingRestoreRef.current = null; return; }
    let raw: string | null = null;
    try { raw = localStorage.getItem(lastPageKey); } catch { /* ignore */ }
    const pageIdx = raw ? parseInt(raw, 10) - 1 : -1;
    if (pageIdx > 0) {
      pendingRestoreRef.current = pageIdx;
      // If the page ref is already mounted, restore now.
      const el = readingPageRefs.current.get(pageIdx);
      if (el) {
        el.scrollIntoView({ behavior: "instant", block: "start" });
        pendingRestoreRef.current = null;
      }
    }
  }, [readingMode, lastPageKey, readingPageRefs]);

  // Track highest page reached (max), used for % read in the library.
  // Persisted to localStorage immediately and synced to the backend on a
  // trailing debounce so we don't spam the API while the user scrolls.
  const maxPageKey = `${READING_MAX_PAGE_PREFIX}${docId}`;
  const maxPageRef = useRef(0);
  const pendingMaxRef = useRef(0);
  const flushTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  // Seed maxPageRef from localStorage when entering reading mode.
  useEffect(() => {
    if (!readingMode) return;
    try {
      const raw = localStorage.getItem(maxPageKey);
      maxPageRef.current = raw ? parseInt(raw, 10) || 0 : 0;
    } catch { maxPageRef.current = 0; }
  }, [readingMode, maxPageKey]);

  const flushReadingProgress = useCallback(() => {
    if (flushTimerRef.current) { clearTimeout(flushTimerRef.current); flushTimerRef.current = null; }
    const pages = pendingMaxRef.current;
    if (pages <= 0) return;
    pendingMaxRef.current = 0;
    authFetch(`/api/user/documents/${docId}/reading-progress`, {
      method: "PATCH", credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ pages }),
    }).catch(() => { /* swallow — best-effort */ });
  }, [docId]);

  const queueReadingProgress = useCallback((pages: number) => {
    if (pages <= maxPageRef.current) return;
    maxPageRef.current = pages;
    pendingMaxRef.current = pages;
    try { localStorage.setItem(maxPageKey, String(pages)); } catch { /* ignore */ }
    if (flushTimerRef.current) clearTimeout(flushTimerRef.current);
    flushTimerRef.current = setTimeout(flushReadingProgress, READING_PROGRESS_DEBOUNCE_MS);
  }, [maxPageKey, flushReadingProgress]);

  // Flush on reading-mode close so progress isn't lost when the user exits quickly.
  useEffect(() => {
    if (!readingMode && pendingMaxRef.current > 0) flushReadingProgress();
  }, [readingMode, flushReadingProgress]);

  // Save last-read page + track current page on scroll (rAF-debounced).
  useEffect(() => {
    if (!readingMode) return;
    const body = readingBodyRef.current;
    if (!body) return;
    let raf = 0;
    const handler = () => {
      if (raf) return;
      raf = requestAnimationFrame(() => {
        raf = 0;
        // The page you are on is the one under a line part-way down the view,
        // not whichever page still has a pixel showing at the very top. Those
        // differ exactly when a jump lands on the first line of a page: a
        // sliver of the previous page is left above it, and the indicator would
        // read one page behind the one filling the screen. Measuring the line from
        // the body's own box rather than the window's also stops a page hidden
        // behind the toolbar from counting.
        const view = body.getBoundingClientRect();
        const readingLine = view.top + view.height * READING_LINE_RATIO;
        let topmost: { idx: number; top: number } | null = null;
        for (const [idx, el] of readingPageRefs.current) {
          const r = el.getBoundingClientRect();
          if (r.bottom <= readingLine) continue;
          if (!topmost || r.top < topmost.top) topmost = { idx, top: r.top };
        }
        if (topmost) {
          const page = topmost.idx + 1;
          setCurrentPage(page);
          try { localStorage.setItem(lastPageKey, String(page)); } catch { /* ignore */ }
          // Reaching page N implies pages 1..N have been seen.
          queueReadingProgress(page);
        }
      });
    };
    body.addEventListener("scroll", handler, { passive: true });
    handler();
    return () => { body.removeEventListener("scroll", handler); if (raf) cancelAnimationFrame(raf); };
  }, [readingMode, lastPageKey, readingBodyRef, readingPageRefs, queueReadingProgress]);

  // Flush any pending progress on unmount (e.g. tab close, navigate away).
  useEffect(() => () => { if (pendingMaxRef.current > 0) flushReadingProgress(); }, [flushReadingProgress]);

  const closeNotes = useCallback(() => {
    setNotesClosing(true);
    if (notesCloseTimerRef.current) clearTimeout(notesCloseTimerRef.current);
    notesCloseTimerRef.current = setTimeout(() => {
      setNotesOpen(false);
      setNotesClosing(false);
      notesCloseTimerRef.current = null;
    }, NOTES_CLOSE_DURATION_MS);
  }, []);

  const closeChat = useCallback(() => {
    setChatClosing(true);
    if (chatCloseTimerRef.current) clearTimeout(chatCloseTimerRef.current);
    chatCloseTimerRef.current = setTimeout(() => {
      setChatOpen(false);
      setChatClosing(false);
      chatCloseTimerRef.current = null;
    }, NOTES_CLOSE_DURATION_MS);
  }, []);

  useEffect(() => () => {
    if (notesCloseTimerRef.current) clearTimeout(notesCloseTimerRef.current);
    if (chatCloseTimerRef.current) clearTimeout(chatCloseTimerRef.current);
  }, []);

  // Swapping panels skips the close animation: the rail stays open and only
  // its contents change.
  const toggleNotes = useCallback(() => {
    if (notesOpen && !notesClosing) { closeNotes(); return; }
    if (chatCloseTimerRef.current) { clearTimeout(chatCloseTimerRef.current); chatCloseTimerRef.current = null; }
    setChatOpen(false);
    setChatClosing(false);
    if (notesCloseTimerRef.current) { clearTimeout(notesCloseTimerRef.current); notesCloseTimerRef.current = null; }
    setNotesClosing(false);
    setNotesOpen(true);
  }, [notesOpen, notesClosing, closeNotes]);

  const preloadChat = useCallback(() => { void PaperChatPane.preload().catch(() => {}); }, []);
  useEffect(() => (readingMode ? whenIdle(preloadChat) : undefined), [readingMode, preloadChat]);

  const toggleChat = useCallback(() => {
    if (chatOpen && !chatClosing) { closeChat(); return; }
    if (notesCloseTimerRef.current) { clearTimeout(notesCloseTimerRef.current); notesCloseTimerRef.current = null; }
    setNotesOpen(false);
    setNotesClosing(false);
    if (chatCloseTimerRef.current) { clearTimeout(chatCloseTimerRef.current); chatCloseTimerRef.current = null; }
    setChatClosing(false);
    setChatOpen(true);
  }, [chatOpen, chatClosing, closeChat]);

  // ── Notes pane resize ──────────────────────────────────────
  const [notesPaneWidth, setNotesPaneWidth] = useState<number>(() => {
    try {
      const v = parseInt(localStorage.getItem(NOTES_PANE_KEY) ?? "", 10);
      if (Number.isFinite(v) && v >= NOTES_PANE_MIN && v <= NOTES_PANE_MAX) return v;
    } catch { /* ignore */ }
    return NOTES_PANE_DEFAULT;
  });
  const isResizingRef = useRef(false);
  useEffect(() => {
    try { localStorage.setItem(NOTES_PANE_KEY, String(notesPaneWidth)); } catch { /* ignore */ }
  }, [notesPaneWidth]);
  const onResizeStart = useCallback((e: React.MouseEvent) => {
    e.preventDefault();
    isResizingRef.current = true;
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
    const onMove = (ev: MouseEvent) => {
      if (!isResizingRef.current) return;
      const w = window.innerWidth - ev.clientX;
      setNotesPaneWidth(Math.max(NOTES_PANE_MIN, Math.min(NOTES_PANE_MAX, w)));
    };
    const onUp = () => {
      isResizingRef.current = false;
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
      document.removeEventListener("mousemove", onMove);
      document.removeEventListener("mouseup", onUp);
    };
    document.addEventListener("mousemove", onMove);
    document.addEventListener("mouseup", onUp);
  }, []);

  // Race-free restore: when the page we're restoring to mounts, scroll to it.
  const onPageRef = useCallback((i: number, el: HTMLDivElement | null) => {
    if (!el) return;
    if (pendingRestoreRef.current === i) {
      el.scrollIntoView({ behavior: "instant", block: "start" });
      pendingRestoreRef.current = null;
    }
  }, []);

  // ── Focus trap ─────────────────────────────────────────────
  const overlayRef = useRef<HTMLDivElement | null>(null);
  const previousFocusRef = useRef<HTMLElement | null>(null);
  useEffect(() => {
    if (!readingMode) return;
    previousFocusRef.current = (document.activeElement as HTMLElement) ?? null;
    // Move focus into the overlay (the close button).
    const t = setTimeout(() => {
      const root = overlayRef.current;
      if (!root) return;
      const closeBtn = root.querySelector<HTMLElement>(".pdf-reading-close-btn");
      (closeBtn ?? root.querySelector<HTMLElement>("button, [href], input"))?.focus();
    }, 0);
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Tab") return;
      const root = overlayRef.current;
      if (!root) return;
      const focusables = root.querySelectorAll<HTMLElement>(
        'button:not([disabled]), [href], input:not([disabled]), textarea:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])',
      );
      if (focusables.length === 0) return;
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      const active = document.activeElement as HTMLElement | null;
      if (e.shiftKey && active === first) { e.preventDefault(); last.focus(); }
      else if (!e.shiftKey && active === last) { e.preventDefault(); first.focus(); }
    };
    document.addEventListener("keydown", onKey);
    return () => {
      clearTimeout(t);
      document.removeEventListener("keydown", onKey);
      previousFocusRef.current?.focus?.();
    };
  }, [readingMode]);

  if (!readingMode) return null;

  return createPortal(
    <div
      ref={overlayRef}
      className={`pdf-reading-overlay pdf-reading-overlay--theme-${theme}${highContrast ? " pdf-reading-overlay--high-contrast" : ""}${readingClosing ? " pdf-reading-overlay--closing" : ""}`}
      role="dialog"
      aria-modal="true"
      aria-label="Reading mode"
    >
      {/* Toolbar. Everything but the way out sits in its own row, because on a
          phone the controls are wider than the screen: that row scrolls, and
          the close button stays beside it rather than on top of it. The
          wrapper is `display: contents` above the phone breakpoint, so the
          toolbar is a single flex row there. */}
      <div className="pdf-reading-toolbar">
        <div className="pdf-reading-toolbar__scroll">
          <span className="pdf-reading-title" title={metadata?.description || ""}>
            {metadata?.description || "Document"}
          </span>

          {/* Page indicator / go-to-page */}
          {numPages > 0 && (
            <div className="pdf-reading-pageind">
              {pageInputOpen ? (
                <input
                  ref={pageInputRef}
                  className="pdf-reading-pageind-input"
                  type="text"
                  inputMode="numeric"
                  value={pageInputValue}
                  onChange={(e) => setPageInputValue(e.target.value.replace(/[^0-9]/g, ""))}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") submitPageInput();
                    else if (e.key === "Escape") { setPageInputOpen(false); setPageInputValue(""); }
                  }}
                  onBlur={submitPageInput}
                  aria-label="Go to page"
                />
              ) : (
                <button
                  className="pdf-reading-pageind-btn"
                  onClick={() => setPageInputOpen(true)}
                  title="Go to page"
                  aria-label={`Page ${currentPage} of ${numPages}, click to jump`}
                >
                  {currentPage} / {numPages}
                </button>
              )}
            </div>
          )}

          {/* Zoom controls */}
          <div className="pdf-reading-zoom">
            <button
              className="pdf-reading-zoom-btn"
              onClick={onZoomOut}
              title="Zoom out (Ctrl+−)"
              aria-label="Zoom out"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
                <line x1="5" y1="12" x2="19" y2="12" />
              </svg>
            </button>
            <button
              className="pdf-reading-zoom-level"
              onClick={onZoomReset}
              title="Reset zoom (Ctrl+0). Double-click to fit width."
              onDoubleClick={onFitWidth}
              aria-label={`Current zoom: ${Math.round(zoom * 100)}%, click to reset, double-click to fit width`}
            >
              {Math.round(zoom * 100)}%
            </button>
            <button
              className="pdf-reading-zoom-btn"
              onClick={onZoomIn}
              title="Zoom in (Ctrl+=)"
              aria-label="Zoom in"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
                <line x1="12" y1="5" x2="12" y2="19" />
                <line x1="5" y1="12" x2="19" y2="12" />
              </svg>
            </button>
            <button
              className="pdf-reading-zoom-btn pdf-reading-zoom-fit"
              onClick={onFitWidth}
              title="Fit width"
              aria-label="Fit page width"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <polyline points="4 8 4 4 8 4" />
                <polyline points="20 8 20 4 16 4" />
                <polyline points="4 16 4 20 8 20" />
                <polyline points="20 16 20 20 16 20" />
              </svg>
            </button>
          </div>

          {/* Display popover (theme + rotation + contrast) */}
          <div className="pdf-reading-display-wrap" ref={displayWrapRef}>
            <button
              className={`pdf-reading-toolbar-btn${displayOpen ? " pdf-reading-toolbar-btn--active" : ""}`}
              onClick={() => setDisplayOpen((v) => !v)}
              title="Display options"
              aria-label="Display options"
              aria-haspopup="dialog"
              aria-expanded={displayOpen}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <circle cx="12" cy="12" r="3" />
                <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
              </svg>
            </button>
            {displayOpen && (
              <div className="pdf-reading-display-popover" role="dialog" aria-label="Display options">
                <div className="pdf-reading-display-row">
                  <span className="pdf-reading-display-label">Theme</span>
                  <div className="pdf-reading-display-segment" role="radiogroup" aria-label="Theme">
                    {(["light", "sepia", "night"] as PdfReadingTheme[]).map((t) => (
                      <button
                        key={t}
                        className={`pdf-reading-display-seg-btn${theme === t ? " pdf-reading-display-seg-btn--active" : ""}`}
                        onClick={() => selectTheme(t)}
                        role="radio"
                        aria-checked={theme === t}
                      >
                        {t.charAt(0).toUpperCase() + t.slice(1)}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="pdf-reading-display-row">
                  <span className="pdf-reading-display-label">Rotate</span>
                  <div className="pdf-reading-display-rotate">
                    <button
                      className="pdf-reading-display-icon-btn"
                      onClick={rotateLeft}
                      title="Rotate left"
                      aria-label="Rotate left 90 degrees"
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                        <polyline points="1 4 1 10 7 10" />
                        <path d="M3.51 15a9 9 0 1 0 2.13-9.36L1 10" />
                      </svg>
                    </button>
                    <button
                      className="pdf-reading-display-icon-btn"
                      onClick={rotateRight}
                      title="Rotate right"
                      aria-label="Rotate right 90 degrees"
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                        <polyline points="23 4 23 10 17 10" />
                        <path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10" />
                      </svg>
                    </button>
                    <button
                      className="pdf-reading-display-icon-btn"
                      onClick={rotateReset}
                      title="Reset rotation"
                      aria-label="Reset rotation"
                      disabled={rotation === 0}
                    >
                      <span className="pdf-reading-display-rot-label">{rotation}°</span>
                    </button>
                  </div>
                </div>

                <label className="pdf-reading-display-row pdf-reading-display-row--toggle">
                  <span className="pdf-reading-display-label">High-contrast highlights</span>
                  <input
                    type="checkbox"
                    checked={highContrast}
                    onChange={(e) => setHighContrast(e.target.checked)}
                  />
                </label>
              </div>
            )}
          </div>

          {/* Search toggle */}
          <button
            className={`pdf-reading-toolbar-btn${searchVisible ? " pdf-reading-toolbar-btn--active" : ""}`}
            onClick={onSearchToggle}
            title="Search (Ctrl+F)"
            aria-label="Toggle search"
            aria-pressed={searchVisible}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <circle cx="11" cy="11" r="8" />
              <line x1="21" y1="21" x2="16.65" y2="16.65" />
            </svg>
          </button>

          {/* Notes toggle */}
          <button
            className={`pdf-reading-toolbar-btn${notesOpen ? " pdf-reading-toolbar-btn--active" : ""}`}
            onClick={toggleNotes}
            title={notesOpen ? "Close notes (N)" : "Open notes (N)"}
            aria-label={notesOpen ? "Close notes panel" : "Open notes panel"}
            aria-pressed={notesOpen}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" />
              <path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" />
            </svg>
          </button>

          {/* Chat with paper toggle */}
          <button
            className={`pdf-reading-toolbar-btn${chatOpen ? " pdf-reading-toolbar-btn--active" : ""}`}
            onClick={toggleChat}
            onPointerEnter={preloadChat}
            onFocus={preloadChat}
            title={chatOpen ? "Close chat" : "Chat with this paper"}
            aria-label={chatOpen ? "Close chat panel" : "Open chat with this paper"}
            aria-pressed={chatOpen}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
            </svg>
          </button>

          {/* Download: the file as stored, or with the reader's annotations written in */}
          <AnnoMenu
            label="Download PDF"
            buttonClassName="pdf-reading-toolbar-btn"
            items={[
              {
                label: "Original PDF",
                hint: "The file as it was added",
                icon: <DownloadIcon size={15} />,
                href: `/api/documents/${docId}/download`,
              },
              {
                label: "With annotations",
                hint: annotationCount > 0
                  ? `${annotationCount} highlight${annotationCount === 1 ? "" : "s"} and notes, readable in any PDF app`
                  : "Nothing marked on this paper yet",
                icon: <StyleIcon style="highlight" size={15} />,
                onSelect: onDownloadAnnotated,
                disabled: annotationCount === 0 || !onDownloadAnnotated,
              },
            ]}
          >
            <DownloadIcon size={16} />
          </AnnoMenu>
        </div>

        {/* Close */}
        <button
          className="pdf-reading-close-btn"
          onClick={onClose}
          title="Exit reading mode (Esc)"
          aria-label="Exit reading mode"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
            <line x1="18" y1="6" x2="6" y2="18" />
            <line x1="6" y1="6" x2="18" y2="18" />
          </svg>
        </button>
      </div>

      {/* Reading progress bar */}
      {numPages > 0 && (
        <div
          className="pdf-reading-progress"
          role="progressbar"
          aria-valuemin={0}
          aria-valuemax={numPages}
          aria-valuenow={currentPage}
        >
          <div
            className="pdf-reading-progress-bar"
            style={{ width: `${Math.min(100, (currentPage / numPages) * 100)}%` }}
          />
        </div>
      )}

      {/* Main content: PDF pane + optional notes or chat pane */}
      <div className="pdf-reading-main">
        {/* Left: PDF pane */}
        <div className="pdf-reading-pane">
          {/* Floating search bar (over content) */}
          {searchVisible && (
            <div className="pdf-reading-search-floating">
              <SearchBar
                visible={searchVisible}
                query={searchQuery}
                hitIdx={hitIdx}
                totalHits={totalHits}
                inputRef={searchInputRef}
                onQueryChange={onSearchQueryChange}
                onKeyDown={onSearchKeyDown}
                onPrev={onSearchPrev}
                onNext={onSearchNext}
                onClose={onSearchClose}
              />
            </div>
          )}

          {/* Scrollable PDF body */}
          <div className="pdf-reading-body" ref={readingBodyRef}>
            <div className="pdf-reading-content" ref={readingContentRef}>
              {failure && <PdfLoadError failure={failure} doi={doi} onRetry={onRetry} />}
              {!blobUrl && !failure && <div style={{ padding: 20 }}>Loading PDF...</div>}
              {blobUrl && !failure && (
                <Document
                  file={blobUrl}
                  options={pdfDocumentOptions()}
                  {...PDF_EXTERNAL_LINKS}
                  suspense={false}
                  error=""
                  onLoadSuccess={(pdf) => { onDocumentLoad?.(pdf); onSetNumPages(pdf.numPages); }}
                  onItemClick={onInternalPdfLink}
                  onLoadError={(err) => {
                    console.error("PDF load error:", err);
                    onSetError(true);
                  }}
                >
                  <VirtualPageList
                    numPages={numPages}
                    width={readingPageWidth}
                    drawWidth={readingDrawWidth}
                    rotate={rotation}
                    scrollRootRef={readingBodyRef}
                    pageRefs={readingPageRefs}
                    onPageRef={onPageRef}
                    onGetTextSuccess={onGetTextSuccess}
                    makePageRenderer={makePageRenderer}
                    renderPageOverlay={renderPageOverlay}
                    pageAspect={pageAspect}
                    renderEpoch={renderEpoch}
                  />
                </Document>
              )}
            </div>
          </div>
        </div>

        {/* Right: Notes pane (conditionally rendered with animation) */}
        {notesOpen && (
          <div
            className={`pdf-reading-notes-pane${notesClosing ? " pdf-reading-notes-pane--closing" : ""}`}
            style={{ ["--notes-pane-w" as string]: `${notesPaneWidth}px` } as React.CSSProperties}
          >
            <div
              className="pdf-reading-notes-resize"
              onMouseDown={onResizeStart}
              role="separator"
              aria-orientation="vertical"
              aria-label="Resize notes panel"
              title="Drag to resize"
            />
            <div className="pdf-reading-notes-header">
              <svg
                className="pdf-reading-notes-header-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" />
                <path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" />
              </svg>
              <span className="pdf-reading-notes-header-title">Notes</span>
              <button
                className="pdf-reading-toolbar-btn"
                onClick={closeNotes}
                title="Close notes"
                aria-label="Close notes panel"
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <line x1="18" y1="6" x2="6" y2="18" />
                  <line x1="6" y1="6" x2="18" y2="18" />
                </svg>
              </button>
            </div>
            <div className="pdf-reading-notes-body">
              <Suspense fallback={<NotesSkeleton />}>
                <DocPaneNotes docId={docId} canWrite={true} />
              </Suspense>
            </div>
          </div>
        )}

        {/* Right: Chat pane (shares the notes rail's width and resize handle) */}
        {chatOpen && (
          <div
            className={`pdf-reading-notes-pane pdf-reading-chat-pane${chatClosing ? " pdf-reading-notes-pane--closing" : ""}`}
            style={{ ["--notes-pane-w" as string]: `${notesPaneWidth}px` } as React.CSSProperties}
          >
            <div
              className="pdf-reading-notes-resize"
              onMouseDown={onResizeStart}
              role="separator"
              aria-orientation="vertical"
              aria-label="Resize chat panel"
              title="Drag to resize"
            />
            <div className="pdf-reading-notes-header">
              <svg
                className="pdf-reading-notes-header-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
              </svg>
              <span className="pdf-reading-notes-header-title">Chat with paper</span>
              <button
                className="pdf-reading-toolbar-btn"
                onClick={closeChat}
                title="Close chat"
                aria-label="Close chat panel"
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <line x1="18" y1="6" x2="6" y2="18" />
                  <line x1="6" y1="6" x2="18" y2="18" />
                </svg>
              </button>
            </div>
            <div className="pdf-reading-notes-body">
              <Suspense fallback={<LazyPaneFallback />}>
                <PaperChatPane docId={docId} />
              </Suspense>
            </div>
          </div>
        )}
      </div>
    </div>,
    document.body,
  );
}
