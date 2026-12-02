import { useState, useCallback, useEffect, useRef } from "react";
import {
  type AnnotationStyle,
  type Highlight,
  type HighlightColor,
  type HighlightPatch,
  ANNOTATION_STYLES,
  HIGHLIGHT_COLORS,
  createHighlight,
  deleteHighlight,
  fetchHighlights,
  formatQuote,
  updateHighlight,
} from "../lib/highlights";
import type { AnchorRect, AnnotationCardState, AnnotationDraft, TextItem } from "../components/pdf/types";
import {
  HIGHLIGHT_CONTEXT_LENGTH,
  HOVER_CLOSE_DELAY_MS,
  HOVER_OPEN_DELAY_MS,
  MIN_HIGHLIGHT_TEXT_LENGTH,
  UNDO_WINDOW_MS,
  getDefaultColor,
  getDefaultStyle,
  saveDefaultColor,
  saveDefaultStyle,
} from "../components/pdf/constants";
import { compress, findMatchingItemRanges, textFromItemRanges } from "../components/pdf/textMatching";
import { unionRect } from "../components/pdf/useFloatingAnchor";

interface UsePdfHighlightsArgs {
  docId: string;
  externalHighlights?: Highlight[];
  onHighlightsChange?: (highlights: Highlight[]) => void;
  pageItemsRef: React.RefObject<Map<number, TextItem[]>>;
  containerRef: React.RefObject<HTMLDivElement | null>;
  readingBodyRef: React.RefObject<HTMLDivElement | null>;
  readingMode: boolean;
  /** Used to format "copy with citation". */
  bibtexKey?: string;
}

const STYLE_KEYS = new Map(ANNOTATION_STYLES.map((s) => [s.key, s.id] as const));
const COLOR_KEYS = new Map(HIGHLIGHT_COLORS.map((c) => [c.key, c.id] as const));

function toRect(r: DOMRect): AnchorRect {
  return { top: r.top, left: r.left, width: r.width, height: r.height };
}

/** Up to HIGHLIGHT_CONTEXT_LENGTH characters of page text either side of `range`. */
function selectionContext(pageEl: HTMLElement, range: Range): { contextBefore: string; contextAfter: string } {
  const layer = pageEl.querySelector(".textLayer");
  if (!layer) return { contextBefore: "", contextAfter: "" };
  const squash = (s: string) => s.replace(/\s+/g, " ");
  const before = document.createRange();
  before.selectNodeContents(layer);
  const after = before.cloneRange();
  try {
    if (layer.contains(range.startContainer)) before.setEnd(range.startContainer, range.startOffset);
    else before.collapse(true);
    if (layer.contains(range.endContainer)) after.setStart(range.endContainer, range.endOffset);
    else after.collapse(false);
  } catch {
    return { contextBefore: "", contextAfter: "" };
  }
  return {
    contextBefore: squash(before.toString()).trimStart().slice(-HIGHLIGHT_CONTEXT_LENGTH),
    contextAfter: squash(after.toString()).trimEnd().slice(0, HIGHLIGHT_CONTEXT_LENGTH),
  };
}

/** How many times `text` occurs in a page's text, ignoring case. */
function countOccurrences(items: TextItem[], text: string): number {
  const needle = text.toLowerCase();
  if (needle.length < MIN_HIGHLIGHT_TEXT_LENGTH) return 0;
  const page = items.map((i) => i.str).join(" ").toLowerCase();
  let count = 0;
  for (let at = page.indexOf(needle); at !== -1; at = page.indexOf(needle, at + needle.length)) count++;
  return count;
}

/** True when the event came from somewhere the reader is typing. */
function isTypingTarget(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  if (!el || !el.tagName) return false;
  return el.tagName === "INPUT" || el.tagName === "TEXTAREA" || el.isContentEditable;
}

/** True when the event happened inside one of the annotation surfaces. */
function inAnnotationSurface(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  return !!el?.closest?.(".anno-toolbar, .anno-card");
}

