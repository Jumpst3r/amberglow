import { useCallback, useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { kindOf, type WorkKind } from "../../lib/workKind";
import { createPortal } from "react-dom";
import { getCollectionColor } from "../../lib/collectionColors";
import { TOGGLE_KEY_LABEL } from "../../lib/multiSelect";
import type { UserDocument, Tag, SortField, SortDir, AcademicVenue } from "../../types/library";
import { DEFAULT_COLUMNS, type ColumnId } from "../../lib/libraryColumns";
import ColumnMenu from "./ColumnMenu";
import { findSharedCollection, flattenSharedCollections, sharedCollectionPath, type SharedCollection } from "../../lib/sharing";
import {
  IconX, IconSearch, IconMoreHorizontal, IconPlus, IconCheckSquare, IconCheck,
  IconSliders, IconOrganize,
} from "./icons";
import { venueMatchesTaxonomyVenue } from "../../lib/venueUtils";
import { filterSuggestions, type FilterSuggestion } from "../../lib/searchSuggestions";
import ExportMenu from "./ExportMenu";
import FilterMenu, { type FacetOption } from "./FilterMenu";
import MobileFilterSheet, { type SheetFacetGroup } from "./MobileFilterSheet";
import { useIsPhone, useMediaQuery } from "../../hooks/useMediaQuery";
import { countIncompleteMetadata } from "../../lib/metadataCompleteness";
import { SORT_OPTIONS } from "../../lib/librarySort";
import { useBackDismiss } from "../../hooks/useBackDismiss";
import { useSwipeDismiss } from "../../hooks/useSwipeDismiss";

interface LibraryHeaderProps {
  documents: UserDocument[];
  /** The entries the Type filter counts (the list's source, shared ones
   *  included); defaults to documents. */
  kindFacetDocs?: UserDocument[];
  collections: string[];
  /** Only to name the active shelf on a phone, where the sidebar's tree is a
   *  drawer rather than something on screen. */
  sharedCollections?: SharedCollection[];
  filteredCount: number;
  // Filter state
  search: string;
  setSearch: (s: string) => void;
  filterYearFrom: number;
  setFilterYearFrom: (y: number) => void;
  filterVenues?: string[];
  setFilterVenues?: (v: string[] | ((prev: string[]) => string[])) => void;
  filterCollection: string;
  setFilterCollection: (c: string) => void;
  filterTags: string[];
  setFilterTags: (t: string[] | ((prev: string[]) => string[])) => void;
  sortField: SortField;
  sortDir: SortDir;
  setSortField: (f: SortField) => void;
  setSortDir: (d: SortDir) => void;
  /** Filters and sort changed the result set: drop back to the first batch of
   *  rows so the list is read from the top rather than mid-scroll. */
  onResetPaging: () => void;
  // Upload
  onUploadClick: () => void;
  /** Opens the review-first assistant for organization work. */
  onOrganize?: () => void;
  /** What Organize would work on, said on the button itself: the papers it
   *  would read and where they are. A reader standing in Read later or a
   *  shared collection is not organizing what is on screen, so the button has
   *  to say what it covers. */
  organizeScope?: { name: string; count: number };
  // Tags
  allTags: Tag[];
  // Search ref
  searchInputRef: React.RefObject<HTMLInputElement | null>;
  // Bulk select
  bulkMode?: boolean;
  onToggleBulkMode?: () => void;
  /** Contextual controls shown inside the library toolbar while selecting. */
  selectionControls?: ReactNode;
  // Card density
  density?: "comfortable" | "compact";
  onToggleDensity?: () => void;
  // Table columns: the reader's choice, and the ones there is no room for.
  columns?: ColumnId[];
  setColumns?: (c: ColumnId[]) => void;
  hiddenColumns?: ColumnId[];
  /** True only when every row currently has the same collection value. */
  collectionColumnRedundant?: boolean;
  // Full-text search is still in flight. Shown as a hair-thin spinner in the
  // field itself — the list is already usable, so it must not take a line.
  searching?: boolean;
  /** Set when full-text search could not run. Titles, authors and abstracts
   *  still match locally, so this is a caveat on the field, not an error page. */
  searchError?: string;
  // Taxonomy venues from the user's field (onboarding)
  taxonomyVenues?: AcademicVenue[];
  filterTaxonomyVenueIDs?: number[];
  setFilterTaxonomyVenueIDs?: (v: number[] | ((prev: number[]) => number[])) => void;
  filterMissingMetadata?: boolean;
  setFilterMissingMetadata?: (v: boolean) => void;
  /** The kinds of work the list is narrowed to. */
  filterKinds?: WorkKind[];
  setFilterKinds?: (v: WorkKind[] | ((prev: WorkKind[]) => WorkKind[])) => void;
  // First-run: suppress the toolbar entirely so the empty-state hero owns the
  // canvas and is the only upload affordance on screen.
  isFirstRun?: boolean;
}

/** The Type facet's options, in the order the menu lists them. */
const KIND_FACETS: { kind: WorkKind; label: string }[] = [
  { kind: "paper", label: "Papers" },
  { kind: "document", label: "Reports & documents" },
  { kind: "book", label: "Books" },
  { kind: "web", label: "Web pages" },
  { kind: "media", label: "Software, data & media" },
];

/** How close together two Escapes have to be to clear every filter. */
const DOUBLE_ESCAPE_MS = 450;

function IconFolderSmall() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
    </svg>
  );
}

