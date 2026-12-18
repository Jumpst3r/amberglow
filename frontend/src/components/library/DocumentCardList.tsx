import React from "react";
import { retractionBadge, retractionTitle } from "../../lib/retraction";
import AuthorLinks from "./AuthorLinks";
import { CardSkeletonList } from "./Skeletons";
import { justArrived } from "../../lib/documentsStore";
import LibraryFirstRun from "./LibraryFirstRun";
import FirstImportProgress from "./FirstImportProgress";
import { readMultiSelectMods, type MultiSelectMods } from "../../lib/multiSelect";
import BrandMark from "../BrandMark";
import { LIBRARY_COLUMNS, DEFAULT_COLUMNS, fitColumns, type ColumnId } from "../../lib/libraryColumns";
import { MATCH_FIELD_LABEL, type MatchField } from "../../lib/librarySearch";
import { useIsPhone } from "../../hooks/useMediaQuery";
import { useLongPress } from "../../hooks/useLongPress";
import { useRowSwipe } from "../../hooks/useRowSwipe";
import { literalNames, shortAuthors } from "../../lib/authors";
import { shortVenueLabel } from "../../lib/venueShort";
import { splitAuthors } from "../../lib/authors";
import type { AcademicVenue, LibraryLayout, SortDir, SortField, UserDocument } from "../../types/library";
import type { PinnedContext } from "./LibraryPicksSection";
import { isPickNavId } from "../../lib/libraryPicks";
import { prefetchDocPane } from "../../lib/prefetch";
import { useColumnWidths } from "../../lib/columnWidths";
import { ColumnResizeHandle } from "./ColumnResizeHandle";
import { IconReadLater } from "./icons";
import { displayVenue, fileBadge, itemTypeLabel, kindNote, untypedLabel } from "../../lib/workKind";
import { filingsOf, isUnfiled } from "../../lib/libraryScope";
import { getCollectionColor } from "../../lib/collectionColors";

/**
 * Marks where the active query occurs in a string, so a row says *why* it is
 * a result without the reader re-reading it. Each whitespace-separated term is
 * matched case-insensitively; terms shorter than two characters are ignored so
 * a stray "a" does not paint every row.
 */
function Highlight({ text, query }: { text: string; query?: string }) {
  const terms = (query ?? "").trim().split(/\s+/).filter((t) => t.length >= 2);
  if (terms.length === 0) return <>{text}</>;
  const re = new RegExp(`(${terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|")})`, "gi");
  const parts = text.split(re);
  return (
    <>
      {parts.map((part, i) => (i % 2 === 1 ? <mark key={i} className="lib-hl">{part}</mark> : part))}
    </>
  );
}

/** Sort fields that have no column of their own, named for the header note. */
const SORT_NOTE: Partial<Record<SortField, string>> = {
  created: "recently added",
  relevance: "by best match",
};

