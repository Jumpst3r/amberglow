import ErrorBoundary from "./ErrorBoundary";
import { displayVenue, kindOf, pdfPending, type WorkKind } from "../lib/workKind";
import { useCallback, useDeferredValue, useEffect, useRef, useState, useMemo } from "react";
import { useExampleOpenRequest, clearExampleOpenRequest } from "../lib/exampleCollection";
import { createPortal } from "react-dom";
import { useLocation, useNavigate } from "react-router-dom";
import { parsePaperLink } from "../lib/paperLink";
import {
  RESTORE_LIBRARY_VIEW, clearLibraryReturn, peekLibraryReturn, registerLibraryViewSource,
  type LibraryReturnView,
} from "../lib/libraryReturn";
import { authFetch } from "../lib/authFetch";
import { setReadLater as apiSetReadLater } from "../lib/readLater";
import { normalizeVenueName, venueMatchesTaxonomyVenue } from "../lib/venueUtils";
import {
  fetchSharedDocuments, fileDocuments, findSharedCollection, flattenSharedCollections, sharedCollectionPath, sharedCollectionSubtreeIDs,
} from "../lib/sharing";
import type { OrganizationAppliedMove, OrganizationApplyResult } from "../types/libraryAssistant";
import { isInputFocused } from "../hooks/useKeyboardShortcuts";
import { applyMultiSelect, TOGGLE_KEY_LABEL, type MultiSelectMods } from "../lib/multiSelect";
import { matchDocument, mergeServerHit, nonTitleFields, type DocMatch, type MatchField } from "../lib/librarySearch";
import { loadColumns, saveColumns, type ColumnId } from "../lib/libraryColumns";
import { newPaperIds } from "../lib/newPapers";
import { onSyncedPref, readSyncedPref, writeSyncedPref } from "../lib/uiPrefs";
import {
  emptyTrash as apiEmptyTrash,
  purgeDocument as apiPurgeDocument,
  restoreDocument as apiRestoreDocument,
} from "../lib/trash";
import UploadPage, { type ImportMode } from "./UploadPage";
import type { UserDocument, Tag, SortField, SortDir, LibraryLayout, LibraryPageProps } from "../types/library";
import { useJobs } from "../hooks/JobsContext";
import { emitStorageChanged } from "../hooks/useStorageUsage";
import { useDeepSearch } from "../hooks/useDeepSearch";
import type { AnnotationHit } from "../hooks/useDeepSearch";
import { matchAuthors } from "../lib/searchAuthors";
import SearchResultSections, { type AbstractMatch } from "./library/SearchResultSections";
import { shortAuthors } from "../lib/authors";
import { useIsPhone } from "../hooks/useMediaQuery";
import { useBackDismiss } from "../hooks/useBackDismiss";
import BulkSelectionActions from "./library/BulkSelectionActions";
import { useSwipeDismiss } from "../hooks/useSwipeDismiss";
import { useDocumentVisible } from "../hooks/usePolling";
import { useTrailingThrottle, useUserEvents, useUserEventsStatus } from "../lib/userEvents";
import { IconOrganize, IconReadLater } from "./library/icons";
import LibraryHeader from "./library/LibraryHeader";
import DocumentCardList from "./library/DocumentCardList";
import TrashPanel from "./library/TrashPanel";
import DocumentDetailPane from "./library/DocumentDetailPane";
import { animateListChange, type ListMotion } from "../lib/viewTransition";
import AuthorDiscoverPanel from "./library/AuthorDiscoverPanel";
import CardContextMenu from "./library/CardContextMenu";
import LibraryAssistantModal from "./library/LibraryAssistantModal";
import MoveToCollectionModal from "./library/MoveToCollectionModal";
import ScopeBreadcrumb from "./library/ScopeBreadcrumb";
import LibraryNextStep from "./library/LibraryNextStep";
import { sortLabel } from "../lib/librarySort";
import { UndoBar, UndoRemaining } from "./library/UndoCountdown";
import { collectionLabel, isInCollection } from "../lib/collectionTree";
import { useLibraryScope, usePublishLibrary } from "../hooks/LibraryScopeContext";
import { PAPER_DRAG_TYPE, filingsOf, isUnfiled, scopeFromSearch, searchWithScope } from "../lib/libraryScope";
import BottomStack from "./BottomStack";
import { useTaxonomyVenues } from "../lib/taxonomyVenues";
import { useLibraryPicks } from "../hooks/useLibraryPicks";
import { discoverFeedUrl, isPickNavId, pickDoiFromNavId, pickKey, pickNavId, pickScope, pickScopeKey, pickShelfLabel, picksHeldIn, type LibraryPick } from "../lib/libraryPicks";
import LibraryPicksSection from "./library/LibraryPicksSection";
import LibraryPickPane from "./library/LibraryPickPane";
import PickContextMenu from "./library/PickContextMenu";
import { rememberLibraryView } from "../lib/libraryReturn";


// ── Helpers ────────────────────────────────────────────────────

function compareDocs(
  a: UserDocument, b: UserDocument, field: SortField, dir: SortDir,
  scores?: Map<string, DocMatch>,
): number {
  let cmp = 0;
  switch (field) {
    // How well each paper answered the query. Only meaningful while one is
    // active; with no scores it is a no-op and the tie-break below decides.
    case "relevance": cmp = (scores?.get(a.id)?.score ?? 0) - (scores?.get(b.id)?.score ?? 0); break;
    case "title":   cmp = (a.description || a.file_name).localeCompare(b.description || b.file_name); break;
    case "authors": cmp = a.authors.localeCompare(b.authors); break;
    case "year":    cmp = (a.pub_year || "").localeCompare(b.pub_year || ""); break;
    case "venue":   cmp = displayVenue(a).localeCompare(displayVenue(b)); break;
    case "collection": cmp = (a.collection || "").localeCompare(b.collection || ""); break;
    // A count that was never fetched is not "0 citations": it sorts below a
    // real zero so an unenriched paper never outranks a measured one.
    case "citations": cmp = (a.citation_count_fetched_at ? (a.citation_count ?? 0) : -1)
                          - (b.citation_count_fetched_at ? (b.citation_count ?? 0) : -1); break;
    case "created": cmp = new Date(a.created_at).getTime() - new Date(b.created_at).getTime(); break;
  }
  return dir === "asc" ? cmp : -cmp;
}

/** How many rows the list starts with, and how many more each time the reader
 *  reaches the end. The list grows as it is scrolled rather than paginating,
 *  so this is a rendering budget rather than a page boundary. */
const DOCS_PER_BATCH = 30;
/** "shared-library" events: the first after a quiet spell re-reads after a
 *  second; a steady stream (a collaborator's backfill or import) folds into
 *  one re-read per 30s. */
const SHARED_EVENT_INTERVAL_MS = 30_000;
const SHARED_EVENT_DELAY_MS = 1_000;
/** A reconnect quicker than this (the proxy closing the stream every couple
 *  of minutes) has no gap worth re-reading the shared lists for. */
const SHARED_GAP_MS = 30_000;

// ── Detail pane width ──────────────────────────────────────────
// The detail sheet is resizable on desktop; the chosen width is remembered.
// Both sides keep a floor: the sheet has a toolbar and a reading measure to
// honour, and the list it covers has to stay a list rather than a strip of
// ellipses.
const DETAIL_W_KEY = "lib-detail-w";
const DETAIL_MIN_W = 340;
const LIST_MIN_W = 420;

function readStoredDetailWidth(): number | null {
  try {
    const v = parseInt(localStorage.getItem(DETAIL_W_KEY) ?? "", 10);
    return Number.isFinite(v) && v >= DETAIL_MIN_W ? v : null;
  } catch { return null; }
}

// True only when a drag carries OS files, so internal element drags (text
// selection, etc.) never trigger the library import overlay.
function dragHasFiles(e: React.DragEvent): boolean {
  return Array.from(e.dataTransfer?.types ?? []).includes("Files");
}

// ── BulkDeleteButton ──────────────────────────────────────────

function BulkDeleteButton({ count, onDelete }: { count: number; onDelete: () => void }) {
  const [confirm, setConfirm] = useState(false);
  if (confirm) {
    return (
      <span className="lib-bulk-bar__delete-confirm">
        Delete {count} paper{count !== 1 ? "s" : ""}?
        <button className="lib-bulk-bar__btn lib-bulk-bar__btn--danger" onClick={onDelete}>Yes, delete</button>
        <button className="lib-bulk-bar__btn" onClick={() => setConfirm(false)}>Cancel</button>
      </span>
    );
  }
  return (
    <button
      className="lib-bulk-bar__btn lib-bulk-bar__btn--danger"
      disabled={count === 0}
      onClick={() => setConfirm(true)}
      title="Delete selected papers"
    >
      <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="3 6 5 6 21 6" /><path d="M19 6l-1 14H6L5 6" /><path d="M10 11v6" /><path d="M14 11v6" /><path d="M9 6V4h6v2" /></svg>
      <span className="lib-bulk-bar__label">Delete</span>
    </button>
  );
}

// ── LibraryPage ───────────────────────────────────────────────

/** Escape closes the paper a click opened. The clicked row still holds focus,
 *  and the key press would make the browser light its keyboard ring, a box
 *  the click never drew. Hide the ring on that row until it loses focus; the
 *  arrow keys move focus on and the next row rings as usual. */
function quietRowFocusRing() {
  const el = document.activeElement;
  if (!(el instanceof HTMLElement) || !el.classList.contains("lib-card")) return;
  el.dataset.quietFocus = "";
  el.addEventListener("blur", () => { delete el.dataset.quietFocus; }, { once: true });
}