export function usePdfHighlights({
  docId,
  externalHighlights,
  onHighlightsChange,
  pageItemsRef,
  containerRef,
  readingBodyRef,
  readingMode,
  bibtexKey,
}: UsePdfHighlightsArgs) {
  // ── Annotation store ───────────────────────────────────────────────────────
  const [internalHighlights, setInternalHighlights] = useState<Highlight[]>([]);
  const userHighlights = externalHighlights ?? internalHighlights;
  // Keep the latest externalHighlights / onHighlightsChange in refs so async updates from
  // optimistic-then-reconcile flows read the current value rather than a captured snapshot
  // (otherwise the second setUserHighlights call after a POST would map over a stale array
  // and silently strip the just-inserted optimistic record).
  const externalHighlightsRef = useRef<Highlight[] | undefined>(externalHighlights);
  externalHighlightsRef.current = externalHighlights;
  const onHighlightsChangeRef = useRef(onHighlightsChange);
  onHighlightsChangeRef.current = onHighlightsChange;
  const highlightsRef = useRef<Highlight[]>(userHighlights);
  highlightsRef.current = userHighlights;
  const bibtexKeyRef = useRef(bibtexKey);
  bibtexKeyRef.current = bibtexKey;

  const setUserHighlights = useCallback((updater: Highlight[] | ((prev: Highlight[]) => Highlight[])) => {
    const ext = externalHighlightsRef.current;
    if (ext) {
      const next = typeof updater === "function" ? updater(ext) : updater;
      onHighlightsChangeRef.current?.(next);
    } else {
      setInternalHighlights((prev) => {
        const next = typeof updater === "function" ? updater(prev) : updater;
        onHighlightsChangeRef.current?.(next);
        return next;
      });
    }
  }, []);

  // ── Surfaces ───────────────────────────────────────────────────────────────
  const [draft, setDraft] = useState<AnnotationDraft | null>(null);
  const draftRef = useRef<AnnotationDraft | null>(null);
  draftRef.current = draft;
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const copiedTimerRef = useRef<number | null>(null);

  const [card, setCard] = useState<AnnotationCardState | null>(null);
  const cardRef = useRef<AnnotationCardState | null>(null);
  cardRef.current = card;
  const hoverOpenTimerRef = useRef<number | null>(null);
  const hoverCloseTimerRef = useRef<number | null>(null);

  const [pendingDelete, setPendingDelete] = useState<Highlight | null>(null);
  const pendingDeleteTimerRef = useRef<number | null>(null);
  const pendingDeleteRef = useRef<Highlight | null>(null);
  pendingDeleteRef.current = pendingDelete;

  const clearTimer = (ref: React.MutableRefObject<number | null>) => {
    if (ref.current !== null) { clearTimeout(ref.current); ref.current = null; }
  };

  useEffect(() => () => {
    // A delete still inside its undo window has only happened on screen. The
    // viewer going away (a tab switch, another paper) is the end of that
    // window, not a reason to quietly bring the annotation back.
    if (pendingDeleteTimerRef.current !== null && pendingDeleteRef.current) {
      deleteHighlight(pendingDeleteRef.current.id).catch(() => {});
    }
    clearTimer(pendingDeleteTimerRef);
    clearTimer(hoverOpenTimerRef);
    clearTimer(hoverCloseTimerRef);
    clearTimer(copiedTimerRef);
  }, []);

  const activeRoot = useCallback(
    () => (readingMode ? readingBodyRef.current : containerRef.current) ?? document.body,
    [readingMode, containerRef, readingBodyRef],
  );

  const flashCopied = useCallback(() => {
    setCopied(true);
    clearTimer(copiedTimerRef);
    copiedTimerRef.current = window.setTimeout(() => setCopied(false), 1600);
  }, []);

  // ── Loading ────────────────────────────────────────────────────────────────
  const [fetchError, setFetchError] = useState<string | null>(null);
  const [fetchAttempt, setFetchAttempt] = useState(0);
  useEffect(() => {
    if (!docId || externalHighlights) return;
    let cancelled = false;
    setInternalHighlights([]);
    setFetchError(null);
    fetchHighlights(docId)
      .then((hs) => { if (!cancelled) setInternalHighlights(hs); })
      .catch((err) => {
        if (cancelled) return;
        setFetchError(err instanceof Error ? err.message : "Couldn't load highlights.");
      });
    return () => { cancelled = true; };
  }, [docId, externalHighlights, fetchAttempt]);
  const retryFetchHighlights = useCallback(() => setFetchAttempt((n) => n + 1), []);

  // Both surfaces belong to the document that is open; a new one starts clean.
  useEffect(() => {
    setDraft(null);
    setCard(null);
    setSaveError(null);
  }, [docId]);

  // ── Turning a selection into a draft ───────────────────────────────────────
  const readSelection = useCallback((keepSelection: boolean): AnnotationDraft | null => {
    const sel = window.getSelection();
    if (!sel || sel.isCollapsed || sel.rangeCount === 0) return null;

    const selectedText = sel.toString().trim();
    if (selectedText.length < MIN_HIGHLIGHT_TEXT_LENGTH) return null;

    const anchor = sel.anchorNode;
    const normalContainer = containerRef.current;
    const readingContainer = readingBodyRef.current;
    if (!anchor || (!normalContainer?.contains(anchor) && !readingContainer?.contains(anchor))) return null;

    const anchorEl = anchor instanceof Element ? anchor : anchor.parentElement;
    const pageEl = anchorEl?.closest("[data-page-number]") as HTMLElement | null;
    // Reject selections whose page can't be resolved — saving with page=1 silently produces wrong-page highlights.
    if (!pageEl?.dataset.pageNumber) return null;
    const pageNumber = parseInt(pageEl.dataset.pageNumber, 10);
    if (!Number.isFinite(pageNumber)) return null;

    const range = sel.getRangeAt(0);

    // Detect cross-page selection. The current schema stores a single page_number per
    // annotation, so we clip the saved selection to the anchor page and warn — this avoids
    // the previous failure mode where the anchor-page text-layer match silently dropped.
    const startEl = (range.startContainer.nodeType === Node.ELEMENT_NODE
      ? (range.startContainer as Element)
      : range.startContainer.parentElement)?.closest("[data-page-number]") as HTMLElement | null;
    const endEl = (range.endContainer.nodeType === Node.ELEMENT_NODE
      ? (range.endContainer as Element)
      : range.endContainer.parentElement)?.closest("[data-page-number]") as HTMLElement | null;

    let effectiveText = selectedText;
    let effectiveRange = range;
    if (startEl && endEl && startEl !== endEl) {
      const clipped = range.cloneRange();
      if (pageEl === startEl) clipped.setEndAfter(pageEl);
      else clipped.setStartBefore(pageEl);
      const clippedText = clipped.toString().trim();
      if (clippedText.length >= MIN_HIGHLIGHT_TEXT_LENGTH) {
        console.warn("[PdfViewer] multi-page selection clipped to anchor page", {
          startPage: startEl.dataset.pageNumber,
          endPage: endEl.dataset.pageNumber,
          originalLength: selectedText.length,
          clippedLength: clippedText.length,
        });
        effectiveText = clippedText;
        effectiveRange = clipped;
      }
    }

    const pageIdx = pageNumber - 1;
    const items = pageItemsRef.current?.get(pageIdx) ?? [];
    // Context is read from the text layer on either side of the selection, so it
    // pins down *this* occurrence of a phrase that repeats on the page. (The
    // selection's own text carries line breaks the space-joined item text
    // doesn't, so searching the page for it would usually miss.)
    const { contextBefore, contextAfter } = selectionContext(pageEl, effectiveRange);
    const rect = toRect(range.getBoundingClientRect());
    const pendingItems = findMatchingItemRanges(items, effectiveText, { contextBefore, contextAfter });
    if (!keepSelection) sel.removeAllRanges();

    // The browser's selection string drops spaces pdf.js did not emit as
    // characters; when the matched runs spell the same letters, take the text
    // from them instead, which puts the spaces back from the runs' geometry.
    if (pendingItems.size > 0) {
      const rebuilt = textFromItemRanges(items, pendingItems);
      if (rebuilt && rebuilt.length >= MIN_HIGHLIGHT_TEXT_LENGTH && compress(rebuilt) === compress(effectiveText)) {
        effectiveText = rebuilt;
      }
    }

    return {
      occurrences: countOccurrences(items, effectiveText),
      anchorRect: rect,
      selectedText: effectiveText,
      pageNumber,
      contextBefore,
      contextAfter,
      color: getDefaultColor(),
      style: getDefaultStyle(),
      note: "",
      noteOpen: false,
      pendingItems,
      keepsSelection: keepSelection,
    };
  }, [containerRef, readingBodyRef, pageItemsRef]);

  const closeDraft = useCallback(() => {
    const current = draftRef.current;
    if (current?.keepsSelection) window.getSelection()?.removeAllRanges();
    setDraft(null);
    setSaveError(null);
  }, []);

  // Pointer-driven capture. `pointerup` covers mouse, pen and (on most engines) touch;
  // the selection is only settled after the event loop turns over, hence the timeout.
  const pointerDownRef = useRef(false);
  useEffect(() => {
    const handleDown = (e: PointerEvent) => {
      if (inAnnotationSurface(e.target)) return;
      pointerDownRef.current = true;
    };
    const handleUp = (e: PointerEvent) => {
      pointerDownRef.current = false;
      if (inAnnotationSurface(e.target)) return;
      const coarse = e.pointerType !== "mouse";
      window.setTimeout(() => {
        // A click on an existing mark pins its card instead; that handler runs first.
        if (cardRef.current?.mode === "pinned") return;
        // A half-written note is the one thing a stray selection must not discard.
        if (draftRef.current?.noteOpen) return;
        const next = readSelection(coarse);
        if (!next) return;
        setDraft((prev) => (prev ? { ...next, color: prev.color, style: prev.style } : next));
        setSaveError(null);
      }, 0);
    };
    document.addEventListener("pointerdown", handleDown, true);
    document.addEventListener("pointerup", handleUp, true);
    return () => {
      document.removeEventListener("pointerdown", handleDown, true);
      document.removeEventListener("pointerup", handleUp, true);
    };
  }, [readSelection]);

  // Touch selection is adjusted with handles that emit no pointer events, so the
  // selection itself is the signal. Debounced, and only while nothing is being typed.
  useEffect(() => {
    const coarse = typeof window.matchMedia === "function" && window.matchMedia("(pointer: coarse)").matches;
    if (!coarse) return;
    let timer = 0;
    const handle = () => {
      if (pointerDownRef.current) return;
      window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        const current = draftRef.current;
        const sel = window.getSelection();
        if (!sel || sel.isCollapsed) {
          // Tapping away collapses the selection: that is the dismissal gesture.
          if (current?.keepsSelection && !current.noteOpen) closeDraft();
          return;
        }
        if (current?.noteOpen) return;
        const next = readSelection(true);
        if (!next) return;
        setDraft((prev) => (prev ? { ...next, color: prev.color, style: prev.style, note: prev.note } : next));
      }, 320);
    };
    document.addEventListener("selectionchange", handle);
    return () => { window.clearTimeout(timer); document.removeEventListener("selectionchange", handle); };
  }, [readSelection, closeDraft]);

  // Dismiss the draft when the reader clicks away from it.
  useEffect(() => {
    if (!draft) return;
    const handle = (e: MouseEvent) => {
      if (inAnnotationSurface(e.target)) return;
      closeDraft();
    };
    document.addEventListener("mousedown", handle);
    return () => document.removeEventListener("mousedown", handle);
  }, [draft, closeDraft]);

  /** Where the draft is on screen right now — the preview marks, or the live selection. */
  const measureDraftAnchor = useCallback((): AnchorRect | null => {
    const root = activeRoot();
    const marks = root.querySelectorAll("mark[data-hl-pending]");
    const fromMarks = unionRect(marks);
    if (fromMarks) return fromMarks;
    const sel = window.getSelection();
    if (sel && !sel.isCollapsed && sel.rangeCount > 0) {
      const r = sel.getRangeAt(0).getBoundingClientRect();
      if (r.width || r.height) return toRect(r);
    }
    return null;
  }, [activeRoot]);

  // ── Persisting ─────────────────────────────────────────────────────────────
  async function persistNewHighlight(payload: {
    selected_text: string;
    color: HighlightColor;
    style: AnnotationStyle;
    note: string;
    page_number: number;
    context_before: string;
    context_after: string;
  }): Promise<{ ok: true; highlight: Highlight } | { ok: false; error: string }> {
    const tempId = `tmp-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    const optimistic: Highlight = {
      id: tempId,
      user_id: "",
      document_id: docId,
      selected_text: payload.selected_text,
      color: payload.color,
      style: payload.style,
      note: payload.note,
      page_number: payload.page_number,
      context_before: payload.context_before,
      context_after: payload.context_after,
      created_at: new Date().toISOString(),
      updated_at: new Date().toISOString(),
    };
    setUserHighlights((prev) => [...prev, optimistic]);
    try {
      const h = await createHighlight({ document_id: docId, ...payload });
      if (h) {
        setUserHighlights((prev) => prev.map((x) => (x.id === tempId ? h : x)));
        saveDefaultColor(payload.color);
        saveDefaultStyle(payload.style);
        return { ok: true, highlight: h };
      }
      setUserHighlights((prev) => prev.filter((x) => x.id !== tempId));
      return { ok: false, error: "Save failed: the server rejected the request." };
    } catch (err) {
      setUserHighlights((prev) => prev.filter((x) => x.id !== tempId));
      return { ok: false, error: err instanceof Error ? `Save failed: ${err.message}` : "Save failed: network error." };
    }
  }

  const commitDraft = useCallback(async (overrides?: { color?: HighlightColor; style?: AnnotationStyle }) => {
    const current = draftRef.current;
    if (!current || saving) return;
    if (current.pendingItems.size === 0) {
      setSaveError("Couldn't locate the selection in the page text.");
      return;
    }
    const color = overrides?.color ?? current.color;
    const style = overrides?.style ?? current.style;
    setSaving(true);
    setSaveError(null);
    const result = await persistNewHighlight({
      selected_text: current.selectedText,
      color,
      style,
      note: current.note,
      page_number: current.pageNumber,
      context_before: current.contextBefore,
      context_after: current.contextAfter,
    });
    setSaving(false);
    if (result.ok) closeDraft();
    else setSaveError(result.error);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [saving, closeDraft]);

  /** Colour is the trigger: picking one applies the annotation unless a note is being written. */
  const pickDraftColor = useCallback((color: HighlightColor) => {
    const current = draftRef.current;
    if (!current) return;
    setDraft({ ...current, color });
    saveDefaultColor(color);
    if (!current.noteOpen) void commitDraft({ color });
  }, [commitDraft]);

  /** Style is a modifier: it restyles the live preview and waits for the apply. */
  const pickDraftStyle = useCallback((style: AnnotationStyle) => {
    const current = draftRef.current;
    if (!current) return;
    setDraft({ ...current, style });
    saveDefaultStyle(style);
  }, []);

  const setDraftNote = useCallback((note: string) => {
    setDraft((prev) => (prev ? { ...prev, note } : prev));
  }, []);

  const toggleDraftNote = useCallback(() => {
    setDraft((prev) => (prev ? { ...prev, noteOpen: !prev.noteOpen } : prev));
  }, []);

  const copyDraftQuote = useCallback(() => {
    const current = draftRef.current;
    if (!current) return;
    const cite = bibtexKeyRef.current
      ? ` [@${bibtexKeyRef.current}, p.${current.pageNumber}]`
      : ` (p.${current.pageNumber})`;
    navigator.clipboard?.writeText(`"${current.selectedText}"${cite}`).then(flashCopied).catch(() => {});
  }, [flashCopied]);

  /**
   * Annotate the current selection immediately with the last-used colour and style
   * (Cmd/Ctrl+H), skipping the toolbar entirely.
   */
  const quickAnnotateSelection = useCallback(async (): Promise<boolean> => {
    const next = readSelection(false);
    if (!next) return false;
    setDraft(null);
    const result = await persistNewHighlight({
      selected_text: next.selectedText,
      color: next.color,
      style: next.style,
      note: "",
      page_number: next.pageNumber,
      context_before: next.contextBefore,
      context_after: next.contextAfter,
    });
    return result.ok;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [readSelection]);

  /**
   * Annotate every occurrence of the draft's text on its page. Each record carries
   * disambiguating context so re-render picks the right occurrence per record.
   */
  const annotateAllOnPage = useCallback(async (): Promise<number> => {
    const current = draftRef.current;
    if (!current) return 0;
    const items = pageItemsRef.current?.get(current.pageNumber - 1) ?? [];
    if (items.length === 0) return 0;
    const pageText = items.map((i) => i.str).join(" ");
    const lowerPage = pageText.toLowerCase();
    const lowerSel = current.selectedText.toLowerCase();
    if (lowerSel.length < MIN_HIGHLIGHT_TEXT_LENGTH) return 0;

    const positions: number[] = [];
    for (let from = 0; ;) {
      const idx = lowerPage.indexOf(lowerSel, from);
      if (idx === -1) break;
      positions.push(idx);
      from = idx + lowerSel.length;
    }
    if (positions.length === 0) return 0;

    closeDraft();
    setSaving(true);
    let saved = 0;
    for (const idx of positions) {
      const result = await persistNewHighlight({
        selected_text: current.selectedText,
        color: current.color,
        style: current.style,
        note: current.note,
        page_number: current.pageNumber,
        context_before: pageText.slice(Math.max(0, idx - HIGHLIGHT_CONTEXT_LENGTH), idx),
        context_after: pageText.slice(idx + current.selectedText.length, idx + current.selectedText.length + HIGHLIGHT_CONTEXT_LENGTH),
      });
      if (result.ok) saved++;
    }
    setSaving(false);
    return saved;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pageItemsRef, closeDraft]);

  // ── The card over an existing annotation ───────────────────────────────────
  const cardHighlight = card ? userHighlights.find((h) => h.id === card.stack[card.stackIndex]) ?? null : null;

  /** Every annotation whose mark encloses this node, innermost first. */
  const stackAt = useCallback((el: HTMLElement): string[] => {
    const ids: string[] = [];
    let node: HTMLElement | null = el.closest("mark[data-hl-id]");
    while (node) {
      const id = node.dataset.hlId;
      if (id && !ids.includes(id)) ids.push(id);
      node = node.parentElement?.closest("mark[data-hl-id]") ?? null;
    }
    return ids;
  }, []);

  const anchorRectFor = useCallback((id: string): AnchorRect | null => {
    const root = activeRoot();
    return unionRect(root.querySelectorAll(`mark[data-hl-id="${CSS.escape(id)}"]`));
  }, [activeRoot]);

  const measureCardAnchor = useCallback((): AnchorRect | null => {
    const current = cardRef.current;
    if (!current) return null;
    return anchorRectFor(current.stack[current.stackIndex]);
  }, [anchorRectFor]);

  const closeCard = useCallback(() => {
    clearTimer(hoverOpenTimerRef);
    clearTimer(hoverCloseTimerRef);
    setCard(null);
  }, []);

  const pinCard = useCallback((ids: string[]) => {
    if (ids.length === 0) return;
    clearTimer(hoverOpenTimerRef);
    clearTimer(hoverCloseTimerRef);
    const rect = anchorRectFor(ids[0]);
    if (!rect) return;
    setCard({ mode: "pinned", anchorRect: rect, stack: ids, stackIndex: 0 });
  }, [anchorRectFor]);

  const cycleCard = useCallback((delta: number) => {
    setCard((prev) => {
      if (!prev || prev.stack.length < 2) return prev;
      const next = (prev.stackIndex + delta + prev.stack.length) % prev.stack.length;
      const rect = anchorRectFor(prev.stack[next]) ?? prev.anchorRect;
      return { ...prev, stackIndex: next, anchorRect: rect };
    });
  }, [anchorRectFor]);

  // Hover preview + click to pin, delegated from the page containers so the
  // handlers survive react-pdf repainting the text layer.
  useEffect(() => {
    const containers = [containerRef.current, readingBodyRef.current].filter(Boolean) as HTMLElement[];
    if (containers.length === 0) return;

    const handleOver = (e: MouseEvent) => {
      if (cardRef.current?.mode === "pinned") return;
      const mark = (e.target as HTMLElement).closest("mark[data-hl-id]") as HTMLElement | null;
      if (!mark?.dataset.hlId) return;
      const ids = stackAt(mark);
      if (ids.length === 0) return;
      clearTimer(hoverCloseTimerRef);
      // Already previewing this one: don't re-anchor, or a multi-line annotation
      // makes the card jump between its segments as the pointer moves.
      if (cardRef.current?.stack[cardRef.current.stackIndex] === ids[0]) return;
      clearTimer(hoverOpenTimerRef);
      hoverOpenTimerRef.current = window.setTimeout(() => {
        if (!highlightsRef.current.some((h) => h.id === ids[0])) return;
        const rect = anchorRectFor(ids[0]);
        if (!rect) return;
        setCard({ mode: "hover", anchorRect: rect, stack: ids, stackIndex: 0 });
      }, HOVER_OPEN_DELAY_MS);
    };

    const handleOut = (e: MouseEvent) => {
      if (cardRef.current?.mode === "pinned") return;
      const related = e.relatedTarget as HTMLElement | null;
      if (related?.closest("mark[data-hl-id]") || related?.closest(".anno-card")) return;
      clearTimer(hoverOpenTimerRef);
      hoverCloseTimerRef.current = window.setTimeout(() => setCard(null), HOVER_CLOSE_DELAY_MS);
    };

    const handleClick = (e: MouseEvent) => {
      const mark = (e.target as HTMLElement).closest("mark[data-hl-id]") as HTMLElement | null;
      if (!mark) return;
      // A drag that happens to end on a mark is a new selection, not a click on it.
      const sel = window.getSelection();
      if (sel && !sel.isCollapsed && sel.toString().trim().length >= MIN_HIGHLIGHT_TEXT_LENGTH) return;
      const ids = stackAt(mark);
      if (ids.length === 0) return;
      e.preventDefault();
      setDraft(null);
      pinCard(ids);
    };

    for (const c of containers) {
      c.addEventListener("mouseover", handleOver);
      c.addEventListener("mouseout", handleOut);
      c.addEventListener("click", handleClick);
    }
    return () => {
      for (const c of containers) {
        c.removeEventListener("mouseover", handleOver);
        c.removeEventListener("mouseout", handleOut);
        c.removeEventListener("click", handleClick);
      }
    };
  }, [containerRef, readingBodyRef, readingMode, stackAt, anchorRectFor, pinCard]);

  const holdCardOpen = useCallback(() => {
    clearTimer(hoverCloseTimerRef);
  }, []);

  const releaseCard = useCallback(() => {
    if (cardRef.current?.mode === "pinned") return;
    hoverCloseTimerRef.current = window.setTimeout(() => setCard(null), HOVER_CLOSE_DELAY_MS);
  }, []);

  const promoteCard = useCallback(() => {
    setCard((prev) => (prev ? { ...prev, mode: "pinned" } : prev));
  }, []);

  // A pinned card is dismissed by clicking anywhere that is not the card or a mark.
  useEffect(() => {
    if (card?.mode !== "pinned") return;
    const handle = (e: MouseEvent) => {
      const el = e.target as HTMLElement;
      if (el.closest(".anno-card") || el.closest("mark[data-hl-id]")) return;
      closeCard();
    };
    document.addEventListener("mousedown", handle);
    return () => document.removeEventListener("mousedown", handle);
  }, [card?.mode, closeCard]);

  // The pinned annotation may be deleted from another pane; don't leave a card behind.
  useEffect(() => {
    if (!card) return;
    const live = card.stack.filter((id) => userHighlights.some((h) => h.id === id));
    if (live.length === card.stack.length) return;
    if (live.length === 0) { setCard(null); return; }
    setCard({ ...card, stack: live, stackIndex: Math.min(card.stackIndex, live.length - 1) });
  }, [userHighlights, card]);

  // ── Editing an existing annotation ─────────────────────────────────────────
  const patchHighlight = useCallback(async (hl: Highlight, patch: HighlightPatch) => {
    // Optimistic: the mark and the card both repaint on the next frame, and the
    // server response only reconciles timestamps.
    setUserHighlights((prev) => prev.map((h) => (h.id === hl.id ? { ...h, ...patch } : h)));
    const updated = await updateHighlight(hl.id, patch);
    if (updated) setUserHighlights((prev) => prev.map((h) => (h.id === updated.id ? updated : h)));
    else setUserHighlights((prev) => prev.map((h) => (h.id === hl.id ? hl : h)));
  }, [setUserHighlights]);

  const setHighlightColor = useCallback((hl: Highlight, color: HighlightColor) => {
    saveDefaultColor(color);
    void patchHighlight(hl, { color });
  }, [patchHighlight]);

  const setHighlightStyle = useCallback((hl: Highlight, style: AnnotationStyle) => {
    saveDefaultStyle(style);
    void patchHighlight(hl, { style });
  }, [patchHighlight]);

  const setHighlightNote = useCallback((hl: Highlight, note: string) => {
    void patchHighlight(hl, { note });
  }, [patchHighlight]);

  const copyHighlightQuote = useCallback((hl: Highlight) => {
    navigator.clipboard?.writeText(formatQuote(hl, bibtexKeyRef.current)).then(flashCopied).catch(() => {});
  }, [flashCopied]);

  /** Delete locally at once and only tell the server once the undo window closes. */
  const deleteHighlightById = useCallback((id: string) => {
    const target = highlightsRef.current.find((h) => h.id === id);
    if (!target) return;
    if (pendingDeleteTimerRef.current !== null) {
      // Another delete is already pending — finalize it on the server first.
      const prev = pendingDelete;
      clearTimer(pendingDeleteTimerRef);
      if (prev) deleteHighlight(prev.id).catch(() => {/* already removed locally */});
    }
    setUserHighlights((p) => p.filter((h) => h.id !== id));
    closeCard();
    setPendingDelete(target);
    pendingDeleteTimerRef.current = window.setTimeout(() => {
      deleteHighlight(target.id).catch(() => {/* already removed locally */});
      setPendingDelete(null);
      pendingDeleteTimerRef.current = null;
    }, UNDO_WINDOW_MS);
  }, [pendingDelete, setUserHighlights, closeCard]);

  const undoDelete = useCallback(() => {
    const target = pendingDelete;
    if (!target) return;
    clearTimer(pendingDeleteTimerRef);
    setUserHighlights((prev) => [...prev, target]);
    setPendingDelete(null);
  }, [pendingDelete, setUserHighlights]);

  /** Add annotations saved elsewhere (an import) to the ones on screen. */
  const addHighlights = useCallback((added: Highlight[]) => {
    if (added.length === 0) return;
    setUserHighlights((prev) => {
      const known = new Set(prev.map((h) => h.id));
      return [...prev, ...added.filter((h) => !known.has(h.id))];
    });
  }, [setUserHighlights]);

  // ── Keyboard ───────────────────────────────────────────────────────────────
  useEffect(() => {
    if (!draft && !card) return;
    const handler = (e: KeyboardEvent) => {
      // A mouse selection is swapped for preview marks (and cleared) once the toolbar
      // opens, so the browser has nothing left for Cmd/Ctrl+C to copy — copy the
      // draft's text ourselves, as plain text like a normal copy.
      if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "c") {
        const pending = draftRef.current;
        const live = window.getSelection();
        if (pending && !isTypingTarget(e.target) && (!live || live.isCollapsed)) {
          e.preventDefault();
          navigator.clipboard?.writeText(pending.selectedText).then(flashCopied).catch(() => {});
        }
        return;
      }
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      const typing = isTypingTarget(e.target);

      const currentDraft = draftRef.current;
      if (currentDraft) {
        if (e.key === "Escape") { e.preventDefault(); closeDraft(); return; }
        if (typing) return;
        if (e.key === "Enter") { e.preventDefault(); void commitDraft(); return; }
        const color = COLOR_KEYS.get(e.key);
        if (color) { e.preventDefault(); pickDraftColor(color); return; }
        const style = STYLE_KEYS.get(e.key.toLowerCase());
        if (style) { e.preventDefault(); pickDraftStyle(style); return; }
        if (e.key === "n") { e.preventDefault(); toggleDraftNote(); return; }
        if (e.key === "c") { e.preventDefault(); copyDraftQuote(); return; }
        return;
      }

      const currentCard = cardRef.current;
      if (currentCard?.mode !== "pinned") return;
      if (e.key === "Escape") { e.preventDefault(); closeCard(); return; }
      if (typing) return;
      const hl = highlightsRef.current.find((h) => h.id === currentCard.stack[currentCard.stackIndex]);
      if (!hl) return;
      if (e.key === "Backspace" || e.key === "Delete") { e.preventDefault(); deleteHighlightById(hl.id); return; }
      if (e.key === "c") { e.preventDefault(); copyHighlightQuote(hl); return; }
      if (e.key === "n") {
        const field = document.querySelector<HTMLTextAreaElement>(".anno-card--pinned .anno-card__note-field");
        if (field) { e.preventDefault(); field.focus(); }
        return;
      }
      const color = COLOR_KEYS.get(e.key);
      if (color) { e.preventDefault(); setHighlightColor(hl, color); return; }
      const style = STYLE_KEYS.get(e.key.toLowerCase());
      if (style) { e.preventDefault(); setHighlightStyle(hl, style); }
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [
    draft, card, closeDraft, commitDraft, pickDraftColor, pickDraftStyle, toggleDraftNote,
    copyDraftQuote, closeCard, deleteHighlightById, copyHighlightQuote, setHighlightColor, setHighlightStyle,
    flashCopied,
  ]);

  return {
    userHighlights,
    addHighlights,

    // Draft (new annotation)
    draft,
    saving,
    saveError,
    measureDraftAnchor,
    pickDraftColor,
    pickDraftStyle,
    setDraftNote,
    toggleDraftNote,
    commitDraft,
    closeDraft,
    copyDraftQuote,
    quickAnnotateSelection,
    annotateAllOnPage,

    // Card (existing annotation)
    card,
    cardHighlight,
    measureCardAnchor,
    holdCardOpen,
    releaseCard,
    promoteCard,
    closeCard,
    cycleCard,
    setHighlightColor,
    setHighlightStyle,
    setHighlightNote,
    copyHighlightQuote,
    deleteHighlightById,

    // Shared
    copied,
    pendingDelete,
    undoDelete,
    fetchError,
    retryFetchHighlights,
    /** True when a surface owns the Escape key. */
    hasOpenSurface: !!draft || card?.mode === "pinned",
  };
}