/** 1234 → "1.2k": a count in a row's byline is a magnitude, not a figure. */
function compactCount(n: number): string {
  if (n < 1000) return String(n);
  if (n < 10000) return `${(n / 1000).toFixed(1).replace(/\.0$/, "")}k`;
  if (n < 1_000_000) return `${Math.round(n / 1000)}k`;
  return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`;
}

function IconPeople() {
  return (
    <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
      <path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" /><circle cx="9" cy="7" r="4" />
      <path d="M23 21v-2a4 4 0 0 0-3-3.87" /><path d="M16 3.13a4 4 0 0 1 0 7.75" />
    </svg>
  );
}

/**
 * Says why a row is in the results when the query is not in its title — an
 * author, a venue, a note, a highlighted passage. Only papers found some other
 * way carry one: on a title match the reader can already see the answer.
 */
function MatchBadge({ fields }: { fields: MatchField[] }) {
  if (fields.length === 0) return null;
  const labels = fields.map((f) => MATCH_FIELD_LABEL[f]);
  return (
    <span
      className="lib-card__match"
      title={`Matched in ${labels.join(", ")}`}
      aria-label={`Matched in ${labels.join(", ")}`}
    >
      <svg width="9" height="9" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <circle cx="11" cy="11" r="7" /><line x1="20" y1="20" x2="16" y2="16" />
      </svg>
      {labels[0]}
      {labels.length > 1 && <span className="lib-card__match-more">+{labels.length - 1}</span>}
    </span>
  );
}

interface DocumentCardListProps {
  documents: UserDocument[];
  filteredDocs: UserDocument[];
  /** The slice actually rendered. The list grows as it is scrolled, so this is
   *  a prefix of `filteredDocs`, never a page cut out of the middle of it. */
  visibleDocs: UserDocument[];
  hasActiveImports: boolean;
  /** A new account's example shelf is still arriving: the progress view
   *  stands in for the list until every paper is in. */
  exampleArriving?: boolean;
  collections: string[];
  selectedDocId: string | null;
  focusedDocId: string | null;
  sharedDocOwners?: Map<string, string>;
  /** Papers to mark as new: never opened by the reader. Decided upstream (see
   *  lib/newPapers.ts) so the list only has to ask whether a row is in it. */
  newDocIds?: Set<string>;
  /** More rows are waiting behind the ones rendered. */
  hasMore: boolean;
  /** Reveal the next batch as the end of the list scrolls near (default).
   *  Off when something follows the list that the reader must be able to
   *  reach — a search's other sections — so the list ends on "Show more". */
  autoLoadMore?: boolean;
  /** Reveal the next batch. Called when the end of the list comes into view,
   *  and from the "show more" button that backs the observer up. */
  onLoadMore: () => void;
  /** Size of the whole result set, for the "N of M" footer. */
  totalCount: number;
  onCardClick: (docId: string, mods: MultiSelectMods) => void;
  onCardDoubleClick?: (docId: string) => void;
  /** `toggle`: the row's ⋯ button, which closes the menu it opened. */
  onCardContextMenu: (e: React.MouseEvent, docId: string, toggle?: boolean) => void;
  /** A row was held on a touchscreen: start (or extend) a selection with it.
   *  Returns false when the row cannot be selected, and the row shakes. */
  onCardLongPress?: (docId: string) => boolean;
  onUploadClick: () => void;
  /** Opens the importer on its Zotero tab, from the first-run call to action.
   *  Omitted from it when absent. */
  onImportZoteroClick?: () => void;
  /** Files chosen from the first-run drop target: opens the importer with them. */
  onFilesPicked?: (files: File[]) => void;
  /** A paper was queued from the first-run link field. */
  onLinkImported?: () => void;
  /** `viaSwipe`: the row itself did it (its swipe or its read-later toggle) and already
   *  showed it in place, so no toast repeats the news. */
  onToggleReadLater?: (docId: string, on: boolean, opts?: { viaSwipe?: boolean }) => void;
  /** A row is being dragged out of the list, to be dropped on a collection in
   *  the sidebar's tree. Absent on the shared/read-only presentations, where
   *  there is nothing to re-file. */
  onDocDragStart?: (docId: string, e: React.DragEvent) => void;
  onDocDragEnd?: () => void;
  onViewAllReadLater?: () => void;
  onOpenAuthor?: (name: string, doi?: string) => void;
  filterCollection?: string;
  /** Split the list into "Read later" and "All documents". Off while a query
   *  is active, so grouping does not override the search's order. */
  showSections?: boolean;
  bulkMode?: boolean;
  bulkSelected?: Set<string>;
  density?: "comfortable" | "compact";
  /** "table" lays the same rows out as aligned columns, as desktop always
   *  does; "rows" is the phone's one-column row, where columns cannot hold. */
  layout?: LibraryLayout;
  /** Columns the reader chose. Which of them fit is decided here, from the
   *  list's measured width. */
  columns?: ColumnId[];
  /** Reports the chosen columns that had to be dropped for want of room, so
   *  the column menu can say so instead of appearing to have lost them. */
  onColumnFitChange?: (hidden: ColumnId[]) => void;
  /** Per-document: where the active query landed, when it was not the title.
   *  Drives the small "why is this here" badge on the row. */
  matchFields?: Map<string, MatchField[]>;
  sortField?: SortField;
  sortDir?: SortDir;
  /** Clears the query and facets (not the shelf), from the no-results state. */
  onClearFilters?: () => void;
  /** Whether a query or any facet is narrowing the list. Without one, an empty
   *  list is an empty shelf, and says so rather than blaming filters. */
  filtersActive?: boolean;
  /** Taxonomy venues, for the short form of a venue in the table. */
  taxonomyVenues?: AcademicVenue[];
  /** The active query, highlighted in titles. */
  searchQuery?: string;
  /** Column-header click. Same field toggles direction; a new field adopts the
   *  sensible default for its type (text ascending, numbers descending). */
  onSortColumn?: (field: SortField) => void;
  isLoading?: boolean;
  /** Set when the library could not be fetched. Takes precedence over the
   *  empty states: a failed request must never read as "you have no papers". */
  loadError?: string;
  onRetryLoad?: () => void;
  /** Rows pinned above the papers that are not papers (discovery's picks).
   *  Rendered inside the list so they share its grid, its keyboard cursor and
   *  its swipe gesture; the list says how it is laid out and the slot draws. */
  pinned?: {
    render: (ctx: PinnedContext) => React.ReactNode;
    /** A full leading swipe on a pinned row (by its nav id). */
    onSwipeLeading?: (navId: string) => void;
  };
}

// Keep the card mounted long enough for the browser's native dblclick event
// to arrive before opening the normal detail pane. This matters on the narrow
// layout, where the first click's drawer would otherwise cover the card.
const DOUBLE_CLICK_DELAY_MS = 350;
const HOVER_PREFETCH_DWELL_MS = 150;

function useHoverIntent(onIntent: (id: string) => void) {
  const timer = React.useRef<number | undefined>(undefined);
  const cancel = React.useCallback(() => { window.clearTimeout(timer.current); }, []);
  const start = React.useCallback((id: string) => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => onIntent(id), HOVER_PREFETCH_DWELL_MS);
  }, [onIntent]);
  React.useEffect(() => cancel, [cancel]);
  return { start, cancel };
}

// The list's last measured width, kept across mounts (memory) and reloads
// (localStorage), so a fresh list picks its columns right the first time.
// 0 means unknown: fitColumns then shows every chosen column until measured.
const LIST_WIDTH_KEY = "library.listWidth";
let lastListWidth = 0;
function readLastListWidth(): number {
  if (lastListWidth > 0) return lastListWidth;
  try {
    const stored = Number(localStorage.getItem(LIST_WIDTH_KEY));
    if (Number.isFinite(stored) && stored > 0) lastListWidth = stored;
  } catch { /* storage blocked: measure on mount */ }
  return lastListWidth;
}
function rememberListWidth(width: number): void {
  if (Math.round(width) === Math.round(lastListWidth)) return;
  lastListWidth = width;
  try { localStorage.setItem(LIST_WIDTH_KEY, String(Math.round(width))); } catch { /* memory only */ }
}

/** What an empty shelf says when nothing is filtering it: the shelf is
 *  empty, and how papers get onto it. */
function emptyShelfCopy(scope: string): { title: string; hint: string; canAdd: boolean } {
  if (scope === "__uncategorized") {
    return { title: "No unfiled papers", hint: "Every paper is in a collection.", canAdd: false };
  }
  if (scope === "__readlater") {
    return { title: "Nothing to read later", hint: "Save a paper for later from its menu, or swipe its row.", canAdd: false };
  }
  if (scope === "__archive") {
    return { title: "Nothing archived", hint: "Archive a collection from its menu to keep it out of chat and discovery.", canAdd: false };
  }
  if (!scope) {
    return { title: "Nothing to show here", hint: "Papers in archived collections are listed under Archive.", canAdd: true };
  }
  if (scope.startsWith("shared:")) {
    return { title: "This shared collection is empty", hint: "Papers added to it by anyone it is shared with appear here.", canAdd: false };
  }
  return { title: "This collection is empty", hint: "Drag papers here from the library, or add new ones.", canAdd: true };
}

export default function DocumentCardList({
  documents, filteredDocs, visibleDocs, hasActiveImports, exampleArriving, collections,
  selectedDocId, focusedDocId, sharedDocOwners, newDocIds,
  hasMore, autoLoadMore = true, onLoadMore, totalCount,
  onCardClick, onCardDoubleClick, onCardContextMenu, onCardLongPress, onUploadClick, onImportZoteroClick, onFilesPicked, onLinkImported,
  onToggleReadLater, onViewAllReadLater, onOpenAuthor, filterCollection,
  onDocDragStart, onDocDragEnd,
  showSections: showSectionsProp,
  bulkMode = false, bulkSelected = new Set(), density = "comfortable", isLoading = false,
  layout = "rows", sortField = "created", sortDir = "desc", onSortColumn,
  columns = DEFAULT_COLUMNS, onColumnFitChange, matchFields,
  taxonomyVenues, searchQuery, onClearFilters, filtersActive = true,
  loadError = "", onRetryLoad, pinned,
}: DocumentCardListProps) {

  // Roving tabindex: exactly one card is in the tab order (the j/k cursor,
  // else the open paper, else the first row), so Tab enters the list once and
  // the shortcuts take over. LibraryPage moves DOM focus with the cursor so
  // assistive tech announces each row.
  const cursorDocId = focusedDocId ?? selectedDocId ?? visibleDocs[0]?.id ?? null;

  // ── Table layout: columns are decided from the list's real width ──────
  // The docked detail pane takes much of the window, so the columns follow
  // the list's box, not the viewport. Seeded from the last width seen so the
  // first render usually already has the right columns; the observer's first
  // callback arrives after layout and before paint, so no synchronous
  // measurement is needed.
  const [listWidth, setListWidth] = React.useState(readLastListWidth);
  const listObserver = React.useRef<ResizeObserver | null>(null);
  const attachList = React.useCallback((el: HTMLDivElement | null) => {
    listObserver.current?.disconnect();
    listObserver.current = null;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([entry]) => {
      const width = entry.contentRect.width;
      if (width <= 0) return;
      setListWidth(width);
      rememberListWidth(width);
    });
    ro.observe(el);
    listObserver.current = ro;
  }, []);
  React.useEffect(() => () => listObserver.current?.disconnect(), []);

  // The table is the desktop presentation at every width: the reader's chosen
  // columns are fitted to the measured width, dropping the least important
  // until the rest fit on one line.
  const isTable = layout === "table";
  const [columnWidths, setColumnWidth] = useColumnWidths("lib-column-widths");
  const fit = React.useMemo(
    () => fitColumns(columns, listWidth, bulkMode, columnWidths),
    [columns, listWidth, bulkMode, columnWidths],
  );
  const shows = React.useCallback((id: ColumnId) => fit.visible.includes(id), [fit]);
  // The collection the list is scoped to, when it is a real shelf.
  const scopePath = filterCollection && !filterCollection.startsWith("__") && !filterCollection.startsWith("shared:") ? filterCollection : "";
  // A chip names the shelf by its own name ("Related Work"); its full path is
  // in the cell's tooltip. Inside a parent, a nested shelf is named relative to it.
  const collectionChipLabel = (path: string) => {
    if (scopePath && path.startsWith(`${scopePath}/`)) return path.slice(scopePath.length + 1);
    return path.split("/").pop() || path;
  };
  const gridCols = fit.gridTemplate;

  // Tell the toolbar which chosen columns were dropped, so its column menu can
  // say "no room". Compared by value: the fit is recomputed on every resize
  // tick, most of which change nothing.
  const hiddenKey = fit.hidden.join(",");
  React.useEffect(() => {
    if (!isTable) { onColumnFitChange?.([]); return; }
    onColumnFitChange?.(hiddenKey ? (hiddenKey.split(",") as ColumnId[]) : []);
  }, [hiddenKey, isTable, onColumnFitChange]);

  // ── Lazy loading ─────────────────────────────────────────────────────
  // Coming near the tail of the list reveals the next batch. `rootMargin`
  // reaches a screenful ahead so the rows are there before the scroll arrives.
  const sentinelRef = React.useRef<HTMLDivElement | null>(null);
  const loadMoreRef = React.useRef(onLoadMore);
  loadMoreRef.current = onLoadMore;
  React.useEffect(() => {
    const el = sentinelRef.current;
    if (!el || !hasMore || !autoLoadMore || typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver(
      (entries) => { if (entries.some((en) => en.isIntersecting)) loadMoreRef.current(); },
      { rootMargin: "800px 0px" },
    );
    io.observe(el);
    return () => io.disconnect();
    // `visibleDocs.length` re-arms the observer after each batch: the sentinel
    // stays mounted, so without it a single intersection would load one batch
    // and then sit silently at the bottom.
  }, [hasMore, autoLoadMore, visibleDocs.length]);

  // A sort with no visible column of its own (the default, "recently added",
  // while the Added column is off; or the search's own ranking) is named in
  // words beside the Title head, so the order is never silent.
  const sortColumnShown = sortField === "title" || LIBRARY_COLUMNS.some((c) => c.sort === sortField && shows(c.id));
  const sortNote = !sortColumnShown ? (SORT_NOTE[sortField] ?? null) : null;

  const headCell = (field: SortField | null, label: string, mod: string, note?: React.ReactNode, resizable = false) => (
    <div className={`lib-th lib-th--${mod}${resizable ? " lib-th--resizable" : ""}`}>
      {resizable && <ColumnResizeHandle label={label} onResize={(px) => setColumnWidth(mod, px)} />}
      {field && onSortColumn ? (
        <button
          type="button"
          className={`lib-th__btn${sortField === field ? " lib-th__btn--active" : ""}`}
          onClick={() => onSortColumn(field)}
          aria-sort={sortField === field ? (sortDir === "asc" ? "ascending" : "descending") : undefined}
          title={`Sort by ${label.toLowerCase()}`}
        >
          <span className="lib-th__label">{label}</span>
          <svg className="lib-th__arrow" width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <polyline points={sortField === field && sortDir === "asc" ? "6 15 12 9 18 15" : "6 9 12 15 18 9"} />
          </svg>
        </button>
      ) : (
        <span className="lib-th__label">{label}</span>
      )}
      {note}
    </div>
  );

  const tableHead = (
    <div className="lib-table__head" role="group" aria-label="Sort by column">
      {bulkMode && <div className="lib-th lib-th--select" />}
      {/* A sort with no column of its own (e.g. relevance) is named in words
          beside the Title head. */}
      {headCell("title", "Title", "title",
        sortNote
          ? (
            // Behaves like a column head: the arrow is the direction, and a
            // click flips it. Best match has no direction, so it is a caption.
            sortField !== "relevance" && onSortColumn ? (
              <button
                type="button"
                className="lib-th__btn lib-th__btn--active lib-th__note"
                onClick={() => onSortColumn(sortField)}
                title={`Sorted by ${sortNote}. Click to reverse.`}
              >
                <span className="lib-th__note-prefix">sorted by</span>
                {sortNote}
                <svg className="lib-th__arrow" width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <polyline points={sortDir === "asc" ? "6 15 12 9 18 15" : "6 9 12 15 18 9"} />
                </svg>
              </button>
            ) : (
              <span className="lib-th__note">{sortNote}</span>
            )
          )
          : undefined)}
      {LIBRARY_COLUMNS.filter((c) => shows(c.id)).map((c) => (
        <React.Fragment key={c.id}>{headCell(c.sort ?? null, c.label, c.id, undefined, true)}</React.Fragment>
      ))}
      <div className="lib-th lib-th--actions" />
    </div>
  );

  // Defer single-click open so a follow-up double-click can override and open the PDF directly.
  // Without this, the first click opens the detail pane whose backdrop swallows the second click,
  // and the dblclick event never fires on the card.
  const clickTimerRef = React.useRef<number | null>(null);
  React.useEffect(() => () => { if (clickTimerRef.current !== null) window.clearTimeout(clickTimerRef.current); }, []);
  const noMods: MultiSelectMods = { shiftKey: false, toggleKey: false };
  // Holding a row on a phone starts (or extends) a selection with it. A row
  // that cannot be selected (a paper shared with you) shakes instead.
  const isPhone = useIsPhone();
  const longPressDocId = React.useRef<string | null>(null);
  // When a finger last touched a row: Android follows a hold with a native
  // `contextmenu`, which must not also open the row menu over the selection.
  const lastTouchAt = React.useRef(0);
  const longPress = useLongPress(
    React.useCallback((el: HTMLElement) => {
      const id = longPressDocId.current;
      if (!id || !onCardLongPress) return;
      if (onCardLongPress(id) === false) {
        el.classList.remove("lib-card--refuse");
        void el.offsetWidth;
        el.classList.add("lib-card--refuse");
        window.setTimeout(() => el.classList.remove("lib-card--refuse"), 450);
      }
    }, [onCardLongPress]),
    isPhone && !isTable && !!onCardLongPress,
  );

  // ── Swipe actions (phone) ────────────────────────────────────────────
  // Dragging a row right flags it for later; dragging it left reveals its
  // menu. useRowSwipe binds once to the list, not to each row.
  const swipeEnabled = isPhone && !bulkMode && !isTable;

  // The first time the list is shown on a phone, the top row nudges left to
  // hint that rows can be swiped. Once per browser.
  const [swipeHint, setSwipeHint] = React.useState(false);
  const canHint = swipeEnabled && visibleDocs.length > 0;
  React.useEffect(() => {
    if (!canHint) return;
    let seen = true;
    try { seen = localStorage.getItem("lib-swipe-hint-seen") === "1"; } catch { /* no storage: skip */ }
    if (seen || window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    const start = window.setTimeout(() => setSwipeHint(true), 900);
    const end = window.setTimeout(() => {
      setSwipeHint(false);
      try { localStorage.setItem("lib-swipe-hint-seen", "1"); } catch { /* ignore */ }
    }, 900 + 1600);
    return () => { window.clearTimeout(start); window.clearTimeout(end); };
  }, [canHint]);
  const docsRef = React.useRef(visibleDocs);
  docsRef.current = visibleDocs;
  const pinnedSwipe = pinned?.onSwipeLeading;
  const rowSwipe = useRowSwipe({
    enabled: swipeEnabled,
    // A full leading swipe toggles read later: an action that undoes itself
    // by repeating it, which is safe for a single gesture.
    onLeadingCommit: React.useMemo(() => (onToggleReadLater || pinnedSwipe
      ? (docId: string) => {
        // A pinned row (a discovery pick) has its own leading action.
        if (isPickNavId(docId)) { pinnedSwipe?.(docId); return; }
        const doc = docsRef.current.find((d) => d.id === docId);
        if (doc && onToggleReadLater) onToggleReadLater(docId, !doc.read_later, { viaSwipe: true });
      }
      : undefined), [onToggleReadLater, pinnedSwipe]),
  });

  // Hovering a card prefetches its pane's data, after a short dwell so a
  // pointer passing over the list does not fetch for every row.
  const hoverIntent = useHoverIntent(prefetchDocPane);

  const handleCardClick = (docId: string, e: React.MouseEvent) => {
    // Backstop: the list normally swallows the click that ends a swipe.
    if (rowSwipe.isSuppressingClick()) {
      e.preventDefault();
      e.stopPropagation();
      return;
    }
    const mods = readMultiSelectMods(e);
    // Shift/Ctrl-clicks are selection gestures, never "open the paper", so they
    // bypass the double-click deferral and fire straight away.
    if (mods.shiftKey || mods.toggleKey) {
      if (clickTimerRef.current !== null) { window.clearTimeout(clickTimerRef.current); clickTimerRef.current = null; }
      // A shift-click also drags a text selection across the cards it spans.
      window.getSelection?.()?.removeAllRanges();
      onCardClick(docId, mods);
      return;
    }
    // Desktop opens on the first click (a double-click then only moves the
    // docked pane to its PDF). A phone's first tap raises a sheet that would
    // swallow the second tap, so it waits out the double-click window.
    if (!onCardDoubleClick || bulkMode || !isPhone) { onCardClick(docId, noMods); return; }
    if (clickTimerRef.current !== null) window.clearTimeout(clickTimerRef.current);
    clickTimerRef.current = window.setTimeout(() => { clickTimerRef.current = null; onCardClick(docId, noMods); }, DOUBLE_CLICK_DELAY_MS);
  };
  // One stable ref callback for both the width observer and the swipe
  // listeners, so React does not re-attach them on every render.
  const attachCardList = React.useCallback((el: HTMLDivElement | null) => {
    attachList(el);
    rowSwipe.attach(el);
  }, [attachList, rowSwipe]);

  const handleCardDoubleClick = (docId: string) => {
    if (clickTimerRef.current !== null) { window.clearTimeout(clickTimerRef.current); clickTimerRef.current = null; }
    onCardDoubleClick?.(docId);
  };

  if (loadError && documents.length === 0) {
    return (
      <div className="library-empty library-empty--error" role="alert">
        <p className="library-empty-title">{loadError}</p>
        <p className="library-empty-hint">
          Your papers are still there. This device couldn't reach the server.
        </p>
        {onRetryLoad && (
          <button type="button" className="library-empty__retry" onClick={onRetryLoad}>
            Try again
          </button>
        )}
      </div>
    );
  }

  // The progress view stays up until the example shelf has fully arrived.
  if (exampleArriving) return <FirstImportProgress />;

  if (filteredDocs.length === 0) {
    if (isLoading) {
      return (
        <CardSkeletonList
          layout={layout}
          columns={fit.visible}
          gridTemplate={gridCols}
          bulkMode={bulkMode}
          listRef={attachList}
        />
      );
    }
    if (documents.length === 0) {
      // First-run hero only if there's nothing imported AND nothing importing;
      // while the first papers are on their way, show their progress.
      if (hasActiveImports) return <FirstImportProgress />;
      return (
        <LibraryFirstRun
          onUploadClick={onUploadClick}
          onFilesPicked={onFilesPicked}
          onLinkImported={onLinkImported}
          onImportZoteroClick={onImportZoteroClick}
        />
      );
    }
    if (!filtersActive) {
      const shelf = emptyShelfCopy(filterCollection ?? "");
      return (
        <div className="library-empty">
          <p className="library-empty-title">{shelf.title}</p>
          <p className="library-empty-hint library-empty-hint--prose">{shelf.hint}</p>
          {shelf.canAdd && (
            <button type="button" className="library-empty__action" onClick={onUploadClick}>
              Add papers
            </button>
          )}
        </div>
      );
    }
    return (
      <div className="library-empty">
        <p className="library-empty-title">No matching papers</p>
        <p className="library-empty-hint">
          {searchQuery?.trim()
            ? <>Nothing here matches &ldquo;{searchQuery.trim()}&rdquo;{filterCollection ? " on this shelf" : ""}.</>
            : "Nothing here matches the filters you have on."}
        </p>
        {onClearFilters && (
          <button type="button" className="library-empty__action" onClick={onClearFilters}>
            Clear search and filters
          </button>
        )}
      </div>
    );
  }

  // Split docs into sections when no specific filter is active
  const showSections = showSectionsProp ?? !filterCollection;
  const readLaterDocs = showSections ? visibleDocs.filter((d) => d.read_later) : [];
  const regularDocs = showSections ? visibleDocs.filter((d) => !d.read_later) : visibleDocs;
  // Section header counts reflect the whole result set, not just the rows
  // rendered so far.
  const filteredReadLaterCount = showSections ? filteredDocs.filter((d) => d.read_later).length : 0;
  const filteredRegularCount = showSections ? filteredDocs.filter((d) => !d.read_later).length : 0;

  function renderCard(doc: UserDocument) {
    const documentCollections = filingsOf(doc);
    // Inside a collection every row is in it; the column says where *else*
    // the paper is filed (nested shelves by their own name).
    const otherCollections = scopePath ? documentCollections.filter((p) => p !== scopePath) : documentCollections;
    const isSelected = selectedDocId === doc.id;
    const isFocused = !isSelected && focusedDocId === doc.id;
    const sharedBy = sharedDocOwners?.get(doc.id);
    const isBulkSelected = bulkSelected.has(doc.id);
    const isOwnDoc = !sharedBy;
    // No extracted title at all: the row would otherwise show a raw filename and
    // read as a parse failure. Treat it as an explicit "needs details" state and
    // present the filename as a quiet machine string, not a display title.
    const noTitle = !doc.description || !doc.description.trim();
    const titleText = noTitle ? doc.file_name.replace(/\.pdf$/i, "") : doc.description;
    const noPdf = fileBadge(doc);
    // A web page shows the site it is on, or its host when the site is unnamed.
    const venue = displayVenue(doc);
    // A standard by "3GPP" issued by 3GPP says it once on a byline.
    const bylineVenue = venue && venue.trim().toLowerCase() !== (doc.authors ?? "").trim().toLowerCase() ? venue : "";
    // A count only means something once it has actually been fetched: without
    // the timestamp, `0` is "we never asked", not "nobody cites this".
    const showCitations = !!doc.citation_count_fetched_at && (doc.citation_count ?? 0) > 0;
    // A paper with no title and no bibliographic facts has nothing to show on
    // the meta line; say so rather than leaving the row's third line blank.
    // An imported entry whose PDF is still being processed is not missing
    // anything yet: the PDF may well bring the title and details with it.
    const importing = !!noPdf?.pending;
    const needsDetails = noTitle && !venue && !doc.pub_year && !importing;
    const hasMeta = !!venue || !!doc.pub_year || showCitations || needsDetails;
    // ISO, so a column of dates lines up and reads as one scale rather than as
    // a ragged list of localised month names.
    const added = doc.created_at ? new Date(doc.created_at) : null;
    const addedOn = added && !Number.isNaN(added.getTime()) ? added.toISOString().slice(0, 10) : "";
    const addedTitle = added && !Number.isNaN(added.getTime()) ? added.toLocaleString() : "";
    // Why this row is in the results when the query is nowhere in its title.
    const matched = matchFields?.get(doc.id) ?? [];
    // Never opened by the reader: the title is set in bold, like an unread
    // message. Opening the paper clears it (see lib/newPapers.ts).
    const isNew = !!newDocIds?.has(doc.id);
    const titleClass = `lib-card__title${noTitle ? " lib-card__title--untitled" : ""}${isNew ? " lib-card__title--new" : ""}`;
    // Anything that is not a paper is named in the tooltip ("… — Report");
    // the Type column and filter say it on screen.
    const kind = kindNote(doc);
    const tipNotes = [kind, isNew ? "not opened yet" : ""].filter(Boolean).join(", ");
    const titleTip = `${noTitle ? doc.file_name : doc.description}${tipNotes ? ` (${tipNotes})` : ""}`;

    const card = (
      <div
        key={doc.id}
        data-doc-id={doc.id}
        // Dragging onto a sidebar collection files the paper; only the
        // reader's own papers can move. A paper whose PDF is still processing
        // is inert: no drag, menu, selection, swipe or opening.
        draggable={!!onDocDragStart && isOwnDoc && !importing}
        onDragStart={onDocDragStart && !importing ? (e) => onDocDragStart(doc.id, e) : undefined}
        onDragEnd={onDocDragEnd}
        className={`lib-card${isSelected ? " lib-card--selected" : ""}${isFocused ? " lib-card--focused" : ""}${sharedBy ? " lib-card--shared" : ""}${isBulkSelected ? " lib-card--bulk-selected" : ""}${bulkMode && !isOwnDoc ? " lib-card--bulk-disabled" : ""}${doc.read_later ? " lib-card--readlater" : ""}${isPhone && !isTable ? " lib-card--phone" : ""}${justArrived(doc.id) ? " lib-card--arrived" : ""}${importing ? " lib-card--importing" : ""}`}
        tabIndex={doc.id === cursorDocId ? 0 : -1}
        aria-disabled={importing || undefined}
        data-swipe-ignore={importing ? "" : undefined}
        aria-label={isNew ? `${titleText}, not opened yet` : titleText}
        onClick={(e) => { if (!importing) handleCardClick(doc.id, e); }}
        onPointerEnter={(e) => { if (e.pointerType === "mouse" && !bulkMode && !importing && doc.id !== selectedDocId) hoverIntent.start(doc.id); }}
        onPointerLeave={hoverIntent.cancel}
        onMouseDown={(e) => { if (e.shiftKey) e.preventDefault(); }}
        onDoubleClick={onCardDoubleClick && !bulkMode && !importing ? () => handleCardDoubleClick(doc.id) : undefined}
        onContextMenu={(e) => {
          if (bulkMode) return;
          e.preventDefault();
          if (importing) return;
          if (isPhone && Date.now() - lastTouchAt.current < 1500) return;
          onCardContextMenu(e, doc.id);
        }}
        {...longPress}
        onTouchStartCapture={() => { longPressDocId.current = doc.id; lastTouchAt.current = Date.now(); }}
        onKeyDown={(e) => {
          // Only when the card itself has focus — a link or checkbox inside it
          // owns its own keys.
          if (e.target !== e.currentTarget) return;
          if (e.key !== "Enter" && e.key !== " ") return;
          e.preventDefault();
          if (importing) { e.stopPropagation(); return; }
          // The page-level handler also acts on Enter; one open is enough.
          e.stopPropagation();
          onCardClick(doc.id, noMods);
        }}
      >
        {isTable ? (
          <>
            {bulkMode && (
              <div className="lib-cell lib-cell--select">
                {isOwnDoc && !importing && (
                  <span className="lib-card__bulk-check" onClick={(e) => { e.stopPropagation(); onCardClick(doc.id, readMultiSelectMods(e)); }}>
                    <input type="checkbox" readOnly checked={isBulkSelected} tabIndex={-1} aria-label={`Select "${doc.description || doc.file_name}"`} />
                  </span>
                )}
              </div>
            )}

            {/* Title cell: one clipped line, so the grid stays aligned; the
                full title is in the tooltip and the detail pane. */}
            <div className="lib-cell lib-cell--title">
              <span className={titleClass} title={titleTip}>
                <Highlight text={titleText} query={searchQuery} />
              </span>
              {isNew && <span className="lib-card__needs-details lib-card__new-tag" title="You haven't opened this yet">New</span>}
              {needsDetails
                ? <span className="lib-card__needs-details">Needs details</span>
                : noTitle && !importing && <span className="lib-card__needs-details lib-card__needs-details--quiet" title="No title was found in this PDF, so its file name is shown">No title</span>}
              {noPdf && <span className={`lib-card__needs-details lib-card__needs-details--quiet${noPdf.pending ? " lib-card__needs-details--pending" : ""}`} title={noPdf.title}>{noPdf.label}</span>}
              {doc.retraction && <span className="lib-card__needs-details lib-card__retracted" title={retractionTitle(doc.retraction)}>{retractionBadge(doc.retraction.status)}</span>}
              {doc.embedding_skipped === "ai_credits" && <span className="lib-card__needs-details" title="Added while your AI credits were used up: readable now, and added to search, chat and summaries once your credits allow">Not indexed yet</span>}
              {!shows("tags") && doc.tags?.length > 0 && (
                // A dot per tag in its own colour, named in the tooltip: names
                // would be squeezed unreadable by the title.
                <span
                  className="lib-card__tag-dots"
                  role="img"
                  aria-label={`Tags: ${doc.tags.map((t) => t.name).join(", ")}`}
                  title={`Tags: ${doc.tags.map((t) => t.name).join(", ")}`}
                >
                  {doc.tags.slice(0, 3).map((t) => (
                    <span key={t.id} className="lib-card__tag-dot" style={t.color ? ({ "--tag-col": t.color } as React.CSSProperties) : undefined} />
                  ))}
                  {doc.tags.length > 3 && <span className="lib-card__tag-dots-more">+{doc.tags.length - 3}</span>}
                </span>
              )}
              <MatchBadge fields={matched} />
            </div>

            {shows("authors") && (
              <div className="lib-cell lib-cell--authors">
                {doc.authors
                  ? (
                    // "Seto et al."; the full list is in the tooltip and pane.
                    <span className="lib-card__authors" title={splitAuthors(doc.authors).join(", ")}>
                      <AuthorLinks authors={doc.authors} doi={doc.doi} max={splitAuthors(doc.authors).length === 2 ? 2 : 1} onAuthorClick={onOpenAuthor} familyOnly literal={literalNames(doc.creators)} />
                    </span>
                  )
                  : <span className="lib-cell__empty" aria-hidden="true">—</span>}
              </div>
            )}

            {shows("venue") && (
              <div className="lib-cell lib-cell--venue">
                {venue
                  ? <span className="lib-card__venue" title={venue}>{shortVenueLabel(venue, taxonomyVenues)}</span>
                  : <span className="lib-cell__empty" aria-hidden="true">—</span>}
              </div>
            )}

            {shows("type") && (
              <div className="lib-cell lib-cell--type">
                <span className="lib-card__type">{itemTypeLabel(doc.item_type) || untypedLabel(doc)}</span>
              </div>
            )}

            {shows("year") && (
              <div className="lib-cell lib-cell--year">
                {doc.pub_year
                  ? <span className="lib-card__year">{doc.pub_year}</span>
                  : <span className="lib-cell__empty" aria-hidden="true">—</span>}
              </div>
            )}

            {shows("cites") && (
              <div className="lib-cell lib-cell--cites">
                {showCitations
                  ? <span className="lib-card__cites" title={`Cited by ${doc.citation_count?.toLocaleString()} ${doc.citation_count === 1 ? "paper" : "papers"}`}>{doc.citation_count?.toLocaleString()}</span>
                  : <span className="lib-cell__empty" aria-hidden="true">—</span>}
              </div>
            )}

            {shows("tags") && (
              <div className="lib-cell lib-cell--tags">
                {doc.tags?.length > 0 ? (
                  <span className="lib-card__tags">
                    {doc.tags.slice(0, 2).map((t) => <span key={t.id} className="lib-card__tag" style={t.color ? ({ "--tag-col": t.color } as React.CSSProperties) : undefined}><span className="lib-card__tag-label">{t.name}</span></span>)}
                    {doc.tags.length > 2 && <span className="lib-card__tag lib-card__tag--more">+{doc.tags.length - 2}</span>}
                  </span>
                ) : <span className="lib-cell__empty" aria-hidden="true">—</span>}
              </div>
            )}

            {shows("collection") && (
              <div className="lib-cell lib-cell--collection">
                {otherCollections.length > 0 ? (
                  <span className="lib-card__collection" title={otherCollections.join("\n")}>
                    {otherCollections.slice(0, 2).map((path) => {
                      return (
                        <span key={path} className="lib-card__collection-chip">
                          <span className="lib-card__collection-label">{collectionChipLabel(path)}</span>
                        </span>
                      );
                    })}
                    {otherCollections.length > 2 && <span className="lib-card__collection-more">+{otherCollections.length - 2}</span>}
                  </span>
                ) : isUnfiled(doc)
                  ? <span className="lib-cell__unfiled">Unfiled</span>
                  : <span className="lib-cell__empty" aria-hidden="true">—</span>}
              </div>
            )}

            {shows("added") && (
              <div className="lib-cell lib-cell--added">
                {addedOn
                  ? <span className="lib-card__added" title={`Added ${addedTitle}`}>{addedOn}</span>
                  : <span className="lib-cell__empty" aria-hidden="true">—</span>}
              </div>
            )}

            {/* Actions: the row menu and the read-later flag, both hidden until
                the row is hovered or focused (the flag also shows when set). */}
            <div className="lib-cell lib-cell--actions">
              {sharedBy && <span className="lib-card__shared-icon" title={`Shared by ${sharedBy}`}><IconPeople /></span>}
              {!bulkMode && !importing && (
                <button
                  type="button"
                  className="lib-card__rowmenu-btn"
                  title="More actions"
                  aria-label={`More actions for ${titleText}`}
                  aria-haspopup="menu"
                  data-card-menu-trigger
                  onClick={(e) => {
                    e.stopPropagation();
                    // Anchored under the button rather than at the pointer.
                    const r = e.currentTarget.getBoundingClientRect();
                    onCardContextMenu(
                      { clientX: r.left, clientY: r.bottom + 4, preventDefault() {}, stopPropagation() {} } as React.MouseEvent,
                      doc.id,
                      true,
                    );
                  }}
                >
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                    <circle cx="12" cy="5" r="1.6" /><circle cx="12" cy="12" r="1.6" /><circle cx="12" cy="19" r="1.6" />
                  </svg>
                </button>
              )}
              {onToggleReadLater && !bulkMode && !importing && (
                <button
                  type="button"
                  className={`lib-card__readlater-btn${doc.read_later ? " lib-card__readlater-btn--active" : ""}`}
                  title={doc.read_later ? "Remove from read later" : "Add to read later"}
                  aria-label={doc.read_later ? "Remove from read later" : "Add to read later"}
                  aria-pressed={doc.read_later}
                  onClick={(e) => { e.stopPropagation(); onToggleReadLater(doc.id, !doc.read_later); }}
                >
                  <IconReadLater filled={doc.read_later} size={12} />
                </button>
              )}
            </div>
          </>
        ) : (
          /* The phone row: one column. The checkbox leads, the read-later
             toggle sits top-right on the title's first line, and collections
             and tags share one chip row that only renders when non-empty. */
          <>
            {bulkMode && (
              <span
                className={`lib-card__bulk-check lib-card__bulk-check--lead${isOwnDoc && !importing ? "" : " lib-card__bulk-check--off"}`}
                onClick={(e) => { e.stopPropagation(); if (isOwnDoc && !importing) onCardClick(doc.id, readMultiSelectMods(e)); }}
              >
                <input type="checkbox" readOnly checked={isBulkSelected} disabled={!isOwnDoc || importing} tabIndex={-1} aria-label={`Select "${doc.description || doc.file_name}"`} />
              </span>
            )}
            <div className="lib-card__body">
              <div className="lib-card__head">
                {/* Unread is a dot in the gutter, as in a phone mail list. */}
                {isNew && <span className="lib-card__unread-dot" role="img" aria-label="New, not opened yet" />}
                <div className={titleClass} title={titleTip}>
                  {titleText}
                  {noPdf && <span className={`lib-card__needs-details lib-card__needs-details--quiet${noPdf.pending ? " lib-card__needs-details--pending" : ""}`} title={noPdf.title}>{noPdf.label}</span>}
              {doc.retraction && <span className="lib-card__needs-details lib-card__retracted" title={retractionTitle(doc.retraction)}>{retractionBadge(doc.retraction.status)}</span>}
              {doc.embedding_skipped === "ai_credits" && <span className="lib-card__needs-details" title="Added while your AI credits were used up: readable now, and added to search, chat and summaries once your credits allow">Not indexed yet</span>}
                  <MatchBadge fields={matched} />
                </div>
                {sharedBy && <span className="lib-card__shared-icon" title={`Shared by ${sharedBy}`}><IconPeople /></span>}
                {onToggleReadLater && !bulkMode && !importing && (
                  <button
                    type="button"
                    className={`lib-card__readlater-btn${doc.read_later ? " lib-card__readlater-btn--active" : ""}`}
                    title={doc.read_later ? "Remove from read later" : "Add to read later"}
                    aria-label={doc.read_later ? "Remove from read later" : "Add to read later"}
                    aria-pressed={doc.read_later}
                    // The icon change is the feedback, so no toast (as for
                    // the swipe).
                    onClick={(e) => { e.stopPropagation(); onToggleReadLater(doc.id, !doc.read_later, { viaSwipe: true }); }}
                  >
                    <IconReadLater filled={doc.read_later} size={16} />
                  </button>
                )}
              </div>
              {/* One line of facts: who, where, when. Authors are plain text
                  on a phone (too small a target inside the row); the detail
                  sheet links them. */}
              {(doc.authors || hasMeta) && (
                <div className="lib-card__meta lib-card__byline">
                  <span className="lib-card__facts">
                    {doc.authors && <span className="lib-card__authors" title={doc.authors}>{shortAuthors(doc.authors, literalNames(doc.creators))}</span>}
                    {doc.authors && (bylineVenue || doc.pub_year) && <span className="lib-card__meta-dot" aria-hidden="true">·</span>}
                    {bylineVenue && <span className="lib-card__venue">{bylineVenue}</span>}
                    {bylineVenue && doc.pub_year && <span className="lib-card__meta-dot" aria-hidden="true">·</span>}
                    {doc.pub_year && <span className="lib-card__year">{doc.pub_year}</span>}
                    {showCitations && <span className="lib-card__meta-dot" aria-hidden="true">·</span>}
                    {showCitations && (
                      <span className="lib-card__cites" aria-label={`${doc.citation_count?.toLocaleString()} citations`}>
                        <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M7 17l10-10M9 7h8v8" /></svg>
                        {compactCount(doc.citation_count ?? 0)}
                      </span>
                    )}
                    {needsDetails && <span className="lib-card__needs-details">Needs details</span>}
                  </span>
                </div>
              )}
              {(otherCollections.length > 0 || doc.tags?.length > 0) && (
                <div className="lib-card__chips">
                  {otherCollections.slice(0, 1).map((path) => (
                    <span key={path} className="lib-card__collection-chip" title={otherCollections.join("\n")} style={{ "--col": getCollectionColor(path, collections).solid } as React.CSSProperties}>
                      <span className="lib-card__collection-label">{collectionChipLabel(path)}</span>
                    </span>
                  ))}
                  {otherCollections.length > 1 && <span className="lib-card__chip-more">+{otherCollections.length - 1}</span>}
                  {doc.tags?.slice(0, 2).map((t) => <span key={t.id} className="lib-card__tag" style={t.color ? ({ "--tag-col": t.color } as React.CSSProperties) : undefined}><span className="lib-card__tag-label">{t.name}</span></span>)}
                  {doc.tags?.length > 2 && <span className="lib-card__chip-more">+{doc.tags.length - 2}</span>}
                </div>
              )}
            </div>
          </>
        )}
      </div>
    );

    // Without swipe the row is unwrapped, so the `.lib-card + .lib-card`
    // hairlines and the table grid apply to the rows directly.
    if (!swipeEnabled) return card;

    return (
      <div
        key={doc.id}
        className={`lib-card-swipe-shell${swipeHint && doc.id === visibleDocs[0]?.id ? " lib-card-swipe-shell--hint" : ""}`}
        data-swipe-row-id={doc.id}
        data-swipe-leading={onToggleReadLater ? "true" : "false"}
      >
        {/* The trays sit beside the row, not under it, so nothing shows
            through a row with a transparent background. */}
        <div className="lib-card-swipe-track">
          {/* Leading edge (pull right): read later, the one reversible action
              a full swipe may commit by itself. */}
          {onToggleReadLater && (
            <div className="lib-card-swipe-actions lib-card-swipe-actions--leading" aria-hidden="true">
              <button
                type="button"
                tabIndex={-1}
                className="lib-card-swipe-hit"
                aria-label={doc.read_later ? "Remove from read later" : "Add to read later"}
                onClick={() => { rowSwipe.close(); onToggleReadLater(doc.id, !doc.read_later, { viaSwipe: true }); }}
              />
              <span className="lib-card-swipe-action" aria-hidden="true">
                <IconReadLater filled={!doc.read_later} />
                <span>{doc.read_later ? "Unflag" : "Read later"}</span>
              </span>
            </div>
          )}
          {card}
          {/* Trailing edge (pull left): one button to the row menu, so delete
              is never a single gesture away. */}
          <div className="lib-card-swipe-actions lib-card-swipe-actions--trailing" aria-hidden="true">
            <button
              type="button"
              tabIndex={-1}
              className="lib-card-swipe-hit"
              aria-haspopup="menu"
              aria-label={`More actions for ${titleText}`}
              onClick={(e) => {
                // The phone menu is a sheet and ignores the anchor; pass the
                // row's box anyway.
                const r = (e.currentTarget.closest(".lib-card-swipe-shell") ?? e.currentTarget).getBoundingClientRect();
                rowSwipe.close();
                onCardContextMenu(
                  { clientX: r.left, clientY: r.bottom + 4, preventDefault() {}, stopPropagation() {} } as React.MouseEvent,
                  doc.id,
                );
              }}
            />
            <span className="lib-card-swipe-action" aria-hidden="true">
              <svg viewBox="0 0 24 24" fill="currentColor"><circle cx="12" cy="5" r="1.9" /><circle cx="12" cy="12" r="1.9" /><circle cx="12" cy="19" r="1.9" /></svg>
              <span>More</span>
            </span>
          </div>
        </div>
      </div>
    );
  }

  return (
    <>
      <div
        ref={attachCardList}
        className={`lib-card-list${density === "compact" ? " lib-card-list--compact" : ""}${isTable ? " lib-card-list--table" : ""}${bulkMode ? " lib-card-list--bulk" : ""}`}
        data-nav-zone="paper-list"
        style={isTable ? ({ "--lib-cols": gridCols } as React.CSSProperties) : undefined}
      >
        {isTable && tableHead}
        {pinned?.render({
          isTable,
          isPhone,
          swipeEnabled,
          shows,
          density,
          cursorId: focusedDocId ?? selectedDocId,
          closeSwipe: rowSwipe.close,
          isSuppressingClick: rowSwipe.isSuppressingClick,
        })}
        {showSections ? (
          <>
            {readLaterDocs.length > 0 && (
              <div className="lib-section lib-section--readlater">
                <div className="lib-section-header">
                  <IconReadLater filled size={13} className="lib-section-header__bookmark" />
                  <span className="lib-section-header__title">Read later</span>
                  <span className="lib-section-header__count">{filteredReadLaterCount}</span>
                  {onViewAllReadLater && filteredReadLaterCount > readLaterDocs.length && (
                    <button className="lib-section-header__viewall" onClick={(e) => { e.stopPropagation(); onViewAllReadLater(); }}>
                      View all
                    </button>
                  )}
                </div>
                {readLaterDocs.map(renderCard)}
              </div>
            )}

            {regularDocs.length > 0 && (
              <div className="lib-section">
                {readLaterDocs.length > 0 && (
                  <div className="lib-section-header lib-section-header--plain">
                    <span className="lib-section-header__title">All papers</span>
                    <span className="lib-section-header__count">{filteredRegularCount}</span>
                  </div>
                )}
                {regularDocs.map(renderCard)}
              </div>
            )}
          </>
        ) : (
          /* Active filter — flat list, no section grouping */
          visibleDocs.map(renderCard)
        )}
      </div>

      {/* The sentinel for lazy loading; the button is the fallback without an
          observer, or when the list is too short to scroll. */}
      {hasMore && (
        <div className="lib-list-end" ref={sentinelRef}>
          <button type="button" className="lib-list-end__more" onClick={onLoadMore}>
            Show more
          </button>
          <span className="lib-list-end__count" aria-live="polite">
            {visibleDocs.length} of {totalCount}
          </span>
        </div>
      )}
      {/* The whole shelf is on screen: say so at the bottom of a long list. */}
      {!hasMore && totalCount > 0 && visibleDocs.length > 12 && (
        <div className="lib-list-end lib-list-end--done">
          <BrandMark className="lib-list-end__mark" small />
          <span className="lib-list-end__count">
            {totalCount} {totalCount === 1 ? "paper" : "papers"} · end of library
          </span>
        </div>
      )}
    </>
  );
}