export default function LibraryHeader({
  documents, kindFacetDocs, collections, sharedCollections = [], filteredCount,
  search, setSearch, filterYearFrom, setFilterYearFrom,
  filterVenues = [], setFilterVenues,
  filterCollection, setFilterCollection,
  filterTags, setFilterTags, sortField, sortDir, setSortField, setSortDir,
  onResetPaging, onUploadClick, onOrganize, organizeScope, allTags, searchInputRef,
  bulkMode = false, onToggleBulkMode, selectionControls,
  density = "comfortable", onToggleDensity,
  columns = DEFAULT_COLUMNS, setColumns, hiddenColumns = [], collectionColumnRedundant = false,
  searching = false, searchError = "",
  taxonomyVenues = [], filterTaxonomyVenueIDs = [], setFilterTaxonomyVenueIDs,
  filterMissingMetadata = false, setFilterMissingMetadata,
  filterKinds = [], setFilterKinds,
  isFirstRun = false,
}: LibraryHeaderProps) {
  const [showOverflow, setShowOverflow] = useState(false);
  const overflowRef = useRef<HTMLDivElement | null>(null);
  const overflowTriggerRef = useRef<HTMLButtonElement | null>(null);
  // A phone gets a different toolbar, not a squeezed one: the facet pills and
  // the sort menu fold into one sheet. Decided here rather than by hiding half
  // in CSS, which would leave two sets of state and two dialogs for a screen
  // reader to find.
  const isPhone = useIsPhone();
  // The "/" shortcut is for a keyboard: on a phone or a touch screen neither
  // the badge nor the label mention it.
  const coarsePointer = useMediaQuery("(pointer: coarse)");
  const showSlashKey = !isPhone && !coarsePointer;
  // The toolbar, the phone menu and the organizer's title share this label,
  // which names the papers the assistant would read (not always what is on
  // screen).
  const organizeLabel = !organizeScope
    ? "Organize"
    : organizeScope.name === "unfiled"
      ? (organizeScope.count > 0 ? `Organize ${organizeScope.count} unfiled` : "Organize unfiled")
      : `Organize ${organizeScope.name}`;
  // The organizer reads the papers filed directly on a shelf, not those in its
  // nested shelves, so its count can differ from the list's: say which in the
  // tooltip rather than as an unexplained number on the button.
  const organizeTitle = !organizeScope
    ? "Plan a structure for your papers"
    : organizeScope.name === "unfiled"
      ? `File ${organizeScope.count} unfiled ${organizeScope.count === 1 ? "paper" : "papers"} into your collections`
      : `Split the ${organizeScope.count} ${organizeScope.count === 1 ? "paper" : "papers"} filed directly in ${organizeScope.name} into sub-collections`;
  // The trash is a shelf of deleted papers: facets, selection and columns act
  // on the library list and do nothing there.
  const isTrashView = filterCollection === "__trash";
  const [showShortcuts, setShowShortcuts] = useState(false);
  const [showFilterSheet, setShowFilterSheet] = useState(false);
  useEffect(() => { if (!isPhone) setShowFilterSheet(false); }, [isPhone]);
  // The scope line's sort button opens the same sheet; it lives in another
  // component, so it asks by event rather than threading the state through.
  useEffect(() => {
    if (!isPhone) return;
    const open = () => setShowFilterSheet(true);
    window.addEventListener("library:open-filters", open);
    return () => window.removeEventListener("library:open-filters", open);
  }, [isPhone]);
  // The scope line's sort label opens a short list of orders, not the whole
  // sort-and-filter sheet: changing the order is one choice, and a phone's own
  // apps make it from an action sheet.
  const [showSortSheet, setShowSortSheet] = useState(false);
  useEffect(() => {
    if (!isPhone) { setShowSortSheet(false); return; }
    const open = () => setShowSortSheet(true);
    window.addEventListener("library:open-sort", open);
    return () => window.removeEventListener("library:open-sort", open);
  }, [isPhone]);
  const closeSortSheet = useCallback(() => setShowSortSheet(false), []);
  useBackDismiss(showSortSheet ? 1 : 0, closeSortSheet);
  // Both phone sheets close by being pushed back down, like every other sheet
  // with a handle; the ⋯ sheet's back-gesture entry comes with its drag.
  const closeOverflow = useCallback(() => setShowOverflow(false), []);
  const overflowSheetRef = useSwipeDismiss<HTMLDivElement>({ onDismiss: closeOverflow, enabled: isPhone && showOverflow });
  const sortSheetRef = useSwipeDismiss<HTMLDivElement>({ onDismiss: closeSortSheet, enabled: isPhone && showSortSheet, backDismiss: false });

  // Phone: the search row slides away while the list scrolls down and comes
  // back when it scrolls up. It stays put near the top, while the field has
  // focus, and while anything it owns is open.
  const [scrollHidden, setScrollHidden] = useState(false);
  const holdChrome = showFilterSheet || showSortSheet || bulkMode;
  useEffect(() => {
    if (!isPhone || holdChrome) { setScrollHidden(false); return; }
    let last = window.scrollY;
    let raf = 0;
    const onScroll = () => {
      if (raf) return;
      raf = requestAnimationFrame(() => {
        raf = 0;
        const y = window.scrollY;
        const dy = y - last;
        if (Math.abs(dy) < 6) return;
        const focused = document.activeElement === searchInputRef.current;
        setScrollHidden(dy > 0 && y > 140 && !focused);
        last = y;
      });
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => { window.removeEventListener("scroll", onScroll); if (raf) cancelAnimationFrame(raf); };
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isPhone, holdChrome]);

  // Scroll-stick detection: shadow appears only once content scrolls beneath
  // the toolbar. A 1px sentinel above the sticky element is observed; when
  // it leaves the viewport the bar has stuck.
  const stickyRef = useRef<HTMLDivElement | null>(null);
  const [isStuck, setIsStuck] = useState(false);
  useEffect(() => {
    const el = stickyRef.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const sentinel = document.createElement("div");
    sentinel.setAttribute("aria-hidden", "true");
    sentinel.style.cssText = "position:absolute;top:0;left:0;width:1px;height:1px;pointer-events:none;";
    el.parentNode?.insertBefore(sentinel, el);
    const obs = new IntersectionObserver(
      ([entry]) => setIsStuck(!entry.isIntersecting),
      { threshold: 0 }
    );
    obs.observe(sentinel);
    return () => { obs.disconnect(); sentinel.remove(); };
  }, []);

  // "Best match" (the search's own order) is offered only while there is a
  // query.
  const sortOptions = search.trim()
    ? ([{ value: "relevance:desc" as const, label: "Best match" }, ...SORT_OPTIONS])
    : SORT_OPTIONS;
  const currentSortValue = `${sortField}:${sortDir}` as `${SortField}:${SortDir}`;
  // "?" opens the shortcut legend, as the keycap beside it promises.
  useEffect(() => {
    if (isPhone) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "?" || e.metaKey || e.ctrlKey || e.altKey) return;
      const t = e.target as HTMLElement | null;
      if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return;
      e.preventDefault();
      setShowShortcuts(true);
      setShowOverflow(true);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [isPhone]);

  useEffect(() => {
    if (!showOverflow) return;
    const onClick = (e: MouseEvent) => {
      if (overflowRef.current && !overflowRef.current.contains(e.target as Node)) {
        setShowOverflow(false);
        overflowTriggerRef.current?.focus();
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setShowOverflow(false);
        overflowTriggerRef.current?.focus();
      }
    };
    document.addEventListener("click", onClick);
    document.addEventListener("keydown", onKey);
    return () => { document.removeEventListener("click", onClick); document.removeEventListener("keydown", onKey); };
  }, [showOverflow]);

  // The year range is computed from the list already on screen, not fetched.
  const yearRange = useMemo(() => {
    let min = Infinity;
    let max = -Infinity;
    for (const d of documents) {
      const y = parseInt(d.pub_year, 10);
      if (!Number.isFinite(y)) continue;
      if (y < min) min = y;
      if (y > max) max = y;
    }
    return min === Infinity ? null : { min, max };
  }, [documents]);

  const activeFilterCount = [filterYearFrom > 0, !!filterCollection, !!search, filterTags.length > 0, filterTaxonomyVenueIDs.length > 0, filterMissingMetadata, filterKinds.length > 0].filter(Boolean).length;
  // What the facet row itself owns. The collection scope and the search query
  // live in their own rows and are not the "Clear" button's business.
  const facetFilterCount = [filterYearFrom > 0, filterTags.length > 0, filterTaxonomyVenueIDs.length > 0, filterMissingMetadata, filterKinds.length > 0].filter(Boolean).length;

  const clearFacets = () => { setFilterYearFrom(0); setFilterTags([]); setFilterTaxonomyVenueIDs?.([]); setFilterMissingMetadata?.(false); setFilterKinds?.([]); onResetPaging(); };
  const clearFilters = () => { clearFacets(); setFilterVenues?.([]); setFilterCollection(""); setSearch(""); };

  // Escape twice in quick succession clears the search and every filter,
  // the collection included. The first press still does whatever Escape does
  // where it lands (closes the paper, the suggestions); the second is the
  // reset. Listened for in the capture phase, because the controls that use
  // Escape stop it from reaching the document.
  const [clearedNote, setClearedNote] = useState("");
  const anythingToClear = activeFilterCount > 0 || filterVenues.length > 0;
  const clearAllRef = useRef<(() => void) | null>(null);
  useEffect(() => {
    clearAllRef.current = anythingToClear ? () => { clearFilters(); setClearedNote("Search and filters cleared"); } : null;
  });
  useEffect(() => {
    if (!clearedNote) return;
    const id = window.setTimeout(() => setClearedNote(""), 3000);
    return () => window.clearTimeout(id);
  }, [clearedNote]);
  useEffect(() => {
    let last = 0;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.repeat || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
      // A dialog or the reader owns its own Escapes: closing one is not half
      // of a reset.
      const t = e.target as Element | null;
      if (t?.closest?.('[role="dialog"], [aria-modal="true"]') || document.querySelector(".pdf-reading-overlay")) {
        last = 0;
        return;
      }
      const now = performance.now();
      if (last && now - last <= DOUBLE_ESCAPE_MS) {
        last = 0;
        clearAllRef.current?.();
        return;
      }
      last = now;
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);
  // The phone sheet holds the collection scope as well as the facets, so its
  // Reset takes back everything the sheet can set — a Reset that left the
  // scope on would be arguing with the section above it.

  // ── Facet options ────────────────────────────────────────────
  // Every facet in the bar is the same listbox popover, so each one only has
  // to supply rows: a label, how many documents carry it, and a swatch.

  const tagOptions = useMemo<FacetOption[]>(() => allTags.map((t) => ({
    id: t.id,
    label: t.name,
    color: t.color || undefined,
    count: documents.filter((d) => d.tags?.some((dt) => dt.id === t.id)).length,
  })), [allTags, documents]);

  const venueOptions = useMemo<FacetOption[]>(() => taxonomyVenues.map((tv) => ({
    id: String(tv.id),
    label: tv.abbreviation || tv.name,
    hint: tv.abbreviation ? tv.name : undefined,
    count: documents.filter((d) => d.venue && venueMatchesTaxonomyVenue(d.venue, tv)).length,
  })), [taxonomyVenues, documents]);

  // What kinds of work the library holds, in a fixed order, each with how
  // many there are. Only kinds actually present are offered.
  const kindOptions = useMemo<FacetOption[]>(() => {
    const counts = new Map<WorkKind, number>();
    for (const d of kindFacetDocs ?? documents) {
      const k = kindOf(d);
      counts.set(k, (counts.get(k) ?? 0) + 1);
    }
    return KIND_FACETS.filter((k) => counts.has(k.kind)).map((k) => ({ id: k.kind, label: k.label, count: counts.get(k.kind) ?? 0 }));
  }, [documents, kindFacetDocs]);

  // Newest first, and each year means "this year and later" — the filter is a
  // lower bound, so the row reads the way the result does.
  const yearOptions = useMemo<FacetOption[]>(() => {
    if (!yearRange) return [];
    const years: FacetOption[] = [];
    for (let y = yearRange.max; y >= yearRange.min; y--) {
      years.push({ id: String(y), label: String(y), count: documents.filter((d) => parseInt(d.pub_year, 10) >= y).length });
    }
    return years;
  }, [yearRange, documents]);

  // The phone sheet offers a few ranges rather than every year. Same
  // lower-bound filter underneath, so a year picked on a desktop still shows
  // here, as "Since 2014".
  const yearPresetOptions = useMemo<FacetOption[]>(() => {
    if (!yearRange) return [];
    const now = new Date().getFullYear();
    const out: FacetOption[] = [];
    for (const span of [2, 5, 10, 20]) {
      const from = now - span + 1;
      if (from <= yearRange.min) break;
      out.push({ id: String(from), label: `Last ${span} years`, hint: `${from} or later`, count: documents.filter((d) => parseInt(d.pub_year, 10) >= from).length });
    }
    if (filterYearFrom > 0 && !out.some((o) => o.id === String(filterYearFrom))) {
      out.push({ id: String(filterYearFrom), label: `Since ${filterYearFrom}`, count: documents.filter((d) => parseInt(d.pub_year, 10) >= filterYearFrom).length });
    }
    return out;
  }, [yearRange, documents, filterYearFrom]);

  // A facet only earns a slot in the bar when it can actually narrow the list:
  // one year across the whole library, or no tags at all, is not a filter.
  const hasYearFacet = yearRange !== null && yearRange.max > yearRange.min;
  const hasTagFacet = allTags.length > 0;
  // The one tag the library is filtered to, if it is filtered to exactly one:
  // what the overflow's "Export “tag”" covers.
  const exportTag = filterTags.length === 1 ? allTags.find((t) => t.id === filterTags[0]) ?? null : null;
  const hasVenueFacet = taxonomyVenues.length > 0 && !!setFilterTaxonomyVenueIDs;
  // A library of papers only has nothing for a Type filter to narrow.
  const hasKindFacet = !!setFilterKinds && (kindOptions.length > 1 || filterKinds.length > 0);

  // ── The same facets, as one phone sheet ──────────────────────
  // The pills above and the sheet below are two presentations of one filter
  // state, so they are fed from the same options: nothing can filter on a
  // phone that cannot be seen on a desktop, or the other way round.
  const toggleTag = (id: string) => {
    setFilterTags((prev) => prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]);
    onResetPaging();
  };
  const toggleKind = (id: string) => {
    const k = id as WorkKind;
    setFilterKinds?.((prev) => prev.includes(k) ? prev.filter((x) => x !== k) : [...prev, k]);
    onResetPaging();
  };
  const toggleVenue = (id: string) => {
    const n = parseInt(id, 10);
    setFilterTaxonomyVenueIDs?.((prev) => prev.includes(n) ? prev.filter((x) => x !== n) : [...prev, n]);
    onResetPaging();
  };

  const sheetGroups = useMemo<SheetFacetGroup[]>(() => {
    const groups: SheetFacetGroup[] = [];
    if (hasKindFacet) groups.push({
      key: "kind", label: "Type", options: kindOptions, selected: filterKinds,
      onToggle: toggleKind,
      onClear: () => { setFilterKinds?.([]); onResetPaging(); },
    });
    if (hasTagFacet) groups.push({
      key: "tags", label: "Tags", options: tagOptions, selected: filterTags,
      onToggle: toggleTag,
      onClear: () => { setFilterTags([]); onResetPaging(); },
    });
    if (hasYearFacet) groups.push({
      key: "year", label: "Published", mode: "single", anyLabel: "Any time",
      options: yearPresetOptions, selected: filterYearFrom > 0 ? [String(filterYearFrom)] : [],
      onToggle: (id) => { setFilterYearFrom(parseInt(id, 10)); onResetPaging(); },
      onClear: () => { setFilterYearFrom(0); onResetPaging(); },
    });
    if (hasVenueFacet) groups.push({
      key: "venue", label: "Venue", options: venueOptions,
      selected: filterTaxonomyVenueIDs.map(String),
      onToggle: toggleVenue,
      onClear: () => { setFilterTaxonomyVenueIDs?.([]); onResetPaging(); },
    });
    return groups;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hasKindFacet, hasTagFacet, hasYearFacet, hasVenueFacet, kindOptions, tagOptions, yearPresetOptions, venueOptions,
      filterKinds, filterTags, filterYearFrom, filterTaxonomyVenueIDs]);

  const incompleteMetadataCount = useMemo(() => countIncompleteMetadata(documents), [documents]);

  // The collection the list is scoped to. The phone's filter sheet names it as
  // one of its chips; the desktop states it in the sidebar and the breadcrumb.
  const activeCollectionLabel = useMemo(() => {
    if (!filterCollection) return null;
    if (filterCollection === "__readlater") return { label: "Read later", color: undefined as string | undefined };
    if (filterCollection === "__archive") return { label: "Archive", color: undefined };
    if (filterCollection === "__uncategorized") return { label: "Unfiled", color: undefined };
    if (filterCollection.startsWith("shared:")) {
      const shared = findSharedCollection(sharedCollections, filterCollection.replace("shared:", ""));
      if (!shared) return null;
      const path = sharedCollectionPath(sharedCollections, shared.id) ?? shared.name;
      return {
        label: path,
        color: getCollectionColor(path, [...collections, ...flattenSharedCollections(sharedCollections).map(({ shared: s }) => sharedCollectionPath(sharedCollections, s.id) ?? s.name)]).solid,
      };
    }
    if (!collections.includes(filterCollection)) return null;
    return { label: filterCollection, color: getCollectionColor(filterCollection, collections).solid };
  }, [filterCollection, collections, sharedCollections]);

  // What is currently narrowing the list, as removable chips. On a phone this
  // is the only place the active filters are visible — the pills that carry
  // their own state on a desktop are inside the sheet here — so each one names
  // its facet and takes itself off in one tap.
  const appliedFilters = useMemo(() => {
    const chips: { key: string; label: string; color?: string; onRemove: () => void }[] = [];
    // Scope first: it is the widest cut, and the one the sheet asks for first.
    if (activeCollectionLabel) chips.push({
      key: "collection", label: activeCollectionLabel.label, color: activeCollectionLabel.color,
      onRemove: () => { setFilterCollection(""); onResetPaging(); },
    });
    for (const k of filterKinds) {
      const opt = kindOptions.find((o) => o.id === k);
      chips.push({ key: `kind-${k}`, label: opt?.label ?? k, onRemove: () => toggleKind(k) });
    }
    for (const id of filterTags) {
      const tag = tagOptions.find((t) => t.id === id);
      if (tag) chips.push({ key: `tag-${id}`, label: tag.label, color: tag.color, onRemove: () => toggleTag(id) });
    }
    if (filterYearFrom > 0) chips.push({
      key: "year", label: `Since ${filterYearFrom}`,
      onRemove: () => { setFilterYearFrom(0); onResetPaging(); },
    });
    for (const id of filterTaxonomyVenueIDs) {
      const venue = venueOptions.find((v) => v.id === String(id));
      if (venue) chips.push({ key: `venue-${id}`, label: venue.label, onRemove: () => toggleVenue(String(id)) });
    }
    if (filterMissingMetadata) chips.push({
      key: "metadata", label: "Incomplete metadata",
      onRemove: () => { setFilterMissingMetadata?.(false); onResetPaging(); },
    });
    return chips;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeCollectionLabel, filterKinds, kindOptions, filterTags, tagOptions, filterYearFrom, filterTaxonomyVenueIDs, venueOptions, filterMissingMetadata]);

  // ── Controls shared by both toolbars ─────────────────────────
  // The search field and the "..." menu are the same control on a phone and on
  // a desktop, so they are built once and placed twice rather than written out
  // in both branches and drifting apart.

  // Phone: the sort-and-filter trigger sits inside the search field's trailing
  // edge, where a phone's own search bars keep their filter — one control row
  // instead of four equal squares.
  // The open shelf is the screen's title, and the title is how it changes:
  // it is not a filter, so it neither lights the badge nor sits in the sheet.
  const facetChips = appliedFilters.filter((c) => c.key !== "collection");
  const filterButton = (
    <button
      type="button"
      className={`lib-filter-btn${facetChips.length > 0 ? " lib-filter-btn--active" : ""}`}
      aria-haspopup="dialog"
      aria-expanded={showFilterSheet}
      /* Counts values, not facets, to match the chips underneath. */
      aria-label={facetChips.length > 0
        ? `Filter (${facetChips.length} ${facetChips.length === 1 ? "filter" : "filters"} on)`
        : "Filter"}
      title="Filter"
      onClick={() => setShowFilterSheet(true)}
    >
      <IconSliders />
      {facetChips.length > 0 && (
        <span className="lib-filter-btn__badge" aria-hidden="true">{facetChips.length}</span>
      )}
    </button>
  );

  // Typing a collection's or a tag's name offers that filter under the field:
  // picking it narrows the list to the shelf and gives the field back empty.
  const suggestListId = useId();
  const [suggestOpen, setSuggestOpen] = useState(false);
  const [suggestIndex, setSuggestIndex] = useState(-1);
  const suggestions = useMemo(() => filterSuggestions(search, {
    collections,
    sharedCollections,
    tags: allTags,
    activeCollection: filterCollection,
    activeTags: filterTags,
    collectionColor: (path) => getCollectionColor(path, collections).solid,
  }), [search, collections, sharedCollections, allTags, filterCollection, filterTags]);
  const showSuggestions = suggestOpen && suggestions.length > 0;
  const activeSuggestion = showSuggestions && suggestIndex >= 0 && suggestIndex < suggestions.length ? suggestIndex : -1;

  const applySuggestion = (s: FilterSuggestion) => {
    if (s.kind === "collection") setFilterCollection(s.value);
    else setFilterTags((prev) => (prev.includes(s.value) ? prev : [...prev, s.value]));
    setSearch("");
    onResetPaging();
    setSuggestOpen(false);
    setSuggestIndex(-1);
  };

  const onSearchKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (!showSuggestions) {
      if (e.key === "ArrowDown" && suggestions.length > 0) { e.preventDefault(); setSuggestOpen(true); setSuggestIndex(0); }
      return;
    }
    const n = suggestions.length;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setSuggestIndex(activeSuggestion < n - 1 ? activeSuggestion + 1 : 0);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setSuggestIndex(activeSuggestion > 0 ? activeSuggestion - 1 : n - 1);
    } else if (e.key === "Enter" && activeSuggestion >= 0) {
      e.preventDefault();
      applySuggestion(suggestions[activeSuggestion]);
    } else if (e.key === "Escape") {
      // Closes the menu and keeps the words; without this a search field's
      // own Escape would empty it.
      e.preventDefault();
      setSuggestOpen(false);
      setSuggestIndex(-1);
    }
  };

  const searchField = (
    <div className={`lib-searchbar__input-wrap lib-searchbar__input-wrap--signature${showSuggestions ? " lib-searchbar__input-wrap--suggesting" : ""}`}>
      <span className="lib-searchbar__icon"><IconSearch /></span>
      <input
        ref={searchInputRef}
        className="lib-searchbar__input"
        type="search"
        placeholder={isPhone ? (bulkMode ? "Refine selection" : "Search") : bulkMode ? "Refine selection…" : "Search titles, authors, abstracts, notes…"}
        value={search}
        onChange={(e) => { setSearch(e.target.value); onResetPaging(); setSuggestOpen(true); setSuggestIndex(-1); }}
        onFocus={() => setSuggestOpen(true)}
        onBlur={() => { setSuggestOpen(false); setSuggestIndex(-1); }}
        onKeyDown={onSearchKeyDown}
        role="combobox"
        aria-autocomplete="list"
        aria-expanded={showSuggestions}
        aria-controls={showSuggestions ? suggestListId : undefined}
        aria-activedescendant={activeSuggestion >= 0 ? `${suggestListId}-${activeSuggestion}` : undefined}
        aria-label="Search your library"
        aria-keyshortcuts={showSlashKey ? "/" : undefined}
      />
      {showSuggestions && (
        <ul id={suggestListId} className="lib-suggest" role="listbox" aria-label="Filter by">
          {suggestions.map((s, i) => (
            <li
              key={`${s.kind}:${s.value}`}
              id={`${suggestListId}-${i}`}
              role="option"
              aria-selected={i === activeSuggestion}
              className={`lib-suggest__option${i === activeSuggestion ? " lib-suggest__option--active" : ""}`}
              // Keep focus in the field, or its blur closes the menu before
              // the click lands.
              onMouseDown={(e) => e.preventDefault()}
              onMouseEnter={() => setSuggestIndex(i)}
              onClick={() => applySuggestion(s)}
            >
              <span className="lib-suggest__kind">{s.kind === "collection" ? "collection:" : "tag:"}</span>
              {s.color && <span className="lib-facet__dot" style={{ background: s.color }} aria-hidden="true" />}
              <span className="lib-suggest__label">{s.label}</span>
              <span className="lib-suggest__hint" aria-hidden="true">Filter</span>
            </li>
          ))}
        </ul>
      )}
      {/* Titles and authors match as you type; notes, highlights and
          abstracts come back from the server a moment later, so the wait is a
          spinner inside the field. */}
      {searching && <span className="lib-searchbar__busy spinner spinner--sm" role="status" aria-label="Still searching notes and highlights" />}
      {/* Full-text search failed; local matching still works, so this is a
          caveat on the field rather than an error. */}
      {!searching && searchError && search.trim() && (
        <span
          className="lib-searchbar__warn"
          role="status"
          title={`${searchError} Notes and highlights can't be searched right now.`}
          aria-label={`${searchError} Notes and highlights can't be searched right now.`}
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
            <line x1="12" y1="9" x2="12" y2="13" /><line x1="12" y1="17" x2="12.01" y2="17" />
          </svg>
        </span>
      )}
      {isPhone && !bulkMode && !search && filterButton}
      {search ? (
        <button className="lib-searchbar__clear" onClick={() => { setSearch(""); onResetPaging(); }} title="Clear" aria-label="Clear search">
          <IconX />
        </button>
      ) : showSlashKey ? (
        <kbd className="lib-searchbar__kbd" aria-hidden="true" title="Press / to search">/</kbd>
      ) : null}
      {isPhone && !bulkMode && search && filterButton}
    </div>
  );

  const overflowMenu = (
    <div className="lib-overflow" ref={overflowRef}>
      <button
        ref={overflowTriggerRef}
        type="button"
        className={`lib-topbar-icon-btn${showOverflow ? " lib-topbar-icon-btn--active" : ""}`}
        aria-haspopup="menu"
        aria-expanded={showOverflow}
        aria-label="More actions"
        title="More actions"
        onClick={() => setShowOverflow((v) => !v)}
      >
        <IconMoreHorizontal />
      </button>
      {/* Portalled: the sticky toolbar's backdrop-filter makes it the
          containing block for anything fixed inside it, so a backdrop left
          in here would dim the toolbar's own box and nothing else. */}
      {showOverflow && isPhone && createPortal(
        <div className="ctx-menu__backdrop lib-overflow__backdrop" onMouseDown={() => setShowOverflow(false)} aria-hidden="true" />,
        document.body,
      )}
      {showOverflow && (
        <div className="lib-tab-menu lib-overflow__menu" ref={overflowSheetRef}>
          {isPhone && (
            <div className="lib-sheet-head">
              <div className="ctree-menu__title lib-overflow__title">Library</div>
              <button type="button" className="lib-fsheet__close" onClick={closeOverflow} aria-label="Close"><IconX /></button>
            </div>
          )}
          <div role="menu" aria-label="Library actions">
            {isPhone && onOrganize && (
              <button
                type="button"
                role="menuitem"
                className="lib-tab-menu__item"
                disabled={organizeScope?.count === 0}
                onClick={() => { onOrganize(); setShowOverflow(false); }}
              >
                <IconOrganize /> {organizeLabel}
              </button>
            )}
            {/* The open collection's own menu (rename, share, new inside,
                delete). On a phone this is its only ⋯. */}
            {isPhone && collections.includes(filterCollection) && (
              <button
                type="button"
                role="menuitem"
                className="lib-tab-menu__item"
                onClick={() => { setShowOverflow(false); window.dispatchEvent(new Event("library:collection-menu")); }}
              >
                <IconFolderSmall />
                {`Manage “${filterCollection.split("/").pop()}”`}
              </button>
            )}
            {/* Selection mode keeps a toolbar button on desktop, where there is
                room for it. A phone toolbar fits three controls, and they go to
                search, the filter sheet and this menu — so bulk select moves in
                here rather than off the device. */}
            {isPhone && onToggleBulkMode && (
              <button
                type="button"
                role="menuitem"
                className="lib-tab-menu__item"
                onClick={() => { onToggleBulkMode(); setShowOverflow(false); }}
              >
                <IconCheckSquare checked={bulkMode} />
                {bulkMode ? "Exit selection mode" : "Select papers"}
              </button>
            )}
            {activeFilterCount > 0 && (
              <button
                type="button"
                role="menuitem"
                className="lib-tab-menu__item"
                onClick={() => { clearFilters(); setShowOverflow(false); }}
              >
                <IconX /> Clear search and filters
              </button>
            )}
            {documents.length > 0 && (
              <ExportMenu
                baseUrl="/api/user/collections/__all/bib"
                label="Export library"
                onExported={() => setShowOverflow(false)}
                feedScope="__all"
              />
            )}
            {/* Filtered to one tag: export just its papers. A tag is how a
                reader groups papers across collections — a thesis chapter, a
                reading-group week — and that is the bibliography they want,
                Overleaf link included. */}
            {exportTag && (
              <ExportMenu
                baseUrl={`/api/user/tags/${encodeURIComponent(exportTag.id)}/bib`}
                label={`Export “${exportTag.name}”`}
                onExported={() => setShowOverflow(false)}
                feedScope={`tag:${exportTag.id}`}
              />
            )}
            {onToggleDensity && (
              <button
                type="button"
                role="menuitemcheckbox"
                aria-checked={density === "compact"}
                className="lib-tab-menu__item lib-tab-menu__item--radio"
                onClick={() => { onToggleDensity(); setShowOverflow(false); }}
              >
                {/* A setting, so it reads as one: a fixed label with its state
                    beside it, not a label that flips to name the other state. */}
                <span className="lib-tab-menu__radio" aria-hidden="true">{density === "compact" && <IconCheck />}</span>
                {isPhone && (
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true"><line x1="4" y1="6" x2="20" y2="6" /><line x1="4" y1="12" x2="20" y2="12" /><line x1="4" y1="18" x2="20" y2="18" /></svg>
                )}
                Compact rows
              </button>
            )}
          </div>

          {/* Sort. The desktop sorts by clicking a column header, so this is
              not the primary route — it is how you reach a field whose column
              is switched off, and how a phone sorts at all when the sheet is
              not open. */}
          {!isPhone && (
            <div className="lib-overflow__group" role="menu" aria-label="Sort order">
              <span className="lib-overflow__group-title">Sort by</span>
              {sortOptions.map((opt) => {
                const selected = opt.value === currentSortValue;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    role="menuitemradio"
                    aria-checked={selected}
                    className={`lib-tab-menu__item lib-tab-menu__item--radio${selected ? " lib-tab-menu__item--on" : ""}`}
                    onClick={() => {
                      const [f, d] = opt.value.split(":") as [SortField, SortDir];
                      setSortField(f); setSortDir(d); onResetPaging(); setShowOverflow(false);
                    }}
                  >
                    <span className="lib-tab-menu__radio" aria-hidden="true">{selected && <IconCheck />}</span>
                    {opt.label}
                  </button>
                );
              })}
            </div>
          )}

          {/* Keyboard reference — a labelled, non-interactive legend, not a
              button. Lives in the menu so the shortcuts stay discoverable
              without a glyph in the toolbar pretending to be clickable. */}
          <div className="lib-overflow__shortcuts">
            <button
              type="button"
              className="lib-overflow__shortcuts-toggle"
              aria-expanded={showShortcuts}
              onClick={(e) => { e.stopPropagation(); setShowShortcuts((v) => !v); }}
            >
              <span>Keyboard shortcuts</span>
              <kbd>?</kbd>
            </button>
            {showShortcuts && (<>
            <dl className="lib-overflow__shortcuts-list">
              <div>
                <dt><kbd>/</kbd></dt>
                <dd>Search</dd>
              </div>
              <div>
                <dt><kbd>J</kbd><kbd>K</kbd></dt>
                <dd>Move through results</dd>
              </div>
              <div>
                <dt><kbd>Enter</kbd></dt>
                <dd>Open paper</dd>
              </div>
              <div>
                <dt><kbd>Esc</kbd></dt>
                <dd>Close</dd>
              </div>
              <div>
                <dt><kbd>Esc</kbd><kbd>Esc</kbd></dt>
                <dd>Clear search and filters</dd>
              </div>
            </dl>
            <p className="lib-overflow__shortcuts-note">
              With a paper open, J and K read on through the list, and the pane follows.
            </p>
            </>)}
          </div>
        </div>
      )}
    </div>
  );

  return (
    <>
    <span className="sr-only" role="status" aria-live="polite">{clearedNote}</span>
    <div className={`lib-sticky-controls${isStuck ? " is-stuck" : ""}${scrollHidden ? " is-scroll-hidden" : ""}`} ref={stickyRef}>
      {/* Selection is a state of this toolbar, not a second toolbar below it.
          Keeping search in view makes it possible to refine the current set
          without leaving selection mode. */}
      {!isFirstRun && bulkMode && selectionControls && (
      isPhone ? (
        <div className="lib-toolbar--selection lib-selbar" role="group" aria-label="Selection">
          {selectionControls}
        </div>
      ) : (
      <div className="lib-toolbar lib-toolbar--selection" role="group" aria-label="Selection actions">
        {searchField}
        <div className="lib-toolbar__selection">
          {selectionControls}
        </div>
      </div>
      )
      )}

      {!isFirstRun && !bulkMode && !isPhone && (
      <div className="lib-toolbar" role="search">
        {searchField}

        {!isTrashView && (
        <div className="lib-toolbar__facets" role="group" aria-label="Filters">
          {hasKindFacet && (
            <FilterMenu
              label="Type"
              caption="Show only"
              options={kindOptions}
              selected={filterKinds}
              onToggle={toggleKind}
              onClear={() => { setFilterKinds?.([]); onResetPaging(); }}
            />
          )}

          {hasTagFacet && (
            <FilterMenu
              label="Tags"
              caption="Papers with any of"
              options={tagOptions}
              selected={filterTags}
              onToggle={toggleTag}
              onClear={() => { setFilterTags([]); onResetPaging(); }}
              searchPlaceholder="Find a tag…"
            />
          )}

          {hasYearFacet && (
            <FilterMenu
              label="Year"
              mode="single"
              anyLabel="Any year"
              caption="Published in or after"
              options={yearOptions}
              selected={filterYearFrom > 0 ? [String(filterYearFrom)] : []}
              summary={filterYearFrom > 0 ? `Since ${filterYearFrom}` : undefined}
              onToggle={(id) => { setFilterYearFrom(parseInt(id, 10)); onResetPaging(); }}
              onClear={() => { setFilterYearFrom(0); onResetPaging(); }}
              searchPlaceholder="Jump to a year…"
            />
          )}

          {hasVenueFacet && (
            <FilterMenu
              label="Venue"
              caption="Published at any of"
              options={venueOptions}
              selected={filterTaxonomyVenueIDs.map(String)}
              onToggle={toggleVenue}
              onClear={() => { setFilterTaxonomyVenueIDs?.([]); onResetPaging(); }}
              searchPlaceholder="Find a venue…"
            />
          )}

          {facetFilterCount > 0 && (
            <button type="button" className="lib-facets__reset" onClick={clearFacets} title="Clear the filters in this row">
              Clear
            </button>
          )}
        </div>
        )}

        <div className="lib-toolbar__end">
          {!isTrashView && <span className="lib-toolbar__rule" aria-hidden="true" />}

          {/* Offered only when there is something to organize: a permanently
              greyed-out button reads as broken, not as "nothing to do". */}
          {onOrganize && !isTrashView && (organizeScope?.count ?? 1) > 0 && (
            <button
              type="button"
              className={`lib-organize-btn${organizeScope?.name === "unfiled" && organizeScope.count > 0 ? " lib-organize-btn--due" : ""}`}
              onClick={onOrganize}
              title={organizeTitle}
            >
              <IconOrganize />
              <span className="lib-organize-btn__label">{organizeLabel}</span>
            </button>
          )}

          {onToggleBulkMode && !isTrashView && (
            <button
              type="button"
              role="switch"
              aria-checked={bulkMode}
              className={`lib-select-toggle${bulkMode ? " lib-select-toggle--on" : ""}`}
              onClick={onToggleBulkMode}
              title={bulkMode ? "Exit selection mode" : `Enter selection mode (or ${TOGGLE_KEY_LABEL}-click and shift-click papers directly)`}
              aria-label={bulkMode ? "Exit selection mode" : "Select papers"}
            >
              <IconCheckSquare checked={bulkMode} />
              <span className="lib-select-toggle__label">Select</span>
            </button>
          )}

          {setColumns && !isTrashView && (
            <ColumnMenu
              chosen={columns}
              hidden={hiddenColumns}
              redundant={collectionColumnRedundant ? ["collection"] : []}
              onChange={setColumns}
            />
          )}

          {overflowMenu}

          <button className="lib-upload-btn" onClick={onUploadClick} title="Add papers" aria-label="Add papers">
            <IconPlus />
            <span className="lib-upload-btn__label">Add</span>
          </button>
        </div>
      </div>
      )}

      {/* Phone: one row of controls, everything that shapes the list behind a
          single sheet trigger, and a line of removable chips underneath while
          something is on. */}
      {!isFirstRun && !bulkMode && isPhone && (
      <div className="lib-filterbar lib-filterbar--top lib-filterbar--library" role="search">
        {searchField}

        <div className="lib-actions">
          {overflowMenu}

          {/* "+" rather than an upload glyph: on a phone this is the screen's
              add action, where every app puts its add action. */}
          <button className="lib-upload-btn" onClick={onUploadClick} title="Add papers" aria-label="Add papers">
            <IconPlus />
          </button>
        </div>

        {/* Active filters as removable chips, shown only while any is on.
            The count and the open collection are named by the scope line
            over the list, not here. */}
        {facetChips.length > 0 && (
          <div className="lib-applied">
            {facetChips.map((chip) => (
              <button
                key={chip.key}
                type="button"
                className="lib-applied__chip"
                onClick={chip.onRemove}
                aria-label={`Remove filter ${chip.label}`}
              >
                {chip.color && <span className="lib-applied__dot" style={{ background: chip.color }} aria-hidden="true" />}
                <span className="lib-applied__label">{chip.label}</span>
                <IconX />
              </button>
            ))}
            {facetChips.length > 1 && (
              <button type="button" className="lib-applied__clear" onClick={clearFacets}>
                Clear all
              </button>
            )}
          </div>
        )}
      </div>
      )}

      {isPhone && showSortSheet && createPortal(
        <>
          <div className="ctx-menu__backdrop" onMouseDown={closeSortSheet} aria-hidden="true" />
          <div className="lib-tab-menu lib-sort-sheet" role="dialog" aria-label="Sort by" ref={sortSheetRef}>
            <div className="lib-sheet-head">
              <div className="ctree-menu__title">Sort by</div>
              <button type="button" className="lib-fsheet__close" onClick={closeSortSheet} aria-label="Close"><IconX /></button>
            </div>
            <div role="menu" aria-label="Sort order">
              {sortOptions.map((opt) => {
                const selected = opt.value === currentSortValue;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    role="menuitemradio"
                    aria-checked={selected}
                    className={`lib-tab-menu__item lib-tab-menu__item--radio${selected ? " lib-tab-menu__item--on" : ""}`}
                    onClick={() => {
                      const [f, d] = opt.value.split(":") as [SortField, SortDir];
                      setSortField(f); setSortDir(d); onResetPaging(); closeSortSheet();
                    }}
                  >
                    {opt.label}
                    <span className="lib-tab-menu__radio" aria-hidden="true">{selected && <IconCheck />}</span>
                  </button>
                );
              })}
            </div>
          </div>
        </>,
        document.body,
      )}

      {isPhone && (
        <MobileFilterSheet
          open={showFilterSheet}
          onClose={() => setShowFilterSheet(false)}
          groups={sheetGroups}
          metadata={setFilterMissingMetadata ? {
            incomplete: incompleteMetadataCount,
            on: filterMissingMetadata,
            onToggle: (on) => { setFilterMissingMetadata(on); onResetPaging(); },
          } : undefined}
          activeCount={facetChips.length}
          onReset={clearFacets}
          resultCount={filteredCount}
        />
      )}

    </div>
    </>
  );
}