export default function LibraryPage({ documents, collections, collectionDetails = [], sharedCollections = [], onDocumentsChange, onCollectionsChange, isLoading = false, loadError = "", onRetryLoad, routeDocId = null, conversationCount = null }: LibraryPageProps) {
  const jobs = useJobs();
  const navigate = useNavigate();
  const location = useLocation();

  // Coming back from the discovery map by its "Back to library" button: the
  // view that was left (lib/libraryReturn) seeds the state below, so the list
  // opens filtered, sorted and scrolled as it was. Read once, at mount.
  const [returnView] = useState<LibraryReturnView | null>(() =>
    (location.state as Record<string, unknown> | null)?.[RESTORE_LIBRARY_VIEW] ? peekLibraryReturn() : null
  );
  // The shelf that view was on. Showing a shelf normally sends the list back
  // to its top; showing this one again is not a new shelf, until the reader
  // picks another.
  const restoredScopeRef = useRef<string | null>(returnView?.scope ?? null);

  // Master-detail. When the library has room, the document detail is a side
  // sheet that slides over the right of the list; below the threshold it
  // becomes the full-viewport drop panel instead. Measured on the container
  // (not the viewport) so the sidebar's pinned/collapsed width is accounted for.
  const rootRef = useRef<HTMLDivElement>(null);
  const [isSplit, setIsSplit] = useState(false);
  const [rootWidth, setRootWidth] = useState(0);
  useEffect(() => {
    const el = rootRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([entry]) => {
      setIsSplit(entry.contentRect.width >= 900);
      setRootWidth(entry.contentRect.width);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // ── The list's own scroll ────────────────────────────────────
  // The scope line and the column heads are pinned to the top of this box, so
  // the only thing that moves is the rows. What is left to say is whether the
  // rows have moved: chrome with content under it casts a shadow, chrome with
  // the top of the list against it does not. One boolean, flipped at the first
  // pixel of scroll, and CSS draws the rest.
  const listColRef = useRef<HTMLDivElement>(null);
  const [listScrolled, setListScrolled] = useState(false);
  const handleListScroll = useCallback((e: React.UIEvent<HTMLDivElement>) => {
    setListScrolled(e.currentTarget.scrollTop > 0);
  }, []);

  // ── Detail pane width ────────────────────────────────────────
  // Null means "no choice made": the sheet keeps the CSS default, a share of
  // the window rather than a fixed number of pixels. Once the reader drags the
  // edge the number they chose wins, clamped so the list is never covered down
  // to uselessness on a smaller window than the one it was set on.
  const [detailWidth, setDetailWidth] = useState<number | null>(readStoredDetailWidth);
  const detailColRef = useRef<HTMLDivElement>(null);
  const clampDetailWidth = useCallback(
    (w: number) => {
      const room = rootWidth > 0 ? Math.max(DETAIL_MIN_W, rootWidth - LIST_MIN_W) : Infinity;
      return Math.round(Math.max(DETAIL_MIN_W, Math.min(w, room)));
    },
    [rootWidth],
  );
  const effectiveDetailWidth = detailWidth === null ? null : clampDetailWidth(detailWidth);

  const storeDetailWidth = useCallback((w: number | null) => {
    setDetailWidth(w);
    try {
      if (w === null) localStorage.removeItem(DETAIL_W_KEY);
      else localStorage.setItem(DETAIL_W_KEY, String(w));
    } catch { /* ignore */ }
  }, []);

  // Pointer drag on the sheet's edge. The width is read from the pane's own
  // right edge rather than the window's, so it stays correct with the rail
  // pinned, open, or collapsed.
  const startDetailResize = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    const right = detailColRef.current?.getBoundingClientRect().right ?? window.innerWidth;
    const handle = e.currentTarget;
    handle.setPointerCapture(e.pointerId);
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
    const onMove = (ev: PointerEvent) => setDetailWidth(clampDetailWidth(right - ev.clientX));
    const onUp = (ev: PointerEvent) => {
      handle.releasePointerCapture?.(ev.pointerId);
      handle.removeEventListener("pointermove", onMove);
      handle.removeEventListener("pointerup", onUp);
      handle.removeEventListener("pointercancel", onUp);
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
      // Persist the settled width, not every intermediate frame.
      setDetailWidth((w) => { const next = w === null ? null : clampDetailWidth(w); storeDetailWidth(next); return next; });
    };
    handle.addEventListener("pointermove", onMove);
    handle.addEventListener("pointerup", onUp);
    handle.addEventListener("pointercancel", onUp);
  }, [clampDetailWidth, storeDetailWidth]);

  // The edge is a real separator control: arrows nudge it, Home restores the
  // default. A pointer-only resize would leave keyboard users with a pane they
  // cannot size.
  const onDetailResizeKey = useCallback((e: React.KeyboardEvent) => {
    const step = e.shiftKey ? 64 : 16;
    const current = detailColRef.current?.getBoundingClientRect().width ?? DETAIL_MIN_W;
    if (e.key === "ArrowLeft") { e.preventDefault(); storeDetailWidth(clampDetailWidth(current + step)); }
    else if (e.key === "ArrowRight") { e.preventDefault(); storeDetailWidth(clampDetailWidth(current - step)); }
    else if (e.key === "Home" || e.key === "Enter") { e.preventDefault(); storeDetailWidth(null); }
  }, [clampDetailWidth, storeDetailWidth]);

  // Search & filters
  const [search, setSearch] = useState(returnView?.search ?? "");
  const [filterYearFrom, setFilterYearFrom] = useState(returnView?.filterYearFrom ?? 0);
  const [filterVenues, setFilterVenues] = useState<string[]>(returnView?.filterVenues ?? []);
  // Which collection the list is showing. Owned by the app shell, because the
  // tree that picks it is in the sidebar — see hooks/LibraryScopeContext.
  const {
    scope: filterCollection, setScope: setFilterCollection, setDraggedDocIds,
    trash, trashLoading, refreshTrash,
    organizeRequest, clearOrganizeRequest,
  } = useLibraryScope();
  const [filterTags, setFilterTags] = useState<string[]>(returnView?.filterTags ?? []);
  const [filterTaxonomyVenueIDs, setFilterTaxonomyVenueIDs] = useState<number[]>(returnView?.filterTaxonomyVenueIDs ?? []);
  const [filterMissingMetadata, setFilterMissingMetadata] = useState(returnView?.filterMissingMetadata ?? false);
  // The kinds of work the list is narrowed to: papers, reports, books, web pages.
  const [filterKinds, setFilterKinds] = useState<WorkKind[]>((returnView?.filterKinds ?? []) as WorkKind[]);

  // A new shelf starts at the top of its list, and with the header band flat
  // again — otherwise the shadow outlives the scroll position that earned it.
  useEffect(() => {
    if (restoredScopeRef.current === filterCollection) return;
    listColRef.current?.scrollTo({ top: 0 });
    setListScrolled(false);
  }, [filterCollection]);

  const taxonomyVenues = useTaxonomyVenues();
  const [sortField, setSortField] = useState<SortField>((returnView?.sortField as SortField | undefined) ?? "created");
  const [sortDir, setSortDir] = useState<SortDir>((returnView?.sortDir as SortDir | undefined) ?? "desc");
  // How much of the result set is rendered. The list grows as it is scrolled
  // instead of paging: a library is one shelf.
  const [visibleCount, setVisibleCount] = useState(DOCS_PER_BATCH);
  const resetPaging = useCallback(() => setVisibleCount(DOCS_PER_BATCH), []);
  const loadMore = useCallback(() => setVisibleCount((n) => n + DOCS_PER_BATCH), []);
  const searchInputRef = useRef<HTMLInputElement>(null);

  // The toolbar's sort and facet controls, wrapped so the list animates to
  // its new order (lib/viewTransition). Typing in the search box is not: a
  // list that slides on every keystroke is harder to read, not easier.
  const animated = useMemo(() => {
    const wrap = <T,>(set: (v: T) => void, motion: ListMotion = "move") =>
      (v: T) => animateListChange(listColRef.current, () => set(v), motion);
    return {
      setFilterYearFrom: wrap(setFilterYearFrom),
      setFilterVenues: wrap(setFilterVenues),
      setFilterTags: wrap(setFilterTags),
      setFilterTaxonomyVenueIDs: wrap(setFilterTaxonomyVenueIDs),
      setFilterMissingMetadata: wrap(setFilterMissingMetadata),
      setFilterKinds: wrap(setFilterKinds),
      setSortField: wrap(setSortField, "fade"),
      setSortDir: wrap(setSortDir, "fade"),
      resetPaging: () => animateListChange(listColRef.current, resetPaging),
    };
  }, [resetPaging]);

  // Card density, kept as a synced preference.
  const [density, setDensity] = useState<"comfortable" | "compact">(
    () => (readSyncedPref("lib-density") === "compact" ? "compact" : "comfortable")
  );
  // Density is also settable in Settings → Appearance, and arrives from the
  // account at sign-in, so the toolbar toggle listens rather than owning it.
  useEffect(() => onSyncedPref("lib-density", (value) => {
    setDensity(value === "compact" ? "compact" : "comfortable");
  }), []);
  useEffect(() => {
    writeSyncedPref("lib-density", density);
  }, [density]);
  const toggleDensity = useCallback(() => setDensity((d) => (d === "compact" ? "comfortable" : "compact")), []);

  // List layout follows the device rather than a preference: the desktop is
  // always the table; a phone has room for one column, where aligned columns
  // cannot hold their meaning, so it keeps the stacked cards.
  const isPhone = useIsPhone();
  const layout: LibraryLayout = isPhone ? "rows" : "table";

  // Which columns the table shows. The reader's choice, kept across sessions;
  // which of them actually fit is decided from the list's measured width, and
  // reported back so the column menu can say what is out of room.
  const [columns, setColumns] = useState<ColumnId[]>(() => loadColumns());
  useEffect(() => { saveColumns(columns); }, [columns]);
  const [hiddenColumns, setHiddenColumns] = useState<ColumnId[]>([]);
  const handleColumnFit = useCallback((hidden: ColumnId[]) => {
    setHiddenColumns((prev) => (prev.join(",") === hidden.join(",") ? prev : hidden));
  }, []);

  // Column-header sort. Clicking the active column flips direction; a new
  // column starts in the direction that column is usually read in — text A–Z,
  // numbers and dates newest/highest first.
  const handleSortColumn = useCallback((field: SortField) => {
    animateListChange(listColRef.current, () => {
      if (sortField === field) {
        setSortDir((d) => (d === "asc" ? "desc" : "asc"));
      } else {
        setSortField(field);
        setSortDir(field === "year" || field === "citations" || field === "created" ? "desc" : "asc");
      }
      resetPaging();
    }, "fade");
  }, [sortField, resetPaging]);

  // A query has an order of its own. Typing one switches the list to "best
  // match" and remembers what the sort was; clearing it puts that sort back.
  // Choosing a column in between simply leaves relevance behind — the switch
  // only ever happens on the empty → non-empty edge, so it can never argue
  // with a sort the reader picked while searching.
  // A restored view arrives with its query already typed, so that edge has
  // been crossed: the sort it displaced comes back with it.
  const preSearchSortRef = useRef<{ field: SortField; dir: SortDir } | null>(
    (returnView?.preSearchSort as { field: SortField; dir: SortDir } | null | undefined) ?? null
  );
  const hadQueryRef = useRef((returnView?.search ?? "").trim().length > 0);
  useEffect(() => {
    const hasQuery = search.trim().length > 0;
    if (hasQuery && !hadQueryRef.current) {
      preSearchSortRef.current = { field: sortField, dir: sortDir };
      setSortField("relevance");
      setSortDir("desc");
    } else if (!hasQuery && hadQueryRef.current) {
      const previous = preSearchSortRef.current;
      // Only restore if the reader has not chosen something else since.
      setSortField((f) => (f === "relevance" ? previous?.field ?? "created" : f));
      setSortDir((d) => (sortField === "relevance" ? previous?.dir ?? "desc" : d));
      preSearchSortRef.current = null;
    }
    hadQueryRef.current = hasQuery;
    // Only the query edge matters here; the sort values are read, not tracked.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [search]);

  // Shared collection documents, so they appear in the default (unfiltered)
  // view. Held per shared collection so a change event naming one collection
  // re-reads that one list, not every list.
  const [sharedDocsByCollection, setSharedDocsByCollection] = useState<Record<string, UserDocument[]>>({});
  // They wait for the reader's own papers: on their own they looked like the
  // whole library ("All papers 1") while the rest was loading or had failed.
  const ownDocsMissing = documents.length === 0 && (isLoading || !!loadError);
  const allSharedDocs = useMemo(
    () => (ownDocsMissing ? [] : sharedCollections.flatMap((sc) => sharedDocsByCollection[sc.id] ?? [])),
    [ownDocsMissing, sharedCollections, sharedDocsByCollection],
  );
  const isSharedFilter = filterCollection.startsWith("shared:");

  const refreshSharedDocs = useCallback(() => {
    if (sharedCollections.length === 0) { setSharedDocsByCollection({}); return; }
    Promise.all(sharedCollections.map((sc) => fetchSharedDocuments(sc.id).catch(() => [] as UserDocument[])))
      .then((results) => {
        const next: Record<string, UserDocument[]> = {};
        sharedCollections.forEach((sc, i) => { next[sc.id] = results[i]; });
        setSharedDocsByCollection(next);
      });
  }, [sharedCollections]);

  useEffect(() => { refreshSharedDocs(); }, [refreshSharedDocs]);
  // Changes made from the detail pane (a metadata refresh, say) can touch a
  // shared paper as well as an own one; re-read both lists so the row updates.
  const onPaneDocumentsChange = useCallback(() => { onDocumentsChange(); refreshSharedDocs(); }, [onDocumentsChange, refreshSharedDocs]);

  // Collaborators' changes arrive as "shared-library" events naming the shared
  // collection whose list moved (a database trigger sends them). A burst — a
  // collaborator's import — folds into one re-read per collection. A
  // collection this page does not know yet (a membership the sidebar has not
  // caught up with) re-reads everything.
  const sharedPending = useRef(new Set<string>());
  const flushShared = useCallback(() => {
    const ids = [...sharedPending.current];
    sharedPending.current.clear();
    const known = new Set(sharedCollections.map((sc) => sc.id));
    if (ids.length === 0) return;
    if (ids.some((id) => !known.has(id))) { refreshSharedDocs(); return; }
    for (const id of ids) {
      fetchSharedDocuments(id)
        .catch(() => null)
        .then((docs: UserDocument[] | null) => {
          if (docs) setSharedDocsByCollection((prev) => ({ ...prev, [id]: docs }));
        });
    }
  }, [sharedCollections, refreshSharedDocs]);
  // When the stream last went down; null since the snapshot that followed.
  const sharedLostAt = useRef<number | null>(null);
  const streamStatus = useUserEventsStatus();
  useEffect(() => {
    if (streamStatus === "down") sharedLostAt.current ??= Date.now();
  }, [streamStatus]);
  const flushSharedSoon = useTrailingThrottle(flushShared, SHARED_EVENT_INTERVAL_MS, SHARED_EVENT_DELAY_MS);
  useUserEvents({
    sharedLibrary: (e) => {
      sharedPending.current.add(e.collection_id ?? "");
      flushSharedSoon();
    },
    // Events may have been lost: the server says so (resync), or the stream
    // was down long enough to miss some. (The connect after a hidden spell is
    // covered by the re-show refresh below.)
    snapshot: (snap) => {
      const gap = sharedLostAt.current === null ? 0 : Date.now() - sharedLostAt.current;
      sharedLostAt.current = null;
      if ((snap.resync || gap > SHARED_GAP_MS) && sharedCollections.length > 0) refreshSharedDocs();
    },
  });

  // Nothing polls the shared lists. They are refreshed once on re-show, so a
  // returning user sees their collaborators' updates without a delay.
  const sharedDocsVisible = useDocumentVisible();
  useEffect(() => {
    if (sharedDocsVisible && sharedCollections.length > 0) refreshSharedDocs();
  }, [sharedDocsVisible, sharedCollections.length, refreshSharedDocs]);

  // Map shared doc IDs → owner name for card provenance indicators
  const sharedDocOwners = useMemo(() => {
    const map = new Map<string, string>();
    for (const doc of allSharedDocs) {
      if (!doc.collection_id) continue;
      const sc = findSharedCollection(sharedCollections, doc.collection_id);
      if (sc) map.set(doc.id, sc.owner_name);
    }
    return map;
  }, [allSharedDocs, sharedCollections]);

  // When a specific shared collection is selected, filter from the already-fetched shared docs
  const sharedDocs = useMemo(() => {
    if (!isSharedFilter) return allSharedDocs;
    const collectionId = filterCollection.replace("shared:", "");
    const ids = sharedCollectionSubtreeIDs(sharedCollections, collectionId);
    return allSharedDocs.filter((d) => !!d.collection_id && ids.has(d.collection_id));
  }, [allSharedDocs, sharedCollections, isSharedFilter, filterCollection]);
  // What the Type filter counts: the entries the list is drawn from, shared
  // ones included where the list shows them.
  const kindFacetDocs = useMemo(
    () => (isSharedFilter ? sharedDocs : filterCollection ? documents : [...documents, ...allSharedDocs]),
    [isSharedFilter, sharedDocs, filterCollection, documents, allSharedDocs],
  );

  // Tags; the taxonomy venues come from a shared copy (lib/taxonomyVenues)
  const [allTags, setAllTags] = useState<Tag[]>([]);
  const refreshAllTags = useCallback(() => {
    authFetch("/api/user/tags", { credentials: "include" })
      .then((r) => r.json()).then((data) => setAllTags(Array.isArray(data) ? data : [])).catch(() => {});
  }, []);
  useEffect(() => { refreshAllTags(); }, [refreshAllTags]);

  // UI state
  const [selectedDocId, setSelectedDocId] = useState<string | null>(null);
  // A discovery pick open in the detail column instead of a paper. The two
  // are exclusive: opening either closes the other.
  const [pickView, setPickView] = useState<LibraryPick | null>(null);
  const appliedRouteDocIdRef = useRef<string | null | undefined>(undefined);
  const [focusedDocId, setFocusedDocId] = useState<string | null>(null);
  // Papers opened during this visit. The server records the open too, but the
  // list is re-fetched on a poll, and a "New" marker that lingered for half a
  // minute after the reader opened the paper would read as the click not having
  // landed. Kept until the next fetch carries `opened_at` back.
  const [openedDocIds, setOpenedDocIds] = useState<Set<string>>(new Set());
  // Clicking an author opens discovery as an overlay over the document side
  // pane while the library list stays in view (instead of routing to a full
  // page). The detail stays mounted underneath, so closing is instant; the
  // overlay animates in/out and `authorClosing` drives the exit transition.
  // `doi` is the paper the name was clicked on, which is what tells this
  // author apart from everyone else with the same name.
  const [authorView, setAuthorView] = useState<{ name: string; doi?: string } | null>(null);
  const [authorClosing, setAuthorClosing] = useState(false);
  const [showUploadModal, setShowUploadModal] = useState(false);
  // Which import tab the modal opens on. The first-run hero offers Zotero
  // directly, so that click has to land on the importer rather than on the
  // PDF dropzone with the useful tab left for the reader to find.
  const [uploadMode, setUploadMode] = useState<ImportMode>("pdf");
  const openUploadModal = useCallback((mode: ImportMode = "pdf") => {
    setUploadMode(mode);
    setShowUploadModal(true);
  }, []);

  // A bootstrap action can arrive from the sidebar while another route is
  // open. Consume its one-shot navigation state here, where both the library
  // scope and the importer exist, then replace it so Back never replays it.
  useEffect(() => {
    const state = location.state as { workspaceScope?: string; workspaceImportMode?: ImportMode } | null;
    if (!state?.workspaceScope && !state?.workspaceImportMode) return;
    if (state.workspaceImportMode) openUploadModal(state.workspaceImportMode);
    // The shelf is part of the address, so the scope is written into the
    // replacement rather than set and then dropped by it.
    const search = state.workspaceScope ? searchWithScope(location.search, state.workspaceScope) : location.search;
    navigate({ pathname: location.pathname, search }, { replace: true, state: null });
  }, [location.state, location.pathname, location.search, navigate, openUploadModal]);
  // The phone's share sheet (manifest.json share_target) lands here with the
  // shared page in the query string. Open the importer with the link filled
  // in, then drop the parameters so a reload or Back does not re-open it.
  const [sharedLink, setSharedLink] = useState("");
  useEffect(() => {
    const params = new URLSearchParams(location.search);
    const shared = [params.get("shared_url"), params.get("shared_text"), params.get("shared_title")]
      .filter(Boolean)
      .join(" ")
      .trim();
    if (!shared) return;
    // Shared text is a title, a sentence and a link in any mix; show the
    // reference itself when one can be found in it.
    const link = parsePaperLink(shared);
    setSharedLink(link ? (link.kind === "doi" ? link.doi : link.url) : shared);
    openUploadModal("pdf");
    // Keep the shelf the address names; drop only what the share sheet added.
    navigate(
      { pathname: location.pathname, search: searchWithScope("", scopeFromSearch(location.search) ?? "") },
      { replace: true, state: location.state },
    );
  }, [location.search, location.pathname, location.state, navigate, openUploadModal]);
  const uploadDialogRef = useRef<HTMLDivElement | null>(null);
  // Drag-anywhere upload: dropping PDFs onto the library opens the upload modal
  // pre-loaded with the files, targeting the collection currently in view.
  const [droppedFiles, setDroppedFiles] = useState<File[] | null>(null);
  const [isLibDragOver, setIsLibDragOver] = useState(false);
  const libDragDepth = useRef(0);
  // What the organizer is pointed at: a collection, an explicit selection, or
  // — with neither — the unfiled papers. Held as a target rather than a flag
  // because the flow is started from three places.
  const [assistantTarget, setAssistantTarget] = useState<{ collection: string; documentIDs?: string[] } | null>(null);
  // A real collection path can scope the assistant. The special
  // shelves and shared collections stay out of the first mutable workflow.
  const assistantCollection = useMemo(() => (
    filterCollection && !filterCollection.startsWith("shared:") &&
    !["__readlater", "__trash", "__archive", "__uncategorized"].includes(filterCollection)
      ? filterCollection
      : ""
  ), [filterCollection]);
  // Somebody asked to organize a collection from the tree in the rail. The
  // scope has already moved there; this opens the organizer over it.
  useEffect(() => {
    if (!organizeRequest) return;
    setAssistantTarget({ collection: organizeRequest.collection });
    clearOrganizeRequest();
  }, [organizeRequest, clearOrganizeRequest]);
  /** The papers Organize would read, counted the way the server counts them:
   *  filed directly in the scoped collection, or in nothing at all. Standing
   *  in Read later or a shared collection, that is not what is on screen — so
   *  the button says which it is before it is pressed rather than after. */
  const organizeScope = useMemo(() => {
    // A paper whose PDF is still processing waits out the organizer, as the
    // server does: it is filed once it is whole.
    const settled = documents.filter((d) => !pdfPending(d));
    const count = assistantCollection
      ? settled.filter((d) => filingsOf(d).includes(assistantCollection)).length
      : settled.filter(isUnfiled).length;
    return { name: assistantCollection ? `“${collectionLabel(assistantCollection)}”` : "unfiled", count };
  }, [documents, assistantCollection]);
  /** How many papers each collection holds, so a proposed destination that
   *  already exists can say what it would be merging into. */
  const collectionPaperCounts = useMemo(() => {
    const counts: Record<string, number> = {};
    for (const doc of documents) {
      const paths = filingsOf(doc);
      for (const path of paths) counts[path] = (counts[path] ?? 0) + 1;
    }
    return counts;
  }, [documents]);
  const [ctxMenu, setCtxMenu] = useState<{ x: number; y: number; docId: string } | null>(null);
  const [moveDocId, setMoveDocId] = useState<string | null>(null);

  // Bulk selection state. Selection mode is entered two ways: pinned from the
  // toolbar toggle (stays on until switched off), or implicitly by shift/ctrl-
  // clicking a card — in that case emptying the selection drops straight back
  // to normal browsing, so the mode never lingers after the user is done.
  const [bulkMode, setBulkMode] = useState(false);
  const [bulkPinned, setBulkPinned] = useState(false);
  const [bulkSelected, setBulkSelected] = useState<Set<string>>(new Set());
  const [bulkMoveOpen, setBulkMoveOpen] = useState(false);
  // Card the last non-shift selection click landed on; shift-click extends from it.
  const selectionAnchorRef = useRef<string | null>(null);

  const exitBulkMode = useCallback(() => {
    setBulkMode(false);
    setBulkPinned(false);
    setBulkSelected(new Set());
    selectionAnchorRef.current = null;
  }, []);

  const toggleBulkMode = useCallback(() => {
    if (bulkMode) { exitBulkMode(); return; }
    setBulkMode(true);
    setBulkPinned(true);
    setBulkSelected(new Set());
    selectionAnchorRef.current = null;
    setSelectedDocId(null);
  }, [bulkMode, exitBulkMode]);

  // Single place where a new selection lands, so the implicit-mode rules hold
  // no matter which gesture produced it (click, range, select-all, clear).
  const commitBulkSelection = useCallback((next: Set<string>) => {
    setBulkSelected(next);
    if (next.size > 0) { setBulkMode(true); setSelectedDocId(null); }
    else if (!bulkPinned) { setBulkMode(false); selectionAnchorRef.current = null; }
  }, [bulkPinned]);

  const clearBulkSelection = useCallback(() => commitBulkSelection(new Set()), [commitBulkSelection]);

  // Selection is a mode laid over the list, so the phone's back gesture ends
  // it rather than leaving the page under it.
  useBackDismiss(isPhone && bulkMode ? 1 : 0, exitBulkMode);

  // Read Later — toast feedback for add/remove.
  // toastKey forces remounts so the same message can re-trigger animation.
  const [readLaterToast, setReadLaterToast] = useState<
    | { kind: "added" | "removed"; title: string; docId: string; key: number }
    | null
  >(null);
  const readLaterToastTimerRef = useRef<number | null>(null);
  const showReadLaterToast = useCallback(
    (kind: "added" | "removed", title: string, docId: string) => {
      if (readLaterToastTimerRef.current) clearTimeout(readLaterToastTimerRef.current);
      setReadLaterToast({ kind, title, docId, key: Date.now() });
      readLaterToastTimerRef.current = window.setTimeout(() => setReadLaterToast(null), 5000);
    },
    []
  );

  const handleToggleReadLater = useCallback(
    async (docId: string, on: boolean, opts?: { viaSwipe?: boolean }) => {
      const ok = await apiSetReadLater(docId, on);
      if (!ok) return;
      const doc = documents.find((d) => d.id === docId) ?? allSharedDocs.find((d) => d.id === docId);
      const title = doc?.description || doc?.file_name || "Document";
      // Shared (collaborator-owned) docs track read-later in a per-user store,
      // so refresh the shared list; own docs come back via onDocumentsChange.
      if (doc?.collection_id) refreshSharedDocs();
      else onDocumentsChange();
      // A swipe already answered for itself: the row snapped, the bookmark
      // filled in place under the finger. A toast on top of that is the same
      // news twice, and on a phone it covers the next rows.
      if (!opts?.viaSwipe) showReadLaterToast(on ? "added" : "removed", title, docId);
    },
    [documents, allSharedDocs, refreshSharedDocs, onDocumentsChange, showReadLaterToast]
  );

  useEffect(
    () => () => { if (readLaterToastTimerRef.current) clearTimeout(readLaterToastTimerRef.current); },
    []
  );

  // Coming back to the app is when a reader wonders whether an upload landed
  // or a collaborator added something. Shelf counts are re-read quietly when
  // the page becomes visible again, at most once every 30 seconds, so no
  // gesture is needed to ask. The lists are not re-read here: UserLibrary
  // checks the reader's fingerprint and the effect above re-reads shared
  // papers on the same signal, and doing it here as well doubled both.
  const resumeRefreshRef = useRef({ onCollectionsChange });
  resumeRefreshRef.current = { onCollectionsChange };
  useEffect(() => {
    let last = Date.now();
    const onResume = () => {
      if (document.visibilityState !== "visible" || Date.now() - last < 30_000) return;
      last = Date.now();
      resumeRefreshRef.current.onCollectionsChange();
    };
    document.addEventListener("visibilitychange", onResume);
    window.addEventListener("pageshow", onResume);
    return () => {
      document.removeEventListener("visibilitychange", onResume);
      window.removeEventListener("pageshow", onResume);
    };
  }, []);

  // ── Trash ───────────────────────────────────────────────────
  // Read from the scope context rather than fetched here: the sidebar shows
  // the trash as a permanent row on every route, so one copy of the shelf
  // serves both and a restore moves the row's count and this list together.
  // An empty trash on an empty library is a dead end: no papers to go back to
  // and nothing to restore. Send the reader to the library home instead.
  useEffect(() => {
    if (filterCollection === "__trash" && !isLoading && !trashLoading
      && trash.documents.length === 0 && documents.length === 0) {
      setFilterCollection("", { replace: true });
    }
  }, [filterCollection, isLoading, trashLoading, trash.documents.length, documents.length, setFilterCollection]);

  const onTrashChange = useCallback(() => { void refreshTrash(); }, [refreshTrash]);

  // A restored paper leaves the shelf on screen, so the row vanishing is the
  // only sign it worked; the toast says where it went.
  const [restoreToast, setRestoreToast] = useState<{ key: number; ok: boolean; title: string } | null>(null);
  useEffect(() => {
    if (!restoreToast) return;
    const t = window.setTimeout(() => setRestoreToast(null), 5000);
    return () => window.clearTimeout(t);
  }, [restoreToast]);
  const handleRestoreFromTrash = useCallback(async (id: string) => {
    const row = trash.documents.find((d) => d.id === id);
    const title = row?.description || row?.file_name || "Paper";
    const ok = await apiRestoreDocument(id);
    setRestoreToast({ key: Date.now(), ok, title });
    await refreshTrash();
    onDocumentsChange();
    onCollectionsChange();
  }, [trash.documents, refreshTrash, onDocumentsChange, onCollectionsChange]);

  // Purging is the one action that actually gives storage back, so the meter
  // is told rather than left to notice on its next poll.
  const handlePurgeFromTrash = useCallback(async (id: string) => {
    await apiPurgeDocument(id);
    await refreshTrash();
    emitStorageChanged();
  }, [refreshTrash]);

  const handleEmptyTrash = useCallback(async () => {
    await apiEmptyTrash();
    await refreshTrash();
    emitStorageChanged();
  }, [refreshTrash]);

  // Delete goes to the server's trash, so the toast's Undo is a real
  // restore rather than a race against a timer: the paper is already out of the
  // library, and it stays restorable for the retention window whether or not
  // this tab is still open. The toast is the fast path; Trash is the slow one.
  const DELETE_UNDO_MS = 8000;
  // Longer than a delete's: a reader who has just watched forty papers move
  // needs a moment to look at where they went before deciding.
  const ORGANIZE_UNDO_MS = 12000;
  const [pendingDeleteDoc, setPendingDeleteDoc] = useState<UserDocument | null>(null);
  const [pendingDeleteExpiresAt, setPendingDeleteExpiresAt] = useState<number | null>(null);
  const pendingDeleteTimerRef = useRef<number | null>(null);

  // Bulk delete — same trash, one toast for the whole selection.
  const [pendingBulkDeleteDocs, setPendingBulkDeleteDocs] = useState<UserDocument[]>([]);
  const [pendingBulkDeleteExpiresAt, setPendingBulkDeleteExpiresAt] = useState<number | null>(null);
  const pendingBulkDeleteTimerRef = useRef<number | null>(null);

  // An applied plan is a bulk move, and every bulk move in this library is
  // undoable from the toast it raises. The server hands back where each paper
  // came from, so undoing is filing them back rather than remembering.
  const [pendingOrganize, setPendingOrganize] = useState<OrganizationAppliedMove[]>([]);
  const [pendingOrganizeExpiresAt, setPendingOrganizeExpiresAt] = useState<number | null>(null);
  const pendingOrganizeTimerRef = useRef<number | null>(null);

  const noteOrganizeApplied = useCallback((result: OrganizationApplyResult) => {
    onDocumentsChange();
    onCollectionsChange();
    setPendingOrganize(result.moves);
  }, [onCollectionsChange, onDocumentsChange]);

  // The countdown starts when the organizer is out of the way, not when the
  // moves land: a toast that expires behind an open modal is not an undo.
  useEffect(() => {
    if (assistantTarget || pendingOrganize.length === 0 || pendingOrganizeExpiresAt) return;
    setPendingOrganizeExpiresAt(Date.now() + ORGANIZE_UNDO_MS);
    pendingOrganizeTimerRef.current = window.setTimeout(() => {
      pendingOrganizeTimerRef.current = null;
      setPendingOrganize([]);
      setPendingOrganizeExpiresAt(null);
    }, ORGANIZE_UNDO_MS);
  }, [assistantTarget, pendingOrganize, pendingOrganizeExpiresAt, ORGANIZE_UNDO_MS]);

  const undoOrganize = useCallback(async () => {
    const moves = pendingOrganize;
    if (pendingOrganizeTimerRef.current !== null) {
      clearTimeout(pendingOrganizeTimerRef.current);
      pendingOrganizeTimerRef.current = null;
    }
    setPendingOrganize([]);
    setPendingOrganizeExpiresAt(null);
    // One request per origin, including the empty one: filing back to "" is
    // how a paper that was unfiled becomes unfiled again.
    const byOrigin = new Map<string, string[]>();
    for (const move of moves) {
      byOrigin.set(move.from_collection, [...(byOrigin.get(move.from_collection) ?? []), move.document_id]);
    }
    await Promise.all([...byOrigin].map(([path, ids]) => fileDocuments(ids, path).catch(() => null)));
    onDocumentsChange();
    onCollectionsChange();
  }, [pendingOrganize, onCollectionsChange, onDocumentsChange]);

  useEffect(() => () => { if (pendingOrganizeTimerRef.current !== null) clearTimeout(pendingOrganizeTimerRef.current); }, []);


  const handleDeleteDoc = useCallback(async (id: string) => {
    const doc = documents.find((d) => d.id === id) ?? allSharedDocs.find((d) => d.id === id);
    if (!doc) return;
    if (pendingDeleteTimerRef.current !== null) clearTimeout(pendingDeleteTimerRef.current);
    // The row leaves with the rows below closing the gap, not a jump.
    animateListChange(listColRef.current, () => {
      if (selectedDocId === id) setSelectedDocId(null);
      setPendingDeleteDoc(doc);
      setPendingDeleteExpiresAt(Date.now() + DELETE_UNDO_MS);
    });
    // The toast hides itself after a while; the paper stays in the trash.
    pendingDeleteTimerRef.current = window.setTimeout(() => {
      pendingDeleteTimerRef.current = null;
      setPendingDeleteDoc(null);
      setPendingDeleteExpiresAt(null);
    }, DELETE_UNDO_MS);
    await authFetch(`/api/user/documents/${id}`, { method: "DELETE", credentials: "include" }).catch(() => null);
    onDocumentsChange();
    onCollectionsChange();
    onTrashChange?.();
  }, [documents, allSharedDocs, selectedDocId, onDocumentsChange, onCollectionsChange, onTrashChange]);

  const undoDeleteDoc = useCallback(async () => {
    const doc = pendingDeleteDoc;
    if (pendingDeleteTimerRef.current !== null) {
      clearTimeout(pendingDeleteTimerRef.current);
      pendingDeleteTimerRef.current = null;
    }
    animateListChange(listColRef.current, () => {
      setPendingDeleteDoc(null);
      setPendingDeleteExpiresAt(null);
    });
    if (!doc) return;
    await authFetch(`/api/user/documents/${doc.id}/restore`, { method: "POST", credentials: "include" }).catch(() => null);
    onDocumentsChange();
    onCollectionsChange();
    onTrashChange?.();
  }, [pendingDeleteDoc, onDocumentsChange, onCollectionsChange, onTrashChange]);

  useEffect(() => () => { if (pendingDeleteTimerRef.current !== null) clearTimeout(pendingDeleteTimerRef.current); }, []);
  useEffect(() => () => { if (pendingBulkDeleteTimerRef.current !== null) clearTimeout(pendingBulkDeleteTimerRef.current); }, []);

  const handleBulkDelete = useCallback(async () => {
    const ids = [...bulkSelected];
    const docsToDelete = ids.map((id) => documents.find((d) => d.id === id)).filter(Boolean) as UserDocument[];
    if (pendingBulkDeleteTimerRef.current !== null) clearTimeout(pendingBulkDeleteTimerRef.current);
    animateListChange(listColRef.current, () => {
      exitBulkMode();
      if (ids.includes(selectedDocId ?? "")) setSelectedDocId(null);
      setPendingBulkDeleteDocs(docsToDelete);
      setPendingBulkDeleteExpiresAt(Date.now() + DELETE_UNDO_MS);
    });
    pendingBulkDeleteTimerRef.current = window.setTimeout(() => {
      pendingBulkDeleteTimerRef.current = null;
      setPendingBulkDeleteDocs([]);
      setPendingBulkDeleteExpiresAt(null);
    }, DELETE_UNDO_MS);
    const results = await Promise.all(
      ids.map((id) => authFetch(`/api/user/documents/${id}`, { method: "DELETE", credentials: "include" }).catch(() => null))
    );
    const failedCount = results.filter((r) => !r || !(r as Response).ok).length;
    if (failedCount > 0) console.error(`Bulk delete: ${failedCount} of ${ids.length} deletions failed`);
    onDocumentsChange();
    onCollectionsChange();
    onTrashChange?.();
  }, [bulkSelected, selectedDocId, documents, exitBulkMode, onDocumentsChange, onCollectionsChange, onTrashChange]);

  const undoBulkDelete = useCallback(async () => {
    const docs = pendingBulkDeleteDocs;
    if (pendingBulkDeleteTimerRef.current !== null) {
      clearTimeout(pendingBulkDeleteTimerRef.current);
      pendingBulkDeleteTimerRef.current = null;
    }
    animateListChange(listColRef.current, () => {
      setPendingBulkDeleteDocs([]);
      setPendingBulkDeleteExpiresAt(null);
    });
    await Promise.all(
      docs.map((d) => authFetch(`/api/user/documents/${d.id}/restore`, { method: "POST", credentials: "include" }).catch(() => null))
    );
    onDocumentsChange();
    onCollectionsChange();
    onTrashChange?.();
  }, [pendingBulkDeleteDocs, onDocumentsChange, onCollectionsChange, onTrashChange]);

  // Full-text search across abstracts, notes, highlights and tag names —
  // everything the instant client-side filter below cannot see. Its hits are
  // folded into the list like any other match, wearing a badge that says where
  // they were found.
  const deepSearch = useDeepSearch(search, !isSharedFilter);

  // The list filters on a deferred copy of the query so the input updates at
  // once and re-matching the whole library catches up at lower priority,
  // abandoning stale passes as typing goes on.
  const deferredSearch = useDeferredValue(search);

  // Filtered + sorted docs, plus where the query landed on each of them.
  const { filteredDocs, matchesById } = useMemo(() => {
    const pendingIds = new Set<string>([
      ...(pendingDeleteDoc ? [pendingDeleteDoc.id] : []),
      ...pendingBulkDeleteDocs.map((d) => d.id),
    ]);
    const query = deferredSearch.trim();
    const serverSources = new Map<string, string[]>();
    for (const hit of deepSearch.hits) serverSources.set(hit.id, hit.matched_in ?? []);

    const matches = new Map<string, DocMatch>();
    // One pass that both filters and records the evidence: a paper is in the
    // results because something matched, and the row says what.
    const applySearch = (docs: UserDocument[]): UserDocument[] => {
      if (!query) return docs;
      const kept: UserDocument[] = [];
      for (const doc of docs) {
        const match = mergeServerHit(matchDocument(doc, query), serverSources.get(doc.id));
        if (match) { matches.set(doc.id, match); kept.push(doc); }
      }
      return kept;
    };

    const finish = (docs: UserDocument[], groupReadLaterFirst: boolean) => {
      const sorted = [...docs].sort((a, b) => {
        if (groupReadLaterFirst && !!a.read_later !== !!b.read_later) {
          return a.read_later ? -1 : 1;
        }
        const cmp = compareDocs(a, b, sortField, sortDir, matches);
        // Relevance alone leaves long ties (every exact-title match scores the
        // same); newest-first breaks them so the order is at least stable.
        if (cmp !== 0 || sortField !== "relevance") return cmp;
        return compareDocs(a, b, "created", "desc");
      });
      return { filteredDocs: sorted, matchesById: matches };
    };

    // When viewing a shared collection, use the shared docs instead.
    if (isSharedFilter) {
      let result: UserDocument[] = sharedDocs;
      if (pendingIds.size) result = result.filter((d) => !pendingIds.has(d.id));
      result = applySearch(result);
      // The Type filter's chip stays up in a shared collection, so it applies.
      if (filterKinds.length > 0) result = result.filter((d) => filterKinds.includes(kindOf(d)));
      return finish(result, false);
    }
    // Merge own docs + shared docs in the default (unfiltered) view.
    let result = filterCollection ? documents : [...documents, ...allSharedDocs];
    if (pendingIds.size) result = result.filter((d) => !pendingIds.has(d.id));
    // Papers whose every filing is in an archived collection stay out of the
    // list; they are reached by opening the collection from the Archive shelf.
    const archivedPaths = collectionDetails.filter((c) => c.archived).map((c) => c.name);
    const inArchive = (path: string) => archivedPaths.some((a) => isInCollection(path, a));
    if (archivedPaths.length && filterCollection !== "__archive" && !archivedPaths.some((a) => filterCollection && isInCollection(filterCollection, a))) {
      result = result.filter((d) => {
        const filed = filingsOf(d);
        return filed.length === 0 || !filed.every(inArchive);
      });
    }
    result = applySearch(result);
    if (filterYearFrom > 0) result = result.filter((d) => d.pub_year && parseInt(d.pub_year, 10) >= filterYearFrom);
    if (filterVenues.length > 0) result = result.filter((d) => d.venue && filterVenues.includes(normalizeVenueName(d.venue)));
    if (filterTaxonomyVenueIDs.length > 0) {
      result = result.filter((d) => d.venue && filterTaxonomyVenueIDs.some((id) => {
        const tv = taxonomyVenues.find((v) => v.id === id);
        return tv ? venueMatchesTaxonomyVenue(d.venue, tv) : false;
      }));
    }
    if (filterCollection === "__readlater") {
      result = result.filter((d) => d.read_later);
    } else if (filterCollection === "__trash") {
      // The trash is its own shelf, rendered by TrashPanel from its own
      // endpoint. No live document belongs to it, so the list is empty by
      // construction rather than by a filter that happens to match nothing.
      result = [];
    } else if (filterCollection === "__archive") {
      // The Archive shelf lists every paper filed in an archived collection
      // (or one nested under it) — the papers the default view hides. Opening
      // one of its collection rows narrows to that collection's subtree.
      result = archivedPaths.length ? result.filter((d) => filingsOf(d).some(inArchive)) : [];
    } else if (filterCollection === "__uncategorized") {
      // Unfiled means in no collection at all. The legacy single
      // `collection` can be empty for a paper that is filed (see filingsOf).
      result = result.filter(isUnfiled);
    } else if (filterCollection) {
      // Collections nest, so opening one shows the papers filed in it and in
      // everything under it — the same set the API counts, exports and
      // answers questions from.
      result = result.filter((d) => filingsOf(d).some((path) => isInCollection(path, filterCollection)));
    }
    if (filterTags.length > 0) result = result.filter((d) => d.tags?.some((t) => filterTags.includes(t.id)));
    if (filterKinds.length > 0) result = result.filter((d) => filterKinds.includes(kindOf(d)));
    if (filterMissingMetadata) {
      const blank = (v: string | null | undefined) => !v || !String(v).trim();
      result = result.filter((d) => d.is_research_paper && (blank(d.authors) || blank(d.description) || blank(d.pub_year) || blank(d.venue) || blank(d.doi)));
    }
    // Read-later papers keep their place in the sort: the list shows them
    // flagged, not pinned (see showSections below).
    return finish(result, false);
  }, [documents, sharedDocs, allSharedDocs, isSharedFilter, deferredSearch, deepSearch.hits, filterYearFrom, filterVenues, filterTaxonomyVenueIDs, taxonomyVenues, filterCollection, collectionDetails, filterTags, filterKinds, filterMissingMetadata, sortField, sortDir, pendingDeleteDoc, pendingBulkDeleteDocs]);

  // The people a query names, read off the bylines of the papers it found —
  // so they follow the same collection, tag and year filters as the list.
  // The list matches authors on substrings and this on word prefixes, so
  // every name here is on a paper in the list.
  const searchActive = !!deferredSearch.trim() && filterCollection !== "__trash";
  const authorMatches = useMemo(
    () => (searchActive ? matchAuthors(filteredDocs, deferredSearch) : []),
    [searchActive, filteredDocs, deferredSearch],
  );
  const annotationMatches = searchActive ? deepSearch.annotations : [];
  // The passage of each abstract that is the only reason its paper is in the
  // list. A paper whose title matched needs no excerpt: the reader can see the
  // query in the title. Only papers still in the list, so the excerpts follow
  // its collection, tag and year filters.
  const abstractMatches = useMemo<AbstractMatch[]>(() => {
    if (!searchActive) return [];
    const listed = new Map(filteredDocs.map((d) => [d.id, d]));
    const out: AbstractMatch[] = [];
    for (const hit of deepSearch.hits) {
      const doc = listed.get(hit.id);
      if (!doc || !hit.abstract_snippet) continue;
      if (matchesById.get(hit.id)?.fields.includes("title")) continue;
      out.push({
        docId: doc.id,
        title: doc.description || doc.file_name,
        byline: [shortAuthors(doc.authors), doc.pub_year].filter(Boolean).join(" · "),
        snippet: hit.abstract_snippet,
      });
    }
    return out;
  }, [searchActive, filteredDocs, matchesById, deepSearch.hits]);
  const hasSearchSections = authorMatches.length > 0 || annotationMatches.length > 0 || abstractMatches.length > 0;

  // The Collection column earns its width only when it differentiates rows.
  // A collection opens its full subtree, so a parent with papers in child
  // collections needs the column even though every result belongs somewhere
  // below the same parent. The reader's choice remains untouched either way.
  const collectionColumnRedundant = useMemo(() => {
    if (!filterCollection || filterCollection === "__readlater" || filterCollection === "__trash" || filterCollection === "__archive" || filterCollection === "__uncategorized") return false;
    return new Set(filteredDocs.flatMap(filingsOf)).size <= 1;
  }, [filteredDocs, filterCollection]);
  // A Cited column that is a dash on every row is a column of noise: until
  // at least one paper in view has a fetched count, it stands down.
  const citesColumnEmpty = useMemo(
    () => !filteredDocs.some((d) => !!d.citation_count_fetched_at && (d.citation_count ?? 0) > 0),
    [filteredDocs],
  );
  const shownColumns = useMemo(
    () => columns.filter((c) => !(c === "collection" && collectionColumnRedundant) && !(c === "cites" && citesColumnEmpty)),
    [columns, collectionColumnRedundant, citesColumnEmpty],
  );

  // Only the papers found somewhere other than their title carry a badge; the
  // rest of the map is dropped here so the list never has to ask.
  const matchFields = useMemo(() => {
    const map = new Map<string, MatchField[]>();
    for (const [id, match] of matchesById) {
      const fields = nonTitleFields(match);
      if (fields.length > 0) map.set(id, fields);
    }
    return map;
  }, [matchesById]);

  // Papers the reader has never opened, which the list marks as new. Derived
  // from the rendered result set rather than the whole library: the marker is
  // a property of the row, and nothing else needs the tally.
  const newDocIds = useMemo(
    () => newPaperIds(filteredDocs, openedDocIds, new Set(sharedDocOwners.keys())),
    [filteredDocs, openedDocIds, sharedDocOwners],
  );

  // The rendered slice. Everything below reads from it — the bulk selection,
  // the j/k cursor, the range-select order — so "visible" means the same thing
  // to every one of them.
  const visibleDocs = useMemo(
    () => filteredDocs.slice(0, visibleCount),
    [filteredDocs, visibleCount],
  );
  const hasMoreDocs = filteredDocs.length > visibleDocs.length;

  // Own docs among the rendered rows (shared docs are never bulk-editable).
  // Papers whose PDF is still processing are out of every action until it
  // settles: no selecting, moving, menu, organizing or opening.
  const lockedDocIds = useMemo(
    () => new Set([...documents, ...filteredDocs].filter(pdfPending).map((d) => d.id)),
    [documents, filteredDocs],
  );
  const selectableVisibleIds = useMemo(
    () => new Set(visibleDocs.filter((d) => !sharedDocOwners?.has(d.id) && !lockedDocIds.has(d.id)).map((d) => d.id)),
    [visibleDocs, lockedDocIds]
  );

  const selectAllVisible = useCallback(() => {
    commitBulkSelection(new Set(selectableVisibleIds));
  }, [selectableVisibleIds, commitBulkSelection]);

  // Own docs across the whole current result set, rendered or not (shared
  // docs excluded).
  const allMatchingOwnIds = useMemo(() => filteredDocs.filter((d) => !sharedDocOwners?.has(d.id) && !lockedDocIds.has(d.id)).map((d) => d.id), [filteredDocs, sharedDocOwners, lockedDocIds]);
  const selectAllMatching = useCallback(() => {
    commitBulkSelection(new Set(allMatchingOwnIds));
  }, [allMatchingOwnIds, commitBulkSelection]);

  // Hand the selection to the new-chat composer as its scope, in the order
  // the papers are listed.
  const askAboutSelected = useCallback(() => {
    const ids = visibleDocs.map((d) => d.id).filter((id) => bulkSelected.has(id));
    for (const id of bulkSelected) if (!ids.includes(id)) ids.push(id);
    if (ids.length === 0) return;
    exitBulkMode();
    navigate("/search", { state: { scope: { collections: [], docIds: ids } } });
  }, [visibleDocs, bulkSelected, exitBulkMode, navigate]);

  // "Chat with paper" is the same as selecting that one paper and asking about it.
  const chatWithPaper = useCallback((doc: { id: string }) => {
    navigate("/search", { state: { scope: { collections: [], docIds: [doc.id] } } });
  }, [navigate]);

  // Shift/ctrl-click selection. Cards render in `visibleDocs` order, so that
  // array is the visual order a range walks.
  const handleCardSelect = useCallback((docId: string, mods: MultiSelectMods) => {
    const { selected, anchorId } = applyMultiSelect({
      orderedIds: visibleDocs.map((d) => d.id),
      selectableIds: selectableVisibleIds,
      selected: bulkSelected,
      anchorId: selectionAnchorRef.current,
      targetId: docId,
      mods,
    });
    selectionAnchorRef.current = anchorId;
    commitBulkSelection(selected);
  }, [visibleDocs, selectableVisibleIds, bulkSelected, commitBulkSelection]);

  // A held row (phone). Out of selection mode it starts one with that paper;
  // in it, it extends the selection from the last pick to the held row, the
  // range a shift-click makes on a desktop. Papers shared with the reader
  // are not theirs to move or delete, so they cannot be picked.
  const handleCardLongPress = useCallback((docId: string): boolean => {
    if (!selectableVisibleIds.has(docId)) return false;
    setCtxMenu(null);
    if (!bulkMode) {
      selectionAnchorRef.current = docId;
      commitBulkSelection(new Set([docId]));
      return true;
    }
    handleCardSelect(docId, { shiftKey: !!selectionAnchorRef.current, toggleKey: !selectionAnchorRef.current });
    return true;
  }, [selectableVisibleIds, bulkMode, commitBulkSelection, handleCardSelect]);

  // Open / close detail
  const [detailInitialTab, setDetailInitialTab] = useState<"summary" | "notes" | "highlights" | "pdf">("summary");
  const [detailAutoReading, setDetailAutoReading] = useState(false);
  // A page to open the PDF at, set by a highlight picked from the search.
  const [detailInitialPage, setDetailInitialPage] = useState<{ page: number; nonce: number } | null>(null);
  // Route changes normally open a document on its summary. Keep an explicit
  // click intent alongside navigation so the route-sync effect does not erase
  // the PDF-reading intent from a library double-click.
  // A restored view reopens its paper on the tab that was showing.
  const pendingRouteOpenRef = useRef<{ docId: string; initialTab: "summary" | "notes" | "highlights" | "pdf"; autoReading: boolean } | null>(
    returnView?.detailTab && routeDocId ? { docId: routeDocId, initialTab: returnView.detailTab, autoReading: false } : null
  );
  // Focus management for the upload dialog: move focus into the dialog on
  // open, trap Tab within it, and restore focus to the trigger on close.
  useEffect(() => {
    if (!showUploadModal) return;
    const dialog = uploadDialogRef.current;
    if (!dialog) return;
    const previouslyFocused = document.activeElement as HTMLElement | null;

    const focusables = () =>
      Array.from(
        dialog.querySelectorAll<HTMLElement>(
          'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
        ),
      ).filter((el) => el.offsetParent !== null);

    // Land on the dialog's primary action (the dropzone) rather than its close
    // button, so Enter/Space opens the file picker straight away.
    (dialog.querySelector<HTMLElement>("[data-autofocus]") ?? focusables()[0] ?? dialog).focus();

    // Escape is left to UploadPage: it lets an inner control that consumes the
    // key (the collection picker, the Zotero help sheet) handle it first,
    // which a capture-phase handler here would pre-empt.
    const handleTab = (e: KeyboardEvent) => {
      if (e.key !== "Tab") return;
      const items = focusables();
      if (items.length === 0) { e.preventDefault(); return; }
      const firstEl = items[0];
      const lastEl = items[items.length - 1];
      if (e.shiftKey && document.activeElement === firstEl) { e.preventDefault(); lastEl.focus(); }
      else if (!e.shiftKey && document.activeElement === lastEl) { e.preventDefault(); firstEl.focus(); }
    };

    document.addEventListener("keydown", handleTab, true);
    return () => {
      document.removeEventListener("keydown", handleTab, true);
      previouslyFocused?.focus?.();
    };
  }, [showUploadModal]);

  const authorCloseTimer = useRef<number | null>(null);
  // Selecting a paper while author discovery owns the column dismisses it at
  // once (no slide-out) so the newly chosen paper's detail takes over the slot
  // immediately, rather than animating the author pane away over a hidden pane.
  const dismissAuthorNow = useCallback(() => {
    if (authorCloseTimer.current) { clearTimeout(authorCloseTimer.current); authorCloseTimer.current = null; }
    setAuthorClosing(false);
    setAuthorView(null);
  }, []);
  /**
   * Record that a paper has been opened, which is what takes its "New" marker
   * off the shelf for good.
   *
   * The marker goes locally first and the write follows: this is a badge, not
   * a transaction, and a reader who has just opened the paper is looking at
   * the row it was on. A failed write leaves the paper marked on the next
   * load, which is the honest outcome — the open was not recorded.
   *
   * Papers already opened cost no request. Nor do papers in a collection
   * shared *with* the reader: `opened_at` belongs to the library that owns the
   * row, so the server would refuse, and the list does not mark them either.
   */
  const markOpened = useCallback((docId: string) => {
    if (sharedDocOwners.has(docId)) return;
    const doc = documents.find((d) => d.id === docId);
    if (!doc || doc.opened_at) return;
    if (openedDocIds.has(docId)) return;
    setOpenedDocIds((prev) => {
      const next = new Set(prev);
      next.add(docId);
      return next;
    });
    authFetch(`/api/user/documents/${docId}/opened`, { method: "POST", credentials: "include" }).catch(() => {});
  }, [documents, sharedDocOwners, openedDocIds]);

  const openDetail = useCallback((docId: string) => {
    if (lockedDocIds.has(docId)) return;
    pendingRouteOpenRef.current = routeDocId === docId ? null : { docId, initialTab: "summary", autoReading: false };
    markOpened(docId); dismissAuthorNow(); setPickView(null); setFocusedDocId(null); setDetailInitialTab("summary"); setDetailAutoReading(false); setSelectedDocId(docId); navigate(`/library/doc/${encodeURIComponent(docId)}`);
  }, [dismissAuthorNow, markOpened, navigate, routeDocId, lockedDocIds]);
  // Double-click jumps straight into the full-screen PDF reading mode.
  const openDetailInPdf = useCallback((docId: string) => {
    if (lockedDocIds.has(docId)) return;
    pendingRouteOpenRef.current = routeDocId === docId ? null : { docId, initialTab: "pdf", autoReading: true };
    markOpened(docId); dismissAuthorNow(); setPickView(null); setFocusedDocId(null); setDetailInitialTab("pdf"); setDetailAutoReading(true); setSelectedDocId(docId); navigate(`/library/doc/${encodeURIComponent(docId)}`);
  }, [dismissAuthorNow, markOpened, navigate, routeDocId, lockedDocIds]);
  const closeDetail = useCallback(() => { setSelectedDocId(null); navigate("/library"); }, [navigate]);
  // A note or highlight picked from the search: open its paper on the notes,
  // or on the PDF at the highlight's page.
  const openAnnotation = useCallback((hit: AnnotationHit) => {
    const tab = hit.kind === "note" ? "notes" : hit.page > 0 ? "pdf" : "highlights";
    const docId = hit.document_id;
    pendingRouteOpenRef.current = routeDocId === docId ? null : { docId, initialTab: tab, autoReading: false };
    markOpened(docId); dismissAuthorNow(); setPickView(null); setFocusedDocId(null);
    setDetailInitialTab(tab); setDetailAutoReading(false);
    setDetailInitialPage(tab === "pdf" ? { page: hit.page, nonce: Date.now() } : null);
    setSelectedDocId(docId); navigate(`/library/doc/${encodeURIComponent(docId)}`);
  }, [dismissAuthorNow, markOpened, navigate, routeDocId]);

  // A direct link may arrive before a newly queued import is indexed. Keep
  // its ID selected while the normal library polling catches up; the detail
  // pane already handles the metadata request independently of the list.
  useEffect(() => {
    if (appliedRouteDocIdRef.current === routeDocId) return;
    appliedRouteDocIdRef.current = routeDocId;
    const routeOpen = pendingRouteOpenRef.current;
    pendingRouteOpenRef.current = null;
    if (!routeDocId) {
      setSelectedDocId(null);
      return;
    }
    markOpened(routeDocId);
    dismissAuthorNow();
    setPickView(null);
    setFocusedDocId(null);
    setDetailInitialTab(routeOpen?.docId === routeDocId ? routeOpen.initialTab : "summary");
    setDetailAutoReading(routeOpen?.docId === routeDocId ? routeOpen.autoReading : false);
    setSelectedDocId(routeDocId);
  }, [routeDocId, dismissAuthorNow, markOpened]);

  // A plain click opens the paper; a modifier click — or any click once a
  // selection is under way — selects instead.
  const handleCardClick = useCallback((docId: string, mods: MultiSelectMods) => {
    if (mods.shiftKey || mods.toggleKey || bulkMode) handleCardSelect(docId, mods);
    // Already showing this paper: nothing to do (no reset of its tab either).
    else if (docId === selectedDocId && !pickView && !authorView) return;
    else openDetail(docId);
  }, [bulkMode, handleCardSelect, openDetail, selectedDocId, pickView, authorView]);
  const openAuthor = useCallback((name: string, doi?: string) => {
    if (authorCloseTimer.current) { clearTimeout(authorCloseTimer.current); authorCloseTimer.current = null; }
    setAuthorClosing(false);
    setAuthorView({ name, doi });
  }, []);
  const closeAuthor = useCallback(() => {
    setAuthorClosing(true);
    authorCloseTimer.current = window.setTimeout(() => {
      setAuthorView(null);
      setAuthorClosing(false);
      authorCloseTimer.current = null;
    }, 180);
  }, []);

  // ── Discovery picks pinned to the top of the shelf ──────────────
  // A few of discovery's top picks as rows above the reader's papers (see
  // lib/libraryPicks.ts). They stay out of a list that is answering a query
  // or a facet, out of a selection, and off shelves that are not the
  // reader's own.
  const picksNarrowed = !!search.trim() || filterYearFrom > 0 || filterVenues.length > 0 || filterTags.length > 0
    || filterTaxonomyVenueIDs.length > 0 || filterMissingMetadata || filterKinds.length > 0;
  const currentPickScope = useMemo(
    () => pickScope({ filterCollection, narrowed: picksNarrowed, bulkMode }),
    [filterCollection, picksNarrowed, bulkMode],
  );
  const libraryPicks = useLibraryPicks(currentPickScope);
  const [picksCollapsed, setPicksCollapsed] = useState(() => {
    try { return window.localStorage.getItem("lib-picks-collapsed") === "1"; } catch { return false; }
  });
  const togglePicksCollapsed = useCallback(() => {
    setPicksCollapsed((c) => {
      try { window.localStorage.setItem("lib-picks-collapsed", c ? "0" : "1"); } catch { /* per-browser nicety */ }
      return !c;
    });
  }, []);
  const [pickMenu, setPickMenu] = useState<{ x: number; y: number; pick?: LibraryPick } | null>(null);
  const [pickToast, setPickToast] = useState<{ key: number; kind: "dismissed" | "hidden" | "excluded" | "unsaved" | "added" | "manual"; title: string; shelf?: string; undo?: () => void } | null>(null);
  useEffect(() => {
    if (!pickToast) return;
    const t = window.setTimeout(() => setPickToast(null), pickToast.kind === "manual" ? 8000 : 6000);
    return () => window.clearTimeout(t);
  }, [pickToast]);

  // The picks the cursor and the pane's previous/next walk, ahead of the
  // papers: nothing to walk while the strip is folded away.
  // A phone's first screen holds three or four rows: two picks leave the
  // reader's own papers in view.
  const shownPicks = useMemo(
    () => (isPhone ? libraryPicks.items.slice(0, 2) : libraryPicks.items),
    [isPhone, libraryPicks.items],
  );
  const picksLoadingCount = isPhone ? Math.min(libraryPicks.loadingCount, 2) : libraryPicks.loadingCount;
  const pinnedNavIds = useMemo(
    () => (picksCollapsed ? [] : shownPicks.map((p) => pickNavId(p.doi))),
    [picksCollapsed, shownPicks],
  );
  const pickByNavId = useCallback(
    (id: string) => libraryPicks.items.find((p) => pickKey(p) === pickDoiFromNavId(id)),
    [libraryPicks.items],
  );

  const openPick = useCallback((pick: LibraryPick) => {
    dismissAuthorNow();
    setFocusedDocId(null);
    if (selectedDocId) { setSelectedDocId(null); navigate("/library"); }
    setPickView(pick);
  }, [dismissAuthorNow, navigate, selectedDocId]);
  const closePick = useCallback(() => setPickView(null), []);

  // An open pick follows the list: answered or gone, the pane moves on.
  const pickViewKey = pickView ? pickKey(pickView) : "";
  useEffect(() => {
    if (!pickViewKey) return;
    const fresh = libraryPicks.items.find((p) => pickKey(p) === pickViewKey);
    if (!fresh && !libraryPicks.queued.has(pickViewKey)) setPickView(null);
  }, [pickViewKey, libraryPicks.items, libraryPicks.queued]);

  // An added pick is done once its paper is in the library. If its pane is
  // open, the pane becomes the paper's own — the pick turned into a paper in
  // place rather than closing on the reader.
  useEffect(() => {
    if (libraryPicks.queued.size === 0) return;
    for (const doc of documents) {
      const doi = doc.doi?.toLowerCase();
      if (!doi || !libraryPicks.queued.has(doi)) continue;
      libraryPicks.resolveArrived(doi);
      if (pickViewKey === doi) openDetail(doc.id);
    }
  }, [documents, libraryPicks, pickViewKey, openDetail]);

  // A pick the reader brought in some other way — a PDF dropped on the
  // library, the upload page, the extension — is done too: it leaves the
  // strip and the next pick takes its row. Matched by DOI or title, since a
  // paper imported by hand may carry another DOI for the same work or none yet.
  useEffect(() => {
    const unqueued = libraryPicks.items.filter((p) => !libraryPicks.queued.has(pickKey(p)));
    const held = picksHeldIn(unqueued, documents);
    if (held.length === 0) return;
    libraryPicks.noteHeld(held);
  }, [documents, libraryPicks]);

  const neighbourOf = useCallback((navId: string) => {
    const i = pinnedNavIds.indexOf(navId);
    if (i < 0) return null;
    return pinnedNavIds[i + 1] ?? pinnedNavIds[i - 1] ?? null;
  }, [pinnedNavIds]);

  const dismissPick = useCallback((pick: LibraryPick) => {
    const navId = pickNavId(pick.doi);
    // The pane steps to the next pick rather than closing on the reader.
    if (pickView && pickKey(pickView) === pickKey(pick)) {
      const next = neighbourOf(navId);
      const nextPick = next ? pickByNavId(next) : undefined;
      if (nextPick) setPickView(nextPick); else setPickView(null);
    }
    const undo = libraryPicks.dismiss(pick);
    setPickToast({ key: Date.now(), kind: "dismissed", title: pick.title || "Untitled paper", undo });
  }, [libraryPicks, neighbourOf, pickByNavId, pickView]);

  const addPick = useCallback(async (pick: LibraryPick) => {
    const result = await libraryPicks.add(pick);
    if (result.status === "done") {
      setPickToast({ key: Date.now(), kind: "added", title: pick.title || "Untitled paper", shelf: pickShelfLabel(pick.collection) });
      return;
    }
    // No open copy, a licence that keeps the download to the reader, or a
    // failure: the pane has the room to say which and offer the way round.
    openPick(pick);
    setPickToast({ key: Date.now(), kind: "manual", title: pick.title || "Untitled paper" });
  }, [libraryPicks, openPick]);

  const hidePicks = useCallback(async () => {
    setPickView(null);
    const ok = await libraryPicks.setEnabled(false);
    if (ok) setPickToast({ key: Date.now(), kind: "hidden", title: "", undo: () => { void libraryPicks.setEnabled(true); } });
  }, [libraryPicks]);

  const excludeCollection = useCallback(async (collection: string) => {
    setPickView(null);
    const ok = await libraryPicks.setExcluded(collection, true);
    setPickToast({
      key: Date.now(),
      kind: ok ? "excluded" : "unsaved",
      title: "",
      shelf: pickShelfLabel(collection),
      undo: ok ? () => { void libraryPicks.setExcluded(collection, false); } : undefined,
    });
  }, [libraryPicks]);

  const openPickInDiscover = useCallback((pick: LibraryPick) => {
    rememberLibraryView();
    navigate(discoverFeedUrl(pick.collection));
  }, [navigate]);
  const seeAllPicks = useCallback(() => {
    rememberLibraryView();
    navigate(currentPickScope?.kind === "collection" ? discoverFeedUrl(currentPickScope.collection) : "/library/citations");
  }, [currentPickScope, navigate]);

  // One cursor over picks and papers.
  const openNavItem = useCallback((id: string) => {
    if (isPickNavId(id)) {
      const p = pickByNavId(id);
      if (p) openPick(p);
      return;
    }
    openDetail(id);
  }, [openDetail, openPick, pickByNavId]);

  // Keyboard shortcuts
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (isInputFocused()) return;
      if (e.key === "/") { e.preventDefault(); searchInputRef.current?.focus(); return; }
      if ((e.key === "a" || e.key === "A") && (e.metaKey || e.ctrlKey) && bulkMode) {
        e.preventDefault();
        selectAllVisible();
        return;
      }
      if (e.key === "Escape") {
        // The full-screen reader owns Escape while it is open.
        if (document.querySelector(".pdf-reading-overlay")) return;
        if (authorView) { e.preventDefault(); closeAuthor(); return; }
        if (pickView) { e.preventDefault(); quietRowFocusRing(); closePick(); return; }
        // Escape always leaves multi-select mode, including the pinned empty
        // state entered from the toolbar.
        if (bulkMode) { e.preventDefault(); exitBulkMode(); return; }
        if (selectedDocId) { e.preventDefault(); quietRowFocusRing(); closeDetail(); return; }
        if (focusedDocId) { e.preventDefault(); setFocusedDocId(null); return; }
        return;
      }
      // j/k and the arrows are one cursor. It walks the rows that are rendered,
      // not the whole result set, and once the detail pane is open the pane
      // follows it: moving the cursor is how you read through a shelf.
      if (e.key === "j" || e.key === "k" || e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        // Picks lead the list the cursor walks, as they lead the list on screen.
        // A paper still processing is skipped: there is nothing to open yet.
        const ids = [...pinnedNavIds, ...visibleDocs.filter((d) => !lockedDocIds.has(d.id)).map((d) => d.id)];
        if (ids.length === 0) return;
        const forward = e.key === "j" || e.key === "ArrowDown";
        const cursorId = focusedDocId ?? selectedDocId ?? (pickView ? pickNavId(pickView.doi) : null);
        const curIdx = cursorId ? ids.indexOf(cursorId) : -1;
        // At the end of what is rendered with more to come, the cursor reaches
        // for the next batch rather than wrapping to the top: keyboard reading
        // hits the same boundary the scroll does, and it should give the same
        // way. The next row appears on the following press.
        if (forward && curIdx === ids.length - 1 && hasMoreDocs) { loadMore(); return; }
        const nextIdx = forward
          ? (curIdx < ids.length - 1 ? curIdx + 1 : 0)
          : (curIdx > 0 ? curIdx - 1 : ids.length - 1);
        const nextId = ids[nextIdx];
        if (!nextId) return;
        // With a paper open the cursor is the selection: drop any separate
        // focus cursor so the row looks exactly as it does when clicked.
        if ((selectedDocId || pickView) && !bulkMode) { setFocusedDocId(null); openNavItem(nextId); }
        else setFocusedDocId(nextId);
        const el = document.querySelector<HTMLElement>(`[data-doc-id="${CSS.escape(nextId)}"]`);
        el?.scrollIntoView({ block: "nearest", behavior: "smooth" });
        // Move real focus with the cursor so screen readers announce the row
        // the user just navigated to, not the one they left.
        el?.focus({ preventScroll: true });
        return;
      }
      // An Enter some other control already acted on (a dialog's submit) is
      // not a request to open a paper.
      if (e.key === "Enter" && e.defaultPrevented) return;
      if (e.key === "Enter") { e.preventDefault(); const targetId = focusedDocId ?? visibleDocs.find((d) => !lockedDocIds.has(d.id))?.id ?? null; if (targetId) openNavItem(targetId); return; }
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [selectedDocId, focusedDocId, visibleDocs, filteredDocs, hasMoreDocs, loadMore, openDetail, closeDetail, authorView, closeAuthor, bulkMode, bulkSelected, selectAllVisible, clearBulkSelection, exitBulkMode, pinnedNavIds, pickView, closePick, openNavItem, lockedDocIds]);

  const moveDoc = moveDocId ? documents.find((d) => d.id === moveDocId) : undefined;

  // Bulk-selectable own docs among the rendered rows (shared docs excluded)
  const bulkSelectableCount = selectableVisibleIds.size;

  // ── Drag-anywhere upload handlers ─────────────────────────────
  // A depth counter keeps the overlay from flickering as the cursor crosses
  // child elements inside the library.
  const handleLibDragEnter = useCallback((e: React.DragEvent) => {
    if (!dragHasFiles(e) || showUploadModal) return;
    e.preventDefault();
    libDragDepth.current += 1;
    setIsLibDragOver(true);
  }, [showUploadModal]);
  const handleLibDragOver = useCallback((e: React.DragEvent) => {
    if (!dragHasFiles(e) || showUploadModal) return;
    e.preventDefault();
  }, [showUploadModal]);
  const handleLibDragLeave = useCallback((e: React.DragEvent) => {
    if (!dragHasFiles(e) || showUploadModal) return;
    e.preventDefault();
    libDragDepth.current = Math.max(0, libDragDepth.current - 1);
    if (libDragDepth.current === 0) setIsLibDragOver(false);
  }, [showUploadModal]);
  const handleLibDrop = useCallback((e: React.DragEvent) => {
    if (!dragHasFiles(e) || showUploadModal) return;
    e.preventDefault();
    libDragDepth.current = 0;
    setIsLibDragOver(false);
    const files = Array.from(e.dataTransfer.files);
    if (files.length === 0) return;
    setDroppedFiles(files);
    setShowUploadModal(true);
  }, [showUploadModal]);

  // Label the drop overlay with the in-view collection when it's an own,
  // named collection (sentinel/shared views drop into the default target).
  const dropTargetLabel =
    filterCollection && !filterCollection.startsWith("shared:") && filterCollection !== "__readlater" && filterCollection !== "__trash" && filterCollection !== "__archive" && filterCollection !== "__uncategorized"
      ? ` to ${filterCollection}`
      : "";

  const closeUploadModal = useCallback(() => { setShowUploadModal(false); setDroppedFiles(null); setSharedLink(""); }, []);
  // The dialog is a sheet on a phone: it closes by being pushed back down.
  // Its focus trap is hand-rolled above, so only the gesture comes from here.
  const uploadSheetRef = useSwipeDismiss<HTMLDivElement>({
    onDismiss: closeUploadModal,
    enabled: isPhone && showUploadModal,
  });

  // Hand the library over to the sidebar's collection tree: its counts are over
  // this list, so filing a paper moves the count in the same tick the row does.
  usePublishLibrary({ documents, refreshDocuments: onDocumentsChange });

  // The example shelf opens on its collection once a paper filed there is in
  // the list: that is where the first question gets asked.
  const exampleOpen = useExampleOpenRequest();
  useEffect(() => {
    if (!exampleOpen || !documents.some((d) => d.collection === exampleOpen)) return;
    clearExampleOpenRequest();
    onCollectionsChange();
    setFilterCollection(exampleOpen);
  }, [exampleOpen, documents, onCollectionsChange, setFilterCollection]);

  // Changing shelf changes the result set, so the list is read from the top
  // rather than from wherever the last one was scrolled to.
  useEffect(() => {
    if (restoredScopeRef.current === filterCollection) return;
    restoredScopeRef.current = null;
    resetPaging();
  }, [filterCollection, resetPaging]);

  // ── The way back from the discovery map ───────────────────────
  // While mounted, this page is what can describe the current view; whatever
  // leaves for the map asks for that description on its way out.
  const viewRef = useRef<Omit<LibraryReturnView, "path" | "scrollTop" | "detailTab">>(null!);
  viewRef.current = {
    scope: filterCollection, search, filterYearFrom, filterVenues, filterTags,
    filterTaxonomyVenueIDs, filterMissingMetadata, filterKinds, sortField, sortDir,
    preSearchSort: preSearchSortRef.current, visibleCount,
  };
  useEffect(() => registerLibraryViewSource(() => ({
    ...viewRef.current,
    path: window.location.pathname,
    scrollTop: listColRef.current?.scrollTop ?? 0,
    detailTab: null,
  })), []);
  // Reaching the library any other way makes a new view, and the old one is
  // no longer somewhere to go back to.
  useEffect(() => { if (!returnView) clearLibraryReturn(); }, [returnView]);
  // Putting a view back. The filters and sort were seeded above; what is left
  // has to wait for the list: the shelf first (the sidebar may have moved it),
  // then enough rows for the scroll offset to land on, then the offset.
  const returnAppliedRef = useRef(false);
  const [returnScroll, setReturnScroll] = useState<number | null>(null);
  useEffect(() => {
    if (!returnView || returnAppliedRef.current) return;
    if (filterCollection !== returnView.scope) { setFilterCollection(returnView.scope, { replace: true }); return; }
    if (isLoading) return;
    returnAppliedRef.current = true;
    clearLibraryReturn();
    setVisibleCount(Math.max(DOCS_PER_BATCH, returnView.visibleCount));
    setReturnScroll(returnView.scrollTop);
  }, [returnView, filterCollection, setFilterCollection, isLoading]);
  // The list is not always at its final height on the frame the rows arrive,
  // and an offset set on a box that cannot scroll yet is dropped. Keep asking
  // for a short while, until it holds or the reader scrolls for themselves.
  useEffect(() => {
    if (returnScroll === null) return;
    let frame = 0;
    let tries = 0;
    const stop = () => { tries = Infinity; };
    const settle = () => {
      const el = listColRef.current;
      if (!el || tries++ > 60) return;
      if (Math.abs(el.scrollTop - returnScroll) > 1) el.scrollTop = returnScroll;
      frame = requestAnimationFrame(settle);
    };
    settle();
    window.addEventListener("wheel", stop, { passive: true, once: true });
    window.addEventListener("pointerdown", stop, { once: true });
    window.addEventListener("keydown", stop, { once: true });
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener("wheel", stop);
      window.removeEventListener("pointerdown", stop);
      window.removeEventListener("keydown", stop);
    };
  }, [returnScroll]);

  // ── Dragging papers out of the list ───────────────────────────
  // A row can be dragged onto a collection in the sidebar to file it there. A
  // row that is part of the current selection drags the whole selection, which
  // is what a selection is for; papers from a collection shared *with* the
  // reader are not theirs to re-file, so they are left out.
  const handleDocDragStart = useCallback((docId: string, e: React.DragEvent) => {
    if (lockedDocIds.has(docId)) { e.preventDefault(); return; }
    const own = new Set(documents.filter((d) => !lockedDocIds.has(d.id)).map((d) => d.id));
    const dragging = (bulkSelected.has(docId) ? [...bulkSelected] : [docId]).filter((id) => own.has(id));
    if (dragging.length === 0) { e.preventDefault(); return; }
    e.dataTransfer.setData(PAPER_DRAG_TYPE, dragging.join("\n"));
    e.dataTransfer.effectAllowed = "move";
    // What the pointer carries: the paper's title, or a count once it is more
    // than one. The browser's own ghost of the row is a full-width screenshot,
    // which tells you nothing about where you are dropping it.
    const ghost = document.createElement("div");
    ghost.className = "lib-drag-ghost";
    ghost.textContent = dragging.length === 1
      ? (documents.find((d) => d.id === docId)?.description || "1 paper")
      : `${dragging.length} papers`;
    document.body.appendChild(ghost);
    e.dataTransfer.setDragImage(ghost, 12, 12);
    window.setTimeout(() => ghost.remove(), 0);
    setDraggedDocIds(dragging);
  }, [documents, bulkSelected, setDraggedDocIds, lockedDocIds]);

  const handleDocDragEnd = useCallback(() => setDraggedDocIds([]), [setDraggedDocIds]);


  // Nothing selected and no author panel open: the sheet is closed and the
  // library has the whole workspace to itself.
  const detailIdle = (!selectedDocId || bulkMode) && !authorView && !pickView;

  // The paper the sheet is pointed at. It keeps rendering the last one for the
  // length of the slide-out — a pane that blanks halfway off the screen reads
  // as a bug, not as a close — and re-opening before that cancels the wait.
  const openDocId = bulkMode ? null : selectedDocId;
  const [lingeringDocId, setLingeringDocId] = useState<string | null>(openDocId);
  useEffect(() => {
    if (openDocId) { setLingeringDocId(openDocId); return; }
    const t = window.setTimeout(() => setLingeringDocId(null), 260);
    return () => window.clearTimeout(t);
  }, [openDocId]);

  // Opening the sheet moves focus into it, and closing it hands focus back to
  // whatever opened it, so the keyboard takes the same path the pointer does.
  // Only the open/close edge does this: reading down the shelf with j/k
  // re-points the sheet at the next paper without taking focus off the list.
  const sheetOpenerRef = useRef<HTMLElement | null>(null);
  const sheetWasOpen = useRef(false);
  useEffect(() => {
    const open = isSplit && !detailIdle;
    if (open === sheetWasOpen.current) return;
    sheetWasOpen.current = open;
    if (open) {
      sheetOpenerRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      detailColRef.current?.focus({ preventScroll: true });
    } else {
      const opener = sheetOpenerRef.current;
      sheetOpenerRef.current = null;
      if (opener?.isConnected) opener.focus({ preventScroll: true });
    }
  }, [isSplit, detailIdle]);

  // ── Reading down the shelf from inside the pane ──────────────
  // The pane says where the open paper sits in the filtered list and steps
  // along it, so a reader can work through a shelf without going back to it.
  // Same cursor as j/k, and the same list: what the filters left, not the
  // batch that happens to be rendered.
  const stepDetail = useCallback((fromId: string, delta: number) => {
    // Picks lead the list, so stepping back from the first paper reaches them.
    const ids = [...pinnedNavIds, ...filteredDocs.map((d) => d.id)];
    const i = ids.indexOf(fromId);
    const nextId = i >= 0 ? ids[i + delta] : undefined;
    if (!nextId) return;
    openNavItem(nextId);
    // Walking past the rendered batch pulls the next one in, so the list
    // behind the pane keeps up with the cursor rather than losing it.
    if (i + delta - pinnedNavIds.length >= visibleDocs.length && hasMoreDocs) loadMore();
    document.querySelector<HTMLElement>(`[data-doc-id="${CSS.escape(nextId)}"]`)
      ?.scrollIntoView({ block: "nearest", behavior: "smooth" });
  }, [pinnedNavIds, filteredDocs, visibleDocs.length, hasMoreDocs, loadMore, openNavItem]);

  // Shared between the desktop sheet and the narrow slide-over so the long
  // prop list lives in one place; `docked` decides which presentation.
  const renderDetailPane = (paneDocId: string, docked: boolean) => {
    const navIdx = filteredDocs.findIndex((d) => d.id === paneDocId);
    return (
    <ErrorBoundary label="This paper" resetKey={paneDocId} onClose={closeDetail}>
    <DocumentDetailPane
      docked={docked}
      docId={paneDocId} doc={documents.find((d) => d.id === paneDocId) ?? allSharedDocs.find((d) => d.id === paneDocId)} collections={collections}
      allDocuments={documents}
      allJobs={jobs.allJobs} allTags={allTags}
      filterCollection={filterCollection} filterTags={filterTags} search={search}
      sharedOwnerName={sharedDocOwners.get(paneDocId) ?? null}
      sharedPermission={(() => {
        const sharedDoc = allSharedDocs.find((d) => d.id === paneDocId);
        if (!sharedDoc) return null;
        const sc = sharedDoc.collection_id ? findSharedCollection(sharedCollections, sharedDoc.collection_id) : undefined;
        return sc?.permission ?? null;
      })()}
      canWriteNotes={(() => {
        const sharedDoc = allSharedDocs.find((d) => d.id === paneDocId);
        if (!sharedDoc) return true; // own doc – full write
        const sc = sharedDoc.collection_id ? findSharedCollection(sharedCollections, sharedDoc.collection_id) : undefined;
        return sc?.permission === "write";
      })()}
      onClose={closeDetail} onDocumentsChange={onPaneDocumentsChange} onCollectionsChange={onCollectionsChange}
      onTagsChange={refreshAllTags}
      onChatWithPaper={chatWithPaper}
      onDelete={handleDeleteDoc}
      onOpenDoc={openDetail}
      onOpenAuthor={openAuthor}
      // Counted over the papers only, so it agrees with the library's own
      // count; the picks ahead of them are still a step back from the first.
      navIndex={navIdx >= 0 ? navIdx + 1 : undefined}
      navTotal={navIdx >= 0 ? filteredDocs.length : undefined}
      navExtraBefore={pinnedNavIds.length}
      onNavPrev={() => stepDetail(paneDocId, -1)}
      onNavNext={() => stepDetail(paneDocId, 1)}
      initialTab={detailInitialTab}
      initialPage={detailInitialPage}
      autoReadingMode={detailAutoReading}
    />
    </ErrorBoundary>
    );
  };

  // Desktop: the sheet holds the lingering paper through its slide-out.
  // Narrow: the drawer is mounted only while a paper is actually open, and
  // animates itself out from inside (see `docked` in DocumentDetailPane).
  const sheetDocId = openDocId ?? lingeringDocId;
  const sheetPane = sheetDocId ? renderDetailPane(sheetDocId, true) : null;
  const drawerPane = openDocId ? renderDetailPane(openDocId, false) : null;

  const renderPickPane = (docked: boolean) => {
    if (!pickView) return null;
    const navId = pickNavId(pickView.doi);
    const at = pinnedNavIds.indexOf(navId);
    const total = pinnedNavIds.length + filteredDocs.length;
    return (
      <ErrorBoundary label="This pick" resetKey={navId} onClose={closePick}>
        <LibraryPickPane
          pick={pickView}
          docked={docked}
          queued={libraryPicks.queued.has(pickKey(pickView))}
          nav={at >= 0 ? {
            index: at + 1,
            total: pinnedNavIds.length,
            label: `Pick ${at + 1} of ${pinnedNavIds.length}`,
            extraAfter: filteredDocs.length,
            onPrev: at > 0 ? () => stepDetail(navId, -1) : undefined,
            onNext: at + 1 < total ? () => stepDetail(navId, 1) : undefined,
          } : undefined}
          onClose={closePick}
          onImported={libraryPicks.noteImported}
          onDismiss={dismissPick}
          onOpenInDiscover={openPickInDiscover}
          onMenu={(pos, pick) => setPickMenu((cur) => (cur?.pick?.doi === pick.doi ? null : { ...pos, pick }))}
          onOpenAuthor={openAuthor}
        />
      </ErrorBoundary>
    );
  };

  // Author discovery takes over the right-hand detail column so the library
  // list stays in view: it replaces the paper detail in place when split, and
  // falls back to a slide-over drawer when narrow. The detail stays mounted
  // (hidden) underneath, so returning is instant; the author name + skeleton
  // render immediately to mask the Crossref fetch.
  const authorPane = authorView ? (
    <>
      {!isSplit && <div className={`doc-summary-backdrop${authorClosing ? " doc-summary-backdrop--closing" : ""}`} onClick={closeAuthor} aria-label="Close author papers" />}
      <aside
        className={isSplit
          ? `library-author-pane library-author-pane--docked${authorClosing ? " library-author-pane--closing" : ""}`
          : `doc-summary-pane doc-summary-pane--drop library-author-pane${authorClosing ? " doc-summary-pane--closing" : ""}`}
        aria-label="Author papers"
      >
        <div className="library-author-pane__scroll">
          <ErrorBoundary label="Author papers" resetKey={`${authorView.name}\n${authorView.doi ?? ""}`} onClose={closeAuthor}>
            <AuthorDiscoverPanel
              key={`${authorView.name}\n${authorView.doi ?? ""}`}
              author={authorView.name}
              paperDoi={authorView.doi}
              documents={documents}
              onChangeAuthor={openAuthor}
              onClose={closeAuthor}
            />
          </ErrorBoundary>
        </div>
      </aside>
    </>
  ) : null;

  // First-run: a brand-new account with nothing imported and nothing importing.
  // The hero owns the whole canvas — no split, no empty detail pane, no inert
  // toolbar chrome competing with the single "upload your first paper" action.
  //
  // A user who has joined a shared collection is NOT first-run even when they
  // own nothing: their library is populated by allSharedDocs, so suppressing the
  // toolbar/detail chrome would leave the shared cards stranded in a broken,
  // half-rendered view. sharedCollections is a synchronous prop, so it gates
  // correctly on the first render (allSharedDocs resolves a tick later).
  const isFirstRun =
    !isLoading &&
    documents.length === 0 &&
    !jobs.hasActiveImports &&
    sharedCollections.length === 0;

  // The selection actions, built once: in the toolbar on a desktop, docked
  // to the bottom of the screen on a phone.
  // One trash glyph for both delete trays.
  const trayTrashIcon = <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round"><polyline points="3 6 5 6 21 6" /><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" /><path d="M10 11v6M14 11v6M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2" /></svg>;
  const allSelected = allMatchingOwnIds.length > 0 && bulkSelected.size === allMatchingOwnIds.length;
  const bulkActions = (
    <div className="lib-bulk-bar__actions">
      {/* The one thing a hand-picked set of papers is most often for:
          asking across them. Lands in the composer with the papers
          already chipped in, so the question is the only thing left. */}
      <button
        className="lib-bulk-bar__btn lib-bulk-bar__btn--primary"
        disabled={bulkSelected.size === 0}
        onClick={askAboutSelected}
        title="Ask a question about the selected papers"
      >
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" /></svg>
        <span className="lib-bulk-bar__label">{bulkSelected.size > 1 ? `Ask about ${bulkSelected.size}` : bulkSelected.size === 1 ? "Ask about it" : "Ask"}</span>
      </button>
      <button
        className="lib-bulk-bar__btn"
        disabled={bulkSelected.size === 0}
        onClick={() => setBulkMoveOpen(true)}
        title="Add the selected papers to collections, or take them out"
      >
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" /></svg>
        <span className="lib-bulk-bar__label">Add to…</span>
      </button>
      {/* "These ones" is the most natural way into the organizer, and
          the only one that needs no scope explained: the papers are
          already chosen. */}
      <button
        className="lib-bulk-bar__btn"
        disabled={bulkSelected.size === 0}
        onClick={() => { const ids = [...bulkSelected]; exitBulkMode(); setAssistantTarget({ collection: "", documentIDs: ids }); }}
        title="Propose collections for the selected papers"
      >
        <IconOrganize />
        <span className="lib-bulk-bar__label">Organize</span>
      </button>
      <BulkSelectionActions
        selectedIds={[...bulkSelected]}
        documents={documents}
        allTags={allTags}
        isPhone={isPhone}
        onDocumentsChange={onDocumentsChange}
        onTagsChange={refreshAllTags}
      />
      <BulkDeleteButton count={bulkSelected.size} onDelete={handleBulkDelete} />
      {/* Leaving the mode is the last thing in the row, after the
          actions it ends. The keyboard hints live in the count's tooltip so
          the actions stay on one row. */}
    </div>
  );

  return (
    <div
      className={`library-unified${isSplit && !isFirstRun ? " library-unified--split" : ""}${isFirstRun ? " library-unified--firstrun" : ""}${layout === "table" ? " library-unified--table" : ""}${isSplit && !isFirstRun && !detailIdle ? " library-unified--detail-open" : ""}`}
      ref={rootRef}
      style={effectiveDetailWidth !== null
        ? ({ "--lib-detail-w": `${effectiveDetailWidth}px` } as React.CSSProperties)
        : undefined}
      onDragEnter={handleLibDragEnter}
      onDragOver={handleLibDragOver}
      onDragLeave={handleLibDragLeave}
      onDrop={handleLibDrop}
    >
      {isLibDragOver && (
        <div className="lib-drop-overlay" aria-hidden="true">
          <div className="lib-drop-overlay__card">
            <svg className="lib-drop-overlay__icon" width="40" height="40" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <polyline points="16 16 12 12 8 16" /><line x1="12" y1="12" x2="12" y2="21" /><path d="M20.39 18.39A5 5 0 0 0 18 9h-1.26A8 8 0 1 0 3 16.3" />
            </svg>
            <p className="lib-drop-overlay__title">Drop PDFs to add{dropTargetLabel}</p>
          </div>
        </div>
      )}
      <LibraryHeader
        documents={documents} kindFacetDocs={kindFacetDocs} collections={collections} filteredCount={filteredDocs.length}
        sharedCollections={sharedCollections}
        search={search} setSearch={setSearch} filterYearFrom={filterYearFrom} setFilterYearFrom={animated.setFilterYearFrom}
        filterVenues={filterVenues} setFilterVenues={animated.setFilterVenues} filterCollection={filterCollection} setFilterCollection={setFilterCollection}
        filterTags={filterTags} setFilterTags={animated.setFilterTags} sortField={sortField} sortDir={sortDir} setSortField={animated.setSortField} setSortDir={animated.setSortDir}
        onResetPaging={animated.resetPaging}
        onUploadClick={() => openUploadModal("pdf")}
        onOrganize={() => setAssistantTarget({ collection: assistantCollection })} organizeScope={organizeScope}
        allTags={allTags} searchInputRef={searchInputRef}
        bulkMode={bulkMode} onToggleBulkMode={toggleBulkMode}
        collectionColumnRedundant={collectionColumnRedundant}
        selectionControls={bulkMode ? (isPhone ? (
          /* Phone: the bar says how many and how to leave, nothing else. The
             actions dock at the bottom (the portal below), where the
             tab bar was; search is a browsing tool and steps aside. */
          <>
            <button type="button" className="lib-selbar__close" onClick={exitBulkMode} aria-label="Exit selection">
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" /></svg>
            </button>
            <span className="lib-bulk-bar__count" aria-live="polite">
              <span key={bulkSelected.size} className="lib-bulk-bar__num">{bulkSelected.size}</span> selected
            </span>
            <button
              type="button"
              className="lib-selbar__all"
              onClick={allSelected ? clearBulkSelection : selectAllMatching}
              disabled={allMatchingOwnIds.length === 0}
            >
              {allSelected ? "Deselect all" : "Select all"}
            </button>
          </>
        ) : (
          <>
            <span
              className="lib-bulk-bar__count"
              title={`Shift-click for a range · ${TOGGLE_KEY_LABEL}-click to add one · Esc to clear`}
            >
              <span key={bulkSelected.size} className="lib-bulk-bar__num">{bulkSelected.size}</span> selected
            </span>
            <button
              className="lib-bulk-bar__select-all"
              onClick={bulkSelected.size === bulkSelectableCount ? clearBulkSelection : selectAllVisible}
              disabled={bulkSelectableCount === 0}
            >
              {bulkSelected.size === bulkSelectableCount && bulkSelectableCount > 0 ? "Deselect shown" : "Select shown"}
            </button>
            {allMatchingOwnIds.length > bulkSelectableCount && bulkSelected.size !== allMatchingOwnIds.length && (
              <button className="lib-bulk-bar__select-all" onClick={selectAllMatching}>
                Select all {allMatchingOwnIds.length} matching
              </button>
            )}
            {bulkActions}
            {/* Leaving the mode is the last thing in the row on a desktop,
                after the actions it ends. It is outside the action group so a
                phone, which docks the actions to the bottom of the screen,
                can keep it in the top row beside the count. */}
            <span className="lib-toolbar__rule lib-bulk-bar__done-rule" aria-hidden="true" />
            <button className="lib-bulk-bar__select-all lib-bulk-bar__done" onClick={exitBulkMode}>
              Done
            </button>
          </>
        )) : undefined}
        density={density} onToggleDensity={toggleDensity}
        columns={columns} setColumns={setColumns} hiddenColumns={hiddenColumns}
        searching={deepSearch.loading} searchError={deepSearch.error}
        taxonomyVenues={taxonomyVenues}
        filterTaxonomyVenueIDs={filterTaxonomyVenueIDs}
        setFilterTaxonomyVenueIDs={animated.setFilterTaxonomyVenueIDs}
        filterMissingMetadata={filterMissingMetadata}
        setFilterMissingMetadata={animated.setFilterMissingMetadata}
        filterKinds={filterKinds}
        setFilterKinds={animated.setFilterKinds}
        isFirstRun={isFirstRun}
      />

      <div className="library-body">
        <div
          className={`library-list-col${listScrolled ? " library-list-col--scrolled" : ""}`}
          ref={listColRef}
          onScroll={handleListScroll}
        >
          {/* Which shelf these rows are (the sidebar that also says so can be
              hovered shut). It pins to the top of this box with the column
              heads below it, so "where am I" does not scroll off with the rows. */}
          {!isFirstRun && <ScopeBreadcrumb filteredCount={ownDocsMissing && filterCollection !== "__trash" ? null : filteredDocs.length} phone={isPhone} sortLabel={isPhone && filterCollection !== "__trash" ? sortLabel(sortField, sortDir) : undefined} />}
          {filterCollection === "__trash" ? (
            <TrashPanel
              trash={trash}
              loading={trashLoading}
              onRestore={handleRestoreFromTrash}
              onPurge={handlePurgeFromTrash}
              onEmpty={handleEmptyTrash}
            />
          ) : (
          <DocumentCardList
            documents={documents} filteredDocs={filteredDocs} visibleDocs={visibleDocs}
            hasActiveImports={jobs.hasActiveImports}
            exampleArriving={jobs.exampleShelf.active && filterCollection !== "__trash"}
            selectedDocId={bulkMode ? null : selectedDocId} focusedDocId={focusedDocId}
            newDocIds={newDocIds}
            sharedDocOwners={sharedDocOwners}
            hasMore={hasMoreDocs} onLoadMore={loadMore} totalCount={filteredDocs.length}
            autoLoadMore={!hasSearchSections}
            onCardClick={handleCardClick}
            onCardDoubleClick={openDetailInPdf}
            onCardContextMenu={(e, id, toggle) => { if (!lockedDocIds.has(id)) setCtxMenu((cur) => (toggle && cur?.docId === id ? null : { x: e.clientX, y: e.clientY, docId: id })); }}
            onCardLongPress={handleCardLongPress}
            onUploadClick={() => openUploadModal("pdf")}
            onImportZoteroClick={() => openUploadModal("zotero")}
            onFilesPicked={(files) => { setDroppedFiles(files); openUploadModal("pdf"); }}
            onLinkImported={() => { onDocumentsChange(); emitStorageChanged(); }}
            onToggleReadLater={handleToggleReadLater}
            onOpenAuthor={openAuthor}
            onDocDragStart={handleDocDragStart}
            onDocDragEnd={handleDocDragEnd}
            onViewAllReadLater={() => { setFilterCollection("__readlater"); resetPaging(); }}
            filterCollection={filterCollection}
            bulkMode={bulkMode} bulkSelected={bulkSelected}
            density={density}
            layout={layout}
            columns={shownColumns}
            onColumnFitChange={handleColumnFit}
            matchFields={matchFields}
            taxonomyVenues={taxonomyVenues}
            searchQuery={search}
            filtersActive={!!search.trim() || filterYearFrom > 0 || filterVenues.length > 0 || filterTags.length > 0
              || filterTaxonomyVenueIDs.length > 0 || filterMissingMetadata || filterKinds.length > 0}
            onClearFilters={() => {
              setSearch(""); setFilterYearFrom(0); setFilterTags([]); setFilterVenues([]); setFilterKinds([]);
              setFilterTaxonomyVenueIDs([]); setFilterMissingMetadata(false); resetPaging();
            }}
            // Read-later papers stay in the list's own order, flagged by their
            // bookmark; the sidebar's "Read later" shelf lists them on their
            // own. A pinned group would split the sort in two and disagree
            // with the shelf's count.
            showSections={false}
            sortField={sortField}
            sortDir={sortDir}
            onSortColumn={handleSortColumn}
            isLoading={isLoading}
            loadError={loadError} onRetryLoad={onRetryLoad}
            pinned={shownPicks.length > 0 || picksLoadingCount > 0 ? {
              render: (ctx) => (
                <LibraryPicksSection
                  ctx={ctx}
                  picks={shownPicks}
                  queued={libraryPicks.queued}
                  selectedId={pickView ? pickNavId(pickView.doi) : null}
                  collapsed={picksCollapsed}
                  onToggleCollapsed={togglePicksCollapsed}
                  onOpen={openPick}
                  onAdd={(p) => void addPick(p)}
                  onDismiss={dismissPick}
                  onMenu={(pos, pick) => setPickMenu((cur) => (!pick && cur && !cur.pick ? null : { ...pos, pick }))}
                  onSeeAll={seeAllPicks}
                  onSeen={libraryPicks.reportSeen}
                  onOpenAuthor={openAuthor}
                  taxonomyVenues={taxonomyVenues}
                  scoped={currentPickScope?.kind === "collection"}
                  loadingCount={picksLoadingCount}
                  shelfKey={pickScopeKey(currentPickScope)}
                />
              ),
              onSwipeLeading: (navId) => { const p = pickByNavId(navId); if (p) void addPick(p); },
            } : undefined}
          />
          )}
          {/* The rest of what the search found: people, and the reader's own
              notes and highlights, each with actions of its own. */}
          {searchActive && (
            <SearchResultSections
              query={search}
              authors={authorMatches}
              annotations={annotationMatches}
              abstracts={abstractMatches}
              onOpenAuthor={openAuthor}
              onFilterByAuthor={(name) => { setSearch(name); resetPaging(); }}
              onOpenAnnotation={openAnnotation}
              onOpenPaper={openDetail}
            />
          )}
          {/* What to do next, for a reader still finding their feet: under the
              rows, where a new library's short list leaves the room. */}
          {!isFirstRun && filteredDocs.length > 0 && !jobs.exampleShelf.active && !bulkMode && !search.trim() && !filterCollection.startsWith("__") && !filterCollection.startsWith("shared:") && (
            <LibraryNextStep
              documents={documents}
              conversationCount={conversationCount}
              onImportZotero={() => openUploadModal("zotero")}
            />
          )}
        </div>
        {/* Desktop: the detail is a sheet over the library, not a column
            beside it. It stays mounted and parks off the right edge when
            closed, so opening and closing a paper is one slide and the list
            underneath never re-flows. */}
        {isSplit && !isFirstRun && (
          <div
            className={`library-detail-col${detailIdle ? "" : " library-detail-col--open"}`}
            role="region"
            aria-label="Document detail"
            data-nav-zone="detail"
            ref={detailColRef}
            tabIndex={-1}
          >
            {/* The detail stays mounted but hidden while author discovery owns
                the sheet, so returning to the paper is instant (no refetch). */}
            <div className={`library-detail-col__detail${authorView || pickView ? " library-detail-col__detail--hidden" : ""}`}>
              {sheetPane}
            </div>
            {pickView && !authorView && <div className="library-detail-col__detail library-detail-col__pick">{renderPickPane(true)}</div>}
            {authorPane}
            {/* Drag edge. It rides the sheet's leading border, so it is
                reachable exactly while there is a sheet to resize — last in
                the sheet, so tabbing into it reaches the paper before the
                furniture. */}
            <div
              className="library-resizer"
              role="separator"
              aria-orientation="vertical"
              aria-label="Resize document pane"
              aria-valuemin={DETAIL_MIN_W}
              aria-valuemax={Math.max(DETAIL_MIN_W, rootWidth - LIST_MIN_W)}
              aria-valuenow={effectiveDetailWidth ?? Math.round(detailColRef.current?.getBoundingClientRect().width ?? DETAIL_MIN_W)}
              tabIndex={0}
              title="Drag to resize · double-click to reset"
              onPointerDown={startDetailResize}
              onDoubleClick={() => storeDetailWidth(null)}
              onKeyDown={onDetailResizeKey}
            >
              <span className="library-resizer__grip" aria-hidden="true" />
            </div>
          </div>
        )}
      </div>

      {/* Narrow screens: the detail drops in over the list as a full-viewport
          panel; author papers overlay on top of it so closing returns straight
          to the document. */}
      {!isSplit && drawerPane}
      {!isSplit && pickView && renderPickPane(false)}
      {!isSplit && authorPane}

      {pickMenu && (
        <PickContextMenu
          pick={pickMenu.pick}
          position={pickMenu}
          onClose={() => setPickMenu(null)}
          onOpen={openPick}
          onAdd={(p) => void addPick(p)}
          onDismiss={dismissPick}
          onOpenInDiscover={openPickInDiscover}
          shelf={currentPickScope?.kind === "collection" ? currentPickScope.collection : undefined}
          onExclude={(collection) => void excludeCollection(collection)}
          onHideStrip={() => void hidePicks()}
        />
      )}

      {!bulkMode && ctxMenu && (() => { const doc = documents.find((d) => d.id === ctxMenu.docId) ?? allSharedDocs.find((d) => d.id === ctxMenu.docId); return doc ? (
        <CardContextMenu
          position={ctxMenu} doc={doc}
          isOwnDoc={!!documents.find((d) => d.id === ctxMenu.docId)}
          onClose={() => setCtxMenu(null)} onView={openDetail}
          onChatWithPaper={chatWithPaper} onDelete={handleDeleteDoc}
          onMoveToCollection={(docId) => setMoveDocId(docId)}
          onToggleReadLater={handleToggleReadLater}
        />
      ) : null; })()}

      {moveDoc && (
        <MoveToCollectionModal
          docId={moveDoc.id}
          docTitle={moveDoc.description || moveDoc.file_name || "Document"}
          currentCollection={filingsOf(moveDoc)[0] ?? ""}
          memberships={[filingsOf(moveDoc)]}
          collections={collections}
          // A share on a parent reaches this paper too, so the warning counts
          // the people who can see it through any collection above it — those
          // are exactly the people a move would cut off.
          currentCollectionSharedWith={
            collectionDetails
              .filter((c) => filingsOf(moveDoc).some((path) => isInCollection(path, c.name)))
              .reduce((most, c) => Math.max(most, c.member_count ?? 0), 0)
          }
          onClose={() => setMoveDocId(null)}
          onMoved={() => { onDocumentsChange(); onCollectionsChange(); }}
        />
      )}
      {assistantTarget && (
        <LibraryAssistantModal
          collection={assistantTarget.collection}
          documentIDs={assistantTarget.documentIDs}
          collections={collections}
          collectionCounts={collectionPaperCounts}
          paperCount={assistantTarget.documentIDs?.length ?? (assistantTarget.collection === assistantCollection ? organizeScope.count : undefined)}
          onClose={() => setAssistantTarget(null)}
          onApplied={noteOrganizeApplied}
          onUndo={() => { setAssistantTarget(null); void undoOrganize(); }}
        />
      )}

      {bulkMoveOpen && (
        <MoveToCollectionModal
          docIds={[...bulkSelected]}
          docTitle={`${bulkSelected.size} paper${bulkSelected.size !== 1 ? "s" : ""}`}
          memberships={[...bulkSelected].map((id) => {
            const doc = documents.find((d) => d.id === id);
            return doc ? filingsOf(doc) : [];
          })}
          collections={collections}
          onClose={() => setBulkMoveOpen(false)}
          onMoved={() => { exitBulkMode(); onDocumentsChange(); onCollectionsChange(); }}
        />
      )}

      {showUploadModal && (() => {
        const writableShared = flattenSharedCollections(sharedCollections)
          .map(({ shared }) => shared)
          .filter((sc) => sc.permission === "write")
          .map((sc) => ({
            id: sc.id,
            name: sc.name,
            path: sharedCollectionPath(sharedCollections, sc.id) ?? sc.name,
            owner_name: sc.owner_name,
          }));
        // Pre-select the collection the user is currently viewing. The special
        // sentinel views (read-later, uncategorized, default) map to no target,
        // and a shared collection is only carried over if it's writable.
        const initialCollection =
          filterCollection === "" || filterCollection === "__readlater" || filterCollection === "__trash" || filterCollection === "__archive" || filterCollection === "__uncategorized"
            ? ""
            : filterCollection.startsWith("shared:")
            ? (writableShared.some((sc) => `shared:${sc.id}` === filterCollection) ? filterCollection : "")
            : filterCollection;
        return createPortal(
          <div
            className="upload-dialog-backdrop"
            onClick={closeUploadModal}
            // A file released just outside the dialog would otherwise be
            // opened by the browser, navigating away from the app.
            onDragOver={(e) => { if (dragHasFiles(e)) e.preventDefault(); }}
            onDrop={(e) => { if (dragHasFiles(e)) e.preventDefault(); }}
          >
            <div
              ref={(node) => { uploadDialogRef.current = node; uploadSheetRef.current = node; }}
              className="upload-dialog"
              role="dialog"
              aria-modal="true"
              aria-labelledby="upload-dialog-title"
              tabIndex={-1}
              onClick={(e) => e.stopPropagation()}
            >
              {isPhone && <div className="sheet-grab" data-sheet-handle aria-hidden="true" />}
              <UploadPage documents={documents} collections={collections} sharedCollections={writableShared} initialCollection={initialCollection} initialMode={uploadMode} initialFiles={droppedFiles ?? undefined} initialLink={sharedLink} onDocumentsChange={onDocumentsChange} onCollectionsChange={onCollectionsChange} onClose={closeUploadModal} onFileQueued={jobs.handleFileQueued} onFileTitleResolved={jobs.handleFileTitleResolved} onFileFailed={jobs.handleFileFailed} onViewDuplicate={(docId) => { closeUploadModal(); openDetail(docId); }} />
            </div>
          </div>, document.body
        );
      })()}

      {/* Portaled to <body>: a fixed bar inside the sticky header is pinned to
          the header by any transform or container query it picks up, which
          would draw this dock over the top bar. */}
      {isPhone && bulkMode && createPortal(
        <div className="lib-bulk-dock" role="toolbar" aria-label="Selection actions">{bulkActions}</div>,
        document.body,
      )}
      <BottomStack>
        {pendingDeleteDoc && pendingDeleteExpiresAt && (
          <div className="importing-tray document-delete-tray" role="status" aria-live="polite">
            <div className="importing-tray__header document-delete-tray__header">
              <span className="importing-tray__icon" aria-hidden="true">
                {trayTrashIcon}
              </span>
              <span className="importing-tray__summary-block">
                <span className="importing-tray__summary"><span className="importing-tray__summary-strong">Moved to Trash</span></span>
                <span className="importing-tray__focus"><span className="importing-tray__focus-name">{pendingDeleteDoc.description || pendingDeleteDoc.file_name || "Document"}</span></span>
              </span>
              <UndoRemaining expiresAt={pendingDeleteExpiresAt} />
              <button className="doc-hl-undo-toast__btn document-delete-tray__undo" onClick={undoDeleteDoc}>Undo</button>
            </div>
            <UndoBar expiresAt={pendingDeleteExpiresAt} totalMs={DELETE_UNDO_MS} />
          </div>
        )}

        {pendingBulkDeleteDocs.length > 0 && pendingBulkDeleteExpiresAt && (
          <div className="importing-tray document-delete-tray" role="status" aria-live="polite">
            <div className="importing-tray__header document-delete-tray__header">
              <span className="importing-tray__icon" aria-hidden="true">
                {trayTrashIcon}
              </span>
              <span className="importing-tray__summary-block">
                <span className="importing-tray__summary"><span className="importing-tray__summary-strong">{pendingBulkDeleteDocs.length} paper{pendingBulkDeleteDocs.length !== 1 ? "s" : ""} moved to Trash</span></span>
                <span className="importing-tray__focus"><span className="importing-tray__focus-name">Restorable from Trash for {trash.retentionDays} days</span></span>
              </span>
              <UndoRemaining expiresAt={pendingBulkDeleteExpiresAt} />
              <button className="doc-hl-undo-toast__btn document-delete-tray__undo" onClick={undoBulkDelete}>Undo</button>
            </div>
            <UndoBar expiresAt={pendingBulkDeleteExpiresAt} totalMs={DELETE_UNDO_MS} />
          </div>
        )}

        {/* An applied plan, and the way back out of it. Without this the only
            way to undo forty moves is forty moves. */}
        {pendingOrganize.length > 0 && pendingOrganizeExpiresAt && (
          <div className="importing-tray document-delete-tray" role="status" aria-live="polite">
            <div className="importing-tray__header document-delete-tray__header">
              <span className="importing-tray__icon" aria-hidden="true"><IconOrganize /></span>
              <span className="importing-tray__summary-block">
                <span className="importing-tray__summary"><span className="importing-tray__summary-strong">{pendingOrganize.length} paper{pendingOrganize.length !== 1 ? "s" : ""} organized</span></span>
                <span className="importing-tray__focus"><span className="importing-tray__focus-name">Filed into {new Set(pendingOrganize.map((m) => m.collection)).size} collection{new Set(pendingOrganize.map((m) => m.collection)).size !== 1 ? "s" : ""}</span></span>
              </span>
              <UndoRemaining expiresAt={pendingOrganizeExpiresAt} />
              <button className="doc-hl-undo-toast__btn document-delete-tray__undo" onClick={() => void undoOrganize()}>Undo</button>
            </div>
            <UndoBar expiresAt={pendingOrganizeExpiresAt} totalMs={ORGANIZE_UNDO_MS} />
          </div>
        )}

        {pickToast && (
          <div
            key={pickToast.key}
            className="lib-readlater-toast lib-readlater-toast--pick"
            data-swipe-dismiss
            role="status"
            aria-live="polite"
          >
            <span className="lib-readlater-toast__icon" aria-hidden="true">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor"><path d="M12 2.5l1.9 5.6 5.6 1.9-5.6 1.9L12 17.5l-1.9-5.6L4.5 10l5.6-1.9z" /></svg>
            </span>
            <div className="lib-readlater-toast__text">
              <strong>
                {pickToast.kind === "dismissed" && "Not interested"}
                {pickToast.kind === "added" && `Adding to ${pickToast.shelf}`}
                {pickToast.kind === "manual" && "Couldn't get the PDF"}
                {pickToast.kind === "hidden" && "Picks hidden"}
                {pickToast.kind === "excluded" && `No discovery picks for ${pickToast.shelf}`}
                {pickToast.kind === "unsaved" && "Couldn't save that"}
              </strong>
              <span className="lib-readlater-toast__detail">
                {pickToast.kind === "dismissed" && pickToast.title}
                {pickToast.kind === "added" && pickToast.title}
                {pickToast.kind === "manual" && pickToast.title}
                {pickToast.kind === "hidden" && "Turn them back on in Settings › Appearance."}
                {pickToast.kind === "excluded" && "Turn back on in Settings › Appearance."}
                {pickToast.kind === "unsaved" && `${pickToast.shelf} still gets discovery picks. Try again.`}
              </span>
            </div>
            {pickToast.undo && (
              <button
                type="button"
                className="lib-readlater-toast__undo doc-hl-undo-toast__btn"
                onClick={() => { const undo = pickToast.undo; setPickToast(null); undo?.(); }}
              >
                Undo
              </button>
            )}
          </div>
        )}

        {restoreToast && (
          <div key={restoreToast.key} className="lib-readlater-toast lib-readlater-toast--restore" role="status" aria-live="polite">
            <div className="lib-readlater-toast__text">
              <strong>{restoreToast.ok ? "Restored to your library" : "Couldn't restore this paper"}</strong>
              <span className="lib-readlater-toast__detail">{restoreToast.title}</span>
            </div>
          </div>
        )}

        {readLaterToast && (
          <div
            key={readLaterToast.key}
            className={`lib-readlater-toast lib-readlater-toast--${readLaterToast.kind}`}
            data-swipe-dismiss
            role="status"
            aria-live="polite"
          >
            <span className="lib-readlater-toast__icon" aria-hidden="true">
              <IconReadLater filled={readLaterToast.kind === "added"} size={16} />
            </span>
            <div className="lib-readlater-toast__text">
              <strong>
                {readLaterToast.kind === "added" && "Saved to read later"}
                {readLaterToast.kind === "removed" && "Removed from read later"}
              </strong>
              <span className="lib-readlater-toast__detail">{readLaterToast.title}</span>
            </div>
            {/* Shown only when the change happened away from the row (its
                menu, the paper's sheet), so it offers the way back. */}
            <button
              type="button"
              className="lib-readlater-toast__undo doc-hl-undo-toast__btn"
              onClick={() => {
                const { docId, kind } = readLaterToast;
                setReadLaterToast(null);
                void handleToggleReadLater(docId, kind === "removed", { viaSwipe: true });
              }}
            >
              Undo
            </button>
          </div>
        )}
      </BottomStack>
    </div>
  );
}
