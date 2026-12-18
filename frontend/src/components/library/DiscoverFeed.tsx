import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link, useNavigate } from "react-router-dom";
import { useTaxonomyVenues } from "../../lib/taxonomyVenues";
import { getCollectionColor } from "../../lib/collectionColors";
import { authorPageUrl, shortAuthors, splitAuthors } from "../../lib/authors";
import { venueMatchesTaxonomyVenue } from "../../lib/venueUtils";
import {
  DISCOVERY_LANES,
  DISCOVERY_SORT_LABELS,
  LANE_LABELS,
  collectionLabel,
  collectionOwnLabel,
  filterDiscoveries,
  hasActiveFilters,
  itemLane,
  itemLanes,
  laneSeedHeading,
  LANE_TAGS,
  feedCountLabel,
  feedHasSimilarity,
  feedPoolTitle,
  similarityMeter,
  noDiscoveryFilters,
  sortDiscoveries,
  type DiscoveryFilters,
  type DiscoveryHandledItem,
  type DiscoveryItem,
  type DiscoveryLane,
  type DiscoverySort,
} from "../../lib/discovery";
import { useDiscovery, useHandledDiscoveries } from "../../hooks/useDiscovery";
import { useTopicWatches } from "../../hooks/useTopicWatches";
import { watchesUrl } from "../../lib/watchlist";
import { noteCollectionOpened } from "../../lib/discoveryOverview";
import { useIsPhone } from "../../hooks/useMediaQuery";
import { useRowSwipe } from "../../hooks/useRowSwipe";
import { importDiscoveredPaper } from "../../lib/discoveredImport";
import PaperSwipeShell from "./PaperSwipeShell";
import { usePaperEnrichment } from "../../hooks/usePaperEnrichment";
import DiscoverDetailPane, { type DiscoverWork } from "./DiscoverDetailPane";
import FilterMenu, { type FacetOption } from "./FilterMenu";
import MobileFilterSheet, { type SheetFacetGroup } from "./MobileFilterSheet";
import { RefRowSkeletonList } from "./Skeletons";
import {
  DiscoverTableHead,
  DiscoverTableRow,
  DiscoverTableSkeleton,
} from "./DiscoverTable";
import { discoverColumns } from "../../lib/discoverColumns";
import { getOpenAccessLabel } from "../../lib/openAccess";
import { IconSearch, IconSliders, IconX } from "./icons";
import BottomStack from "../BottomStack";
import { DiscoverMark } from "./discoveryPrimitives";
import CitationMapPanel from "./CitationMapPanel";
import { buildFeedGraph, buildGraphView, outsideNodeId, type GraphNode } from "../../lib/paperGraph";
import type { MapLayout } from "../../lib/graphLayout";
import { useColumnWidths } from "../../lib/columnWidths";

/** Where the feed remembers whether its map is open. A per-browser habit, not
 *  a setting worth syncing: it depends on the screen as much as on the reader. */
const FEED_MAP_KEY = "discover.feedMap";
const FEED_MAP_LAYOUTS: MapLayout[] = ["organic", "timeline"];

function readFeedMapOpen(): boolean {
  try { return localStorage.getItem(FEED_MAP_KEY) === "1"; } catch { return false; }
}

/** How many cards the phone shows at first, and how many each scroll adds. */
const PHONE_BATCH = 12;

interface Props {
  /** The collection being explored; "" is the unfiled bucket. */
  collection: string;
  /** Every collection name, so the accent colour matches the library's. */
  collectionNames: string[];
  /** Return to the picker. */
  onBack: () => void;
  /** Bumped when the citation backfill found new data worth reloading for. */
  refreshKey: number;
  /** Phone only: the Discover tab's head (title and chips), drawn over the
   *  feed in place of a bar of its own. */
  phoneHead?: ReactNode;
  /** A paper to open once the feed has it, by DOI (the front page's links). */
  initialDoi?: string | null;
}

/**
 * One collection's discovery feed: the papers citing it, ranked and explained.
 * The collection is the page's whole scope, so there is no collection filter.
 *
 * What appears and in what order is decided on the server (backend/discovery):
 * citation overlap, recency, reading signals, then an LLM pass that reorders
 * and writes each recommendation's one-line reason. Rows stay minimal; the
 * rest is on the detail pane a row opens.
 */
export default function DiscoverFeed({ collection, collectionNames, onBack, refreshKey, phoneHead, initialDoi = null }: Props) {
  const navigate = useNavigate();
  const {
    data, loading, error, ranking, rankingSince, rankError,
    pending, applyPending, setHold, reload, regenerate,
    answer, undo, lastVerdict, clearLastVerdict, verdictError,
  } = useDiscovery(collection);
  const handled = useHandledDiscoveries(collection);
  // Topic watches live on the Watching page; the feed links there (or to a new
  // watch for this collection when it has none).
  const topicWatches = useTopicWatches();
  const watchCount = useMemo(
    () => topicWatches.watches.filter((w) => w.collection === collection).length,
    [topicWatches.watches, collection]
  );
  const openWatching = useCallback(() => {
    navigate(watchCount > 0 ? watchesUrl({ collection }) : watchesUrl({ compose: true, collection }));
  }, [navigate, watchCount, collection]);

  const [filters, setFilters] = useState<DiscoveryFilters>(noDiscoveryFilters);
  const [sortMode, setSortMode] = useState<DiscoverySort>("relevance");
  const [page, setPage] = useState(0);
  const [selectedDoi, setSelectedDoi] = useState<string | null>(null);
  const [importedDois, setImportedDois] = useState<Set<string>>(new Set());
  /** The keyboard cursor: the row j/k is standing on, open or not. */
  const [focusedDoi, setFocusedDoi] = useState<string | null>(null);
  /** Whether the list of papers already answered for is open. */
  const [showHandled, setShowHandled] = useState(false);
  /** Phone only: the sort-and-filter sheet everything in the toolbar moves into. */
  const [showFilterSheet, setShowFilterSheet] = useState(false);

  // The phone gets different controls: one field, a sheet trigger and a
  // summary line instead of the desktop's row of menus.
  const isPhone = useIsPhone();

  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const pageRef = useRef<HTMLDivElement | null>(null);
  const [isSplit, setIsSplit] = useState(false);

  // Desktop: a one-line-per-row table with the open paper beside it. Phone: a
  // list of cards and a sheet.
  const desktop = !isPhone;
  // The desktop table holds the whole feed (the server caps it at 120); the
  // phone's cards load in batches as the reader scrolls.
  const [shown, setShown] = useState(PHONE_BATCH);
  const perPage = desktop ? Number.MAX_SAFE_INTEGER : shown;

  // The table's columns follow the width the list actually has, which changes
  // every time a paper is opened and the pane takes its share.
  const tableRef = useRef<HTMLDivElement | null>(null);
  const [tableWidth, setTableWidth] = useState(960);
  const hasSimilarity = useMemo(() => feedHasSimilarity(data.items), [data.items]);
  const cols = useMemo(() => discoverColumns(tableWidth, hasSimilarity), [tableWidth, hasSimilarity]);
  const [colWidths, setColWidth] = useColumnWidths("dsc-column-widths");
  useEffect(() => {
    const el = tableRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([entry]) => setTableWidth(entry.contentRect.width));
    ro.observe(el);
    return () => ro.disconnect();
  }, [desktop]);

  /** Handled papers open as a popover on the desktop bar; this is its anchor. */
  const barRef = useRef<HTMLDivElement | null>(null);

  const { enrich, fetchEnrichment, loading: enrichLoading, error: enrichError } = usePaperEnrichment(selectedDoi);

  // The backfill runs above this component and can turn up citation data the
  // first load did not have. Only a later bump reloads: the mount already did.
  const seenRefresh = useRef(refreshKey);
  useEffect(() => {
    if (refreshKey === seenRefresh.current) return;
    seenRefresh.current = refreshKey;
    void reload();
  }, [refreshKey, reload]);

  // Venue options come from onboarding: "only show me work at venues I follow".
  const taxonomyVenues = useTaxonomyVenues();
  const [venueIDs, setVenueIDs] = useState<number[]>([]);

  // Dock the detail pane beside the list on wide pages, slide it over on narrow
  // ones. Re-attached when the skeleton is replaced so it measures real content.
  useEffect(() => {
    const el = pageRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    // Wide enough for a paper to sit beside the list rather than over it.
    const ro = new ResizeObserver(([entry]) => setIsSplit(entry.contentRect.width >= (desktop ? 720 : 900)));
    ro.observe(el);
    return () => ro.disconnect();
  }, [loading, desktop]);

  // "/" focuses search, unless the user is already typing somewhere.
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key !== "/" || e.metaKey || e.ctrlKey || e.altKey) return;
      const t = e.target as HTMLElement | null;
      if (t?.tagName === "INPUT" || t?.tagName === "TEXTAREA" || t?.isContentEditable) return;
      e.preventDefault();
      searchInputRef.current?.focus();
      searchInputRef.current?.select();
    };
    window.addEventListener("keydown", handler);
    return () => window.removeEventListener("keydown", handler);
  }, []);

  // Narrowing the list invalidates the page index, the open detail and the
  // cursor, all of which point into it.
  useEffect(() => {
    setPage(0);
    setShown(PHONE_BATCH);
    setSelectedDoi(null);
    setFocusedDoi(null);
  }, [filters, venueIDs]);

  // Reordering only invalidates the page; the open paper is found by DOI and
  // stays open.
  useEffect(() => { setPage(0); setShown(PHONE_BATCH); }, [sortMode]);

  // Whether a finished ranking may reorder the list right now. While the
  // reader is busy it is offered on the toolbar instead of moving the list.
  const readerBusy = selectedDoi !== null || page > 0 || filters.query.trim() !== "";
  useEffect(() => { setHold(readerBusy); }, [readerBusy, setHold]);

  const takeRanking = useCallback(() => { applyPending(); setPage(0); }, [applyPending]);

  const venueFilter = useMemo(() => {
    if (venueIDs.length === 0) return null;
    const selected = taxonomyVenues.filter((v) => venueIDs.includes(v.id));
    return (item: DiscoveryItem) =>
      !!item.venue && selected.some((tv) => venueMatchesTaxonomyVenue(item.venue, tv));
  }, [venueIDs, taxonomyVenues]);

  const filtered = useMemo(() => {
    let list = filterDiscoveries(data.items, filters);
    if (venueFilter) list = list.filter(venueFilter);
    return sortDiscoveries(list, sortMode);
  }, [data.items, filters, venueFilter, sortMode]);

  // A ranked feed opens on its top picks (the items with a reason); the rest
  // are one click away. A search, or a narrowing that leaves no picks, shows
  // everything.
  const [expanded, setExpanded] = useState(false);
  useEffect(() => { setExpanded(false); }, [collection]);
  const canCollapse = data.ranked
    && !filters.recommendedOnly
    && filters.query.trim() === ""
    && filtered.some((it) => !!it.reason?.trim())
    && filtered.some((it) => !it.reason?.trim());
  const collapsed = !expanded && canCollapse;
  const visible = useMemo(
    () => (collapsed ? filtered.filter((it) => !!it.reason?.trim()) : filtered),
    [collapsed, filtered]
  );
  const hiddenCount = filtered.length - visible.length;
  // Every row on screen is a pick: a "Pick" mark on each would say nothing.
  const picksOnly = collapsed || filters.recommendedOnly;

  // Memoised because the keyboard cursor's listener depends on it: a fresh
  // array every render would re-attach the document handler every render.
  const paged = useMemo(
    () => visible.slice(page * perPage, (page + 1) * perPage),
    [visible, page, perPage]
  );
  const lastPage = Math.max(0, Math.ceil(visible.length / perPage) - 1);
  const pagedRef = useRef<DiscoveryItem[]>(paged);
  pagedRef.current = paged;

  // Opening the feed marks the visit the server counts "new" papers from.
  useEffect(() => {
    if (!loading && !error) noteCollectionOpened(collection);
  }, [loading, error, collection]);

  // Open the paper named in the URL once the feed has it, then remove it from
  // the URL so Back and reloads do not reopen it.
  const openedInitial = useRef(false);
  useEffect(() => {
    if (!initialDoi || openedInitial.current || loading) return;
    openedInitial.current = true;
    const key = initialDoi.toLowerCase();
    const hit = data.items.find((it) => it.doi.toLowerCase() === key);
    if (hit) {
      if (!hit.reason?.trim()) setExpanded(true);
      setFocusedDoi(hit.doi);
      setSelectedDoi(hit.doi);
    }
    const url = new URL(window.location.href);
    url.searchParams.delete("open");
    navigate(url.pathname + url.search, { replace: true });
  }, [initialDoi, loading, data.items, navigate]);

  // The phone's next batch loads before the reader reaches the end; the button
  // under the list is the fallback without IntersectionObserver.
  const hasMore = !desktop && visible.length > shown;
  const moreRef = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    const el = moreRef.current;
    if (!el || !hasMore || typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver(([entry]) => {
      if (entry.isIntersecting) setShown((n) => n + PHONE_BATCH);
    }, { rootMargin: "600px" });
    io.observe(el);
    return () => io.disconnect();
  }, [hasMore, shown]);

  /** Where the ranking put each paper, whatever order the list is in now. */
  const rankOf = useMemo(
    () => new Map(data.items.map((it, i) => [it.doi, i + 1])),
    [data.items]
  );

  // The list's single tab stop: the cursor row, else the first row.
  const cursorDoi = focusedDoi ?? selectedDoi ?? paged[0]?.doi ?? null;

  /**
   * Hide one paper and move the cursor to the next row. If the paper was open,
   * the desktop pane moves on with the cursor; on a phone the sheet closes.
   */
  const hide = useCallback((item: DiscoveryItem) => {
    const at = paged.findIndex((it) => it.doi === item.doi);
    const next = paged[at + 1] ?? paged[at - 1];
    if (selectedDoi === item.doi) setSelectedDoi(desktop && next ? next.doi : null);
    setFocusedDoi(next ? next.doi : null);
    void answer(item, "hidden");
  }, [answer, paged, selectedDoi, desktop]);

  /**
   * Record that a paper has been sent to the library, so the next visit does
   * not recommend a paper the reader already asked for.
   */
  const noteImported = useCallback((doi: string) => {
    setImportedDois((prev) => new Set([...prev, doi.toLowerCase()]));
    const item = data.items.find((it) => it.doi.toLowerCase() === doi.toLowerCase());
    if (item) void answer(item, "saved");
  }, [answer, data.items]);

  /**
   * Add a paper straight from the list (a phone's swipe): in one step when its
   * open-access copy can be fetched, otherwise the paper opens and its pane
   * says what the import needs.
   */
  const [addingDois, setAddingDois] = useState<ReadonlySet<string>>(() => new Set());
  const addFromList = useCallback(async (item: DiscoveryItem) => {
    const key = item.doi.toLowerCase();
    setAddingDois((prev) => new Set([...prev, key]));
    const r = await importDiscoveredPaper({
      doi: item.doi, title: item.title, authors: item.authors, year: item.pub_year, collection,
    });
    setAddingDois((prev) => { const next = new Set(prev); next.delete(key); return next; });
    if (r.status === "done") { noteImported(item.doi); return; }
    setFocusedDoi(item.doi);
    setSelectedDoi(item.doi);
  }, [collection, noteImported]);

  // The phone's row gestures (PaperSwipeShell): right adds, left hides.
  const addRef = useRef(addFromList);
  addRef.current = addFromList;
  const rowSwipe = useRowSwipe({
    enabled: isPhone,
    onLeadingCommit: useCallback((doi: string) => {
      const it = pagedRef.current.find((x) => x.doi === doi);
      if (it) void addRef.current(it);
    }, []),
  });

  /**
   * j/k and the arrows move one cursor over the rendered page and Enter opens
   * it, as in the library list; `x` takes the row off the feed. At the end of
   * a page the cursor moves on to the next.
   */
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const t = e.target as HTMLElement | null;
      if (t?.tagName === "INPUT" || t?.tagName === "TEXTAREA" || t?.isContentEditable) return;

      const cursor = focusedDoi ?? selectedDoi;
      const at = cursor ? paged.findIndex((it) => it.doi === cursor) : -1;

      if (e.key === "j" || e.key === "k" || e.key === "ArrowDown" || e.key === "ArrowUp") {
        if (paged.length === 0) return;
        e.preventDefault();
        const forward = e.key === "j" || e.key === "ArrowDown";
        if (forward && at === paged.length - 1 && page < lastPage) {
          setPage(page + 1);
          setFocusedDoi(null);
          return;
        }
        if (!forward && at === 0 && page > 0) {
          setPage(page - 1);
          setFocusedDoi(null);
          return;
        }
        const nextIdx = forward
          ? (at < paged.length - 1 ? at + 1 : 0)
          : (at > 0 ? at - 1 : paged.length - 1);
        const next = paged[nextIdx];
        if (!next) return;
        setFocusedDoi(next.doi);
        // Once a paper is open the pane follows the cursor.
        if (selectedDoi) setSelectedDoi(next.doi);
        return;
      }

      if (e.key === "Enter") {
        const target = paged[at] ?? paged[0];
        if (!target) return;
        e.preventDefault();
        setFocusedDoi(target.doi);
        setSelectedDoi(target.doi);
        return;
      }

      if (e.key === "x" || e.key === "X") {
        const target = paged[at];
        if (!target) return;
        e.preventDefault();
        hide(target);
        return;
      }

      // The detail pane closes itself on Escape; here it clears the cursor,
      // so the same key walks back out of the list one step at a time.
      if (e.key === "Escape" && !selectedDoi && focusedDoi) {
        e.preventDefault();
        setFocusedDoi(null);
      }
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [paged, page, lastPage, focusedDoi, selectedDoi, hide]);

  // Real focus follows the cursor, for screen readers and scrolling.
  useEffect(() => {
    if (!focusedDoi) return;
    const el = document.querySelector<HTMLElement>(`[data-discover-doi="${CSS.escape(focusedDoi)}"]`);
    el?.scrollIntoView({ block: "nearest" });
    if (!(document.activeElement instanceof HTMLInputElement)) el?.focus({ preventScroll: true });
  }, [focusedDoi, page]);

  // A new ranking can shorten the list; a page number past its end falls back
  // to the first page. (The open paper is resolved by DOI and survives.)
  useEffect(() => {
    setPage((p) => (p === 0 || p * perPage < visible.length ? p : 0));
  }, [visible.length, perPage]);

  // Venue options that match at least one recommendation. An option nothing
  // matches is a dead end, so it is dropped unless it is already on.
  const venueOptions = useMemo(
    () =>
      taxonomyVenues
        .map((tv) => ({
          id: String(tv.id),
          label: tv.abbreviation || tv.name,
          hint: tv.abbreviation ? tv.name : undefined,
          count: data.items.filter((it) => it.venue && venueMatchesTaxonomyVenue(it.venue, tv)).length,
        }))
        .filter((o) => o.count > 0 || venueIDs.includes(Number(o.id))),
    [taxonomyVenues, data.items, venueIDs]
  );

  // The lanes this feed holds papers from, with how many each found. Only
  // worth a filter when there is more than one, or one is already on.
  const laneOptions = useMemo(() => {
    const counts = new Map<DiscoveryLane, number>();
    for (const it of data.items) for (const l of itemLanes(it)) counts.set(l, (counts.get(l) ?? 0) + 1);
    const opts = DISCOVERY_LANES
      .filter((l) => (counts.get(l) ?? 0) > 0 || filters.lanes.includes(l))
      .map((l) => ({ id: l, label: LANE_LABELS[l], count: counts.get(l) ?? 0 }));
    return opts.length > 1 || filters.lanes.length > 0 ? opts : [];
  }, [data.items, filters.lanes]);
  const toggleLane = useCallback((id: string) => {
    const lane = id as DiscoveryLane;
    setFilters((f) => ({
      ...f,
      lanes: f.lanes.includes(lane) ? f.lanes.filter((l) => l !== lane) : [...f.lanes, lane],
    }));
  }, []);

  /** How many recommendations the model singled out — the "Top picks" count. */
  const pickCount = useMemo(
    () => data.items.filter((it) => !!it.reason?.trim()).length,
    [data.items]
  );

  // The desktop facets, as sections of the phone's filter sheet.
  const sheetGroups: SheetFacetGroup[] = useMemo(() => {
    const groups: SheetFacetGroup[] = [];
    if (laneOptions.length > 0) {
      groups.push({
        key: "lane",
        label: "Source",
        options: laneOptions,
        selected: filters.lanes,
        onToggle: toggleLane,
        onClear: () => setFilters((f) => ({ ...f, lanes: [] })),
      });
    }
    if (venueOptions.length > 0) {
      groups.push({
        key: "venue",
        label: "Venue",
        options: venueOptions,
        selected: venueIDs.map(String),
        onToggle: (id) => {
          const n = Number(id);
          setVenueIDs(venueIDs.includes(n) ? venueIDs.filter((x) => x !== n) : [...venueIDs, n]);
        },
        onClear: () => setVenueIDs([]),
      });
    }
    if ((data.new_count ?? 0) > 0 || filters.newOnly) {
      groups.push({
        key: "new",
        label: "Since your last visit",
        options: [{ id: "new", label: "New", count: data.new_count ?? 0 }],
        selected: filters.newOnly ? ["new"] : [],
        onToggle: () => setFilters((f) => ({ ...f, newOnly: !f.newOnly })),
        onClear: () => setFilters((f) => ({ ...f, newOnly: false })),
      });
    }
    if (data.ranked) {
      groups.push({
        key: "picks",
        label: "Recommendation",
        options: [{ id: "top", label: "Top picks", count: pickCount }],
        selected: filters.recommendedOnly ? ["top"] : [],
        onToggle: () => setFilters((f) => ({ ...f, recommendedOnly: !f.recommendedOnly })),
        onClear: () => setFilters((f) => ({ ...f, recommendedOnly: false })),
      });
    }
    return groups;
  }, [laneOptions, toggleLane, filters.lanes, venueOptions, venueIDs, data.ranked, data.new_count, pickCount, filters.recommendedOnly, filters.newOnly]);

  /** What is narrowing the feed, as one removable chip each. */
  const appliedChips = useMemo(() => {
    const chips: { key: string; label: string; onRemove: () => void }[] = [];
    for (const lane of filters.lanes) {
      chips.push({
        key: `lane-${lane}`,
        label: LANE_LABELS[lane],
        onRemove: () => setFilters((f) => ({ ...f, lanes: f.lanes.filter((l) => l !== lane) })),
      });
    }
    for (const id of venueIDs) {
      const venue = taxonomyVenues.find((v) => v.id === id);
      chips.push({
        key: `venue-${id}`,
        label: venue ? venue.abbreviation || venue.name : "Venue",
        onRemove: () => setVenueIDs(venueIDs.filter((x) => x !== id)),
      });
    }
    if (filters.recommendedOnly) {
      chips.push({
        key: "picks",
        label: "Top picks",
        onRemove: () => setFilters((f) => ({ ...f, recommendedOnly: false })),
      });
    }
    if (filters.newOnly) {
      chips.push({
        key: "new",
        label: "New",
        onRemove: () => setFilters((f) => ({ ...f, newOnly: false })),
      });
    }
    return chips;
  }, [venueIDs, taxonomyVenues, filters.recommendedOnly, filters.newOnly, filters.lanes]);

  const selected = selectedDoi
    ? filtered.find((it) => it.doi.toLowerCase() === selectedDoi.toLowerCase())
    : undefined;

  // ── The feed's map ──────────────────────────────────────────────
  // The table's papers, drawn with the library papers each one cites. Linked
  // both ways: a row lights its dot, a dot opens its row, and what leaves the
  // table greys or leaves the map too.
  const [mapOpen, setMapOpen] = useState(readFeedMapOpen);
  const toggleMap = useCallback(() => {
    setMapOpen((open) => {
      try { localStorage.setItem(FEED_MAP_KEY, open ? "0" : "1"); } catch { /* private mode */ }
      return !open;
    });
  }, []);
  /** The row under the pointer, so its dot can be ringed. */
  const [pointedDoi, setPointedDoi] = useState<string | null>(null);
  /** A dot selected on the map that is not an open row: one of the reader's
   *  own papers, or a recommendation the filters have taken off the table. */
  const [mapPick, setMapPick] = useState<string | null>(null);
  useEffect(() => { setMapPick(null); }, [selectedDoi]);

  /**
   * Every recommendation this visit has shown, including those since hidden or
   * imported. The map is laid out over this rather than the live feed, so
   * dismissing a row does not restart the layout; departed papers are just
   * not drawn.
   */
  const [mapItems, setMapItems] = useState<DiscoveryItem[]>([]);
  useEffect(() => {
    setMapItems((prev) => {
      const latest = new Map(data.items.map((it) => [it.doi.toLowerCase(), it]));
      const seen = new Set<string>();
      let changed = false;
      const next = prev.map((it) => {
        const key = it.doi.toLowerCase();
        seen.add(key);
        const now = latest.get(key);
        if (now && now !== it) { changed = true; return now; }
        return it;
      });
      for (const it of data.items) {
        if (!seen.has(it.doi.toLowerCase())) { next.push(it); changed = true; }
      }
      return changed ? next : prev;
    });
  }, [data.items]);

  const mapView = useMemo(
    () => buildGraphView(buildFeedGraph(mapItems, collection)),
    [mapItems, collection]
  );
  const mapGone = useMemo(() => {
    const here = new Set(data.items.map((it) => outsideNodeId(it.doi)));
    const gone = new Set<string>();
    for (const it of mapItems) {
      const id = outsideNodeId(it.doi);
      if (!here.has(id)) gone.add(id);
    }
    return gone.size > 0 ? gone : null;
  }, [mapItems, data.items]);
  const visibleIds = useMemo(() => new Set(visible.map((it) => outsideNodeId(it.doi))), [visible]);
  /** While the table is narrowed, light what it kept plus the library's own
   *  papers. */
  const mapEmphasis = useMemo(() => {
    if (visible.length === data.items.length) return null;
    const lit = new Set(visibleIds);
    for (const n of mapView.nodes) if (n.in_library) lit.add(n.id);
    return lit;
  }, [visible.length, data.items.length, visibleIds, mapView.nodes]);

  const selectOnMap = useCallback((id: string | null) => {
    if (id === null) { setMapPick(null); return; }
    const item = visible.find((it) => outsideNodeId(it.doi) === id);
    if (item) {
      setMapPick(null);
      setFocusedDoi(item.doi);
      setSelectedDoi(item.doi);
    } else {
      setMapPick(id);
    }
  }, [visible]);

  const mapSelectedId = mapPick ?? (selected ? outsideNodeId(selected.doi) : null);
  const mapPointedDoi = pointedDoi ?? (focusedDoi !== selectedDoi ? focusedDoi : null);

  const selectedWork: DiscoverWork | undefined = useMemo(() => {
    if (!selected) return undefined;
    const base: DiscoverWork = {
      doi: selected.doi,
      title: selected.title,
      authors: splitAuthors(selected.authors),
      year: parseInt(selected.pub_year, 10) || 0,
      venue: selected.venue,
      type: "",
      // The feed's own count, the one its list and its "Widely cited" signal
      // were made from: one paper, one number on this page. The live lookup
      // only fills in a count the feed never had.
      ...(selected.cited_by >= 0 ? { cited_by_count: selected.cited_by } : {}),
    };
    const e = enrich[base.doi.toLowerCase()]?.data;
    if (!e) return base;
    // A citer neither source titled leaves the cached row reading "Untitled
    // paper"; borrow the title from the lazy OpenAlex lookup. Never let an empty
    // enrichment title clobber one the row already had.
    return {
      ...base,
      ...e,
      title: base.title.trim() || e.title || base.title,
      cited_by_count: base.cited_by_count ?? e.cited_by_count,
    };
  }, [selected, enrich]);

  const clearFilters = () => { setFilters(noDiscoveryFilters); setVenueIDs([]); };
  const filtersActive = hasActiveFilters(filters) || venueIDs.length > 0;

  const renderMapActions = (node: GraphNode) =>
    node.in_library ? (
      <Link className="dsc-mapcard__btn" to={`/library/doc/${encodeURIComponent(node.id)}`}>
        Open in library
      </Link>
    ) : (
      <>
        <p className="dsc-mapcard__note">Your filters have taken this paper off the list.</p>
        <button type="button" className="dsc-mapcard__btn" onClick={() => { setMapPick(null); clearFilters(); }}>
          Clear filters
        </button>
      </>
    );
  /** Open (and, the first time, fetch) the papers already answered for. */
  const toggleHandled = useCallback(() => {
    setShowHandled((open) => {
      if (!open) void handled.load();
      return !open;
    });
  }, [handled]);

  const accent = getCollectionColor(collection, collectionNames).solid;

  // The pane's own previous/next, over the same list the keyboard walks.
  const selectedAt = selected ? paged.findIndex((it) => it.doi === selected.doi) : -1;
  const step = (by: number) => {
    const next = paged[selectedAt + by];
    if (!next) return undefined;
    return () => { setFocusedDoi(next.doi); setSelectedDoi(next.doi); };
  };

  const renderDetail = (docked: boolean) =>
    selectedWork && selected ? (
      <DiscoverDetailPane
        nav={selectedAt >= 0
          ? { index: selectedAt + 1, total: paged.length, onPrev: step(-1), onNext: step(1) }
          : undefined}
        work={selectedWork}
        overlap={selected.seeds}
        overlapHeading={laneSeedHeading(selected)}
        similarity={similarityMeter(selected)}
        collection={collection}
        reason={selected.reason}
        signals={selected.signals}
        inLibrary={false}
        imported={importedDois.has(selectedWork.doi.toLowerCase())}
        onImported={noteImported}
        onHide={() => hide(selected)}
        onChangeAuthor={(name, doi) => navigate(authorPageUrl(name, doi))}
        onClose={() => setSelectedDoi(null)}
        enrichLoading={enrichLoading}
        enrichError={enrichError}
        onRetryEnrich={() => selectedDoi && fetchEnrichment(selectedDoi)}
        docked={docked}
      />
    ) : null;

  const closeHandled = useCallback(() => setShowHandled(false), []);
  useDismissable(desktop && showHandled, barRef, closeHandled);

  if (desktop) {
    const open = !!selectedWork;
    const total = data.items.length;
    const countLabel = loading ? "" : feedCountLabel(visible.length, total, collapsed);

    return (
      <>
        <div
          className={`dsc dsc--feed${open && isSplit ? " dsc--detail-open" : ""}`}
          ref={pageRef}
        >
          {/* Filters only; sorting is done by the column heads. */}
          <div className="dsc-bar" ref={barRef}>
            <Toolbar
              filters={filters}
              onFilters={setFilters}
              laneOptions={laneOptions}
              onToggleLane={toggleLane}
              venueOptions={venueOptions}
              venueIDs={venueIDs}
              onVenueIDs={setVenueIDs}
              filtersActive={filtersActive}
              onClearFilters={clearFilters}
              searchInputRef={searchInputRef}
              // "Top picks" is pointless over an empty feed.
              ranked={data.ranked && total > 0}
              newCount={data.new_count ?? 0}
              ranking={ranking}
              rankingSince={rankingSince}
              rankError={rankError}
              rankPaused={data.ranking_paused ? data.ranking_note ?? "AI ranking is paused." : null}
              hasPending={pending !== null}
              onTakeRanking={takeRanking}
              onRetryRanking={regenerate}
              handledCount={data.handled}
              handledOpen={showHandled}
              onToggleHandled={toggleHandled}
              mapAvailable={!loading && !error && total > 0}
              mapOpen={mapOpen}
              onToggleMap={toggleMap}
              watchCount={watchCount}
              onWatchTopic={openWatching}
            />

            {showHandled && (
              <div className="dsc-pop">
                <HandledPanel
                  items={handled.items}
                  loading={handled.loading}
                  error={handled.error}
                  onRestore={(doi) => { handled.forget(doi); void undo(doi); }}
                  onClose={closeHandled}
                />
              </div>
            )}

            {verdictError && (
              <p className="discover-verdict-error" role="alert">{verdictError}</p>
            )}
          </div>

          {mapOpen && !loading && !error && total > 0 && (
            <div className="dsc-feedmap">
              <CitationMapPanel
                title="Map of this feed"
                view={mapView}
                loading={false}
                error={false}
                onRetry={reload}
                collectionNames={collectionNames}
                selectedId={mapSelectedId}
                onSelect={selectOnMap}
                emphasis={mapEmphasis}
                concealed={mapGone}
                pointedId={mapPointedDoi ? outsideNodeId(mapPointedDoi) : null}
                renderActions={renderMapActions}
                // An open row has the pane beside the table; the card is for
                // what the pane does not cover.
                cardFor={(node) => node.in_library || !visibleIds.has(node.id)}
                layouts={FEED_MAP_LAYOUTS}
                hint="Each grey dot is a row below · click one to open it, or one of yours to see what cites it"
              />
            </div>
          )}

          <div className="dsc-body">
            <div className="dsc-list">
              <FeedScope
                collection={collection}
                accent={accent}
                documents={data.collection.documents}
                countLabel={countLabel}
                total={total}
                pool={data.total_candidates}
                empty={total === 0}
                loading={loading}
                onBack={onBack}
              />

              <div className="dsc-table" ref={tableRef}>
                {loading ? (
                  <>
                    <DiscoverTableHead cols={cols} widths={colWidths} sortMode={sortMode} onSort={setSortMode} onResize={setColWidth} />
                    <DiscoverTableSkeleton cols={cols} colWidths={colWidths} />
                  </>
                ) : error ? (
                  <div className="discover-empty">
                    <p>{error}</p>
                    <p className="discover-empty-hint">
                      <button type="button" className="discover-import-retry" onClick={reload}>Try again</button>
                      {" "}
                      <button type="button" className="discover-import-retry" onClick={onBack}>Back to Discover</button>
                    </p>
                  </div>
                ) : total === 0 ? (
                  <EmptyFeed
                    collection={collection}
                    withCitations={data.collection.with_citations}
                    handled={data.handled}
                    onShowHandled={() => { setShowHandled(true); void handled.load(); }}
                  />
                ) : (
                  <>
                    <DiscoverTableHead cols={cols} widths={colWidths} sortMode={sortMode} onSort={setSortMode} onResize={setColWidth} />
                    {visible.length === 0 ? (
                      <div className="discover-empty">
                        <p>Nothing matches these filters.</p>
                        <p className="discover-empty-hint">
                          <button type="button" className="discover-import-retry" onClick={clearFilters}>Clear filters</button>
                        </p>
                      </div>
                    ) : (
                      <div className="dsc-rows">
                        {paged.map((item) => (
                          <DiscoverTableRow
                            key={item.doi}
                            item={item}
                            cols={cols}
                            widths={colWidths}
                            rank={rankOf.get(item.doi) ?? 0}
                            imported={importedDois.has(item.doi.toLowerCase())}
                            selected={selectedDoi === item.doi}
                            focused={focusedDoi === item.doi}
                            tabbable={item.doi === cursorDoi}
                            taxonomyVenues={taxonomyVenues}
                            onSelect={() => { setFocusedDoi(item.doi); setSelectedDoi(item.doi); }}
                            onFocus={() => setFocusedDoi(item.doi)}
                            onHide={() => hide(item)}
                            onPoint={mapOpen ? (over) => setPointedDoi(over ? item.doi : null) : undefined}
                            showPick={!picksOnly}
                          />
                        ))}
                      </div>
                    )}

                    {canCollapse && (
                      <PicksExpander
                        collapsed={collapsed}
                        hiddenCount={hiddenCount}
                        onToggle={() => setExpanded((e) => !e)}
                      />
                    )}

                    <Provenance
                      collection={collection}
                      pool={data.total_candidates}
                      rankedAt={data.ranked_at}
                      ranking={ranking}
                      paused={data.ranking_paused ? data.ranking_note ?? null : null}
                      onRegenerate={regenerate}
                    />
                  </>
                )}
              </div>
            </div>

            {/* The open paper beside the table. One element while any paper is
                open, so walking rows swaps its contents without layout shifts. */}
            {open && isSplit && (
              <div className="dsc-detail" aria-label="Paper detail">
                {renderDetail(true)}
              </div>
            )}
          </div>

          {open && !isSplit && renderDetail(false)}

          {lastVerdict && (
            <UndoVerdict
              title={lastVerdict.item.title}
              onUndo={() => void undo(lastVerdict.item.doi, lastVerdict.item, lastVerdict.at)}
              onDismiss={clearLastVerdict}
            />
          )}
        </div>
      </>
    );
  }

  return (
    <>
      <div
        className="discover-page"
        ref={pageRef}
      >
        {/* The Discover tab's head: its title, and the chips (this
            collection's lit) that stay while the feed scrolls. */}
        {phoneHead}
        {verdictError && (
          <p className="discover-verdict-error" role="alert">{verdictError}</p>
        )}

        <PhoneToolbar
          loading={loading}
          filters={filters}
          onFilters={setFilters}
          searchInputRef={searchInputRef}
          appliedChips={appliedChips}
          filtersActive={filtersActive}
          onClearFilters={clearFilters}
          ranking={ranking}
          rankingSince={rankingSince}
          rankError={rankError}
          rankPaused={data.ranking_paused ? data.ranking_note ?? "AI ranking is paused." : null}
          hasPending={pending !== null}
          onTakeRanking={takeRanking}
          onRetryRanking={regenerate}
        />

        <PhoneMeta
          loading={loading}
          total={data.items.length}
          visible={visible.length}
          picksOnly={collapsed}
          pool={data.total_candidates}
          filterCount={appliedChips.length}
          newCount={data.new_count ?? 0}
          sortLabel={DISCOVERY_SORT_LABELS[sortMode]}
          onOpenSheet={() => setShowFilterSheet(true)}
          watchCount={watchCount}
          onWatchTopic={openWatching}
        />

        {showHandled && (
          <HandledPanel
            items={handled.items}
            loading={handled.loading}
            error={handled.error}
            onRestore={(doi) => { handled.forget(doi); void undo(doi); }}
            onClose={() => setShowHandled(false)}
          />
        )}

        <div className="discover-split">
          <div className="discover-split__main">
            <section className="discover-section">
              {loading ? (
                <RefRowSkeletonList count={6} />
              ) : error ? (
                <div className="discover-empty">
                  <p>{error}</p>
                  <p className="discover-empty-hint">
                    <button type="button" className="discover-import-retry" onClick={reload}>Try again</button>
                    {" "}
                    <button type="button" className="discover-import-retry" onClick={onBack}>Back to Discover</button>
                  </p>
                </div>
              ) : data.items.length === 0 ? (
                <EmptyFeed
                  collection={collection}
                  withCitations={data.collection.with_citations}
                  handled={data.handled}
                  onShowHandled={() => { setShowHandled(true); void handled.load(); }}
                />
              ) : (
                <>
                  {visible.length === 0 ? (
                    <div className="discover-empty">
                      <p>Nothing matches these filters.</p>
                      <p className="discover-empty-hint">
                        <button type="button" className="discover-import-retry" onClick={clearFilters}>Clear filters</button>
                      </p>
                    </div>
                  ) : (
                    <>
                      <div className="discover-ref-list" ref={rowSwipe.attach}>
                        {paged.map((item) => {
                          const key = item.doi.toLowerCase();
                          const imported = importedDois.has(key);
                          const adding = addingDois.has(key);
                          return (
                            <PaperSwipeShell
                              key={item.doi}
                              id={item.doi}
                              canAdd={!imported && !adding}
                              addLabel={`Add to ${collectionOwnLabel(collection)}`}
                              onAdd={() => { rowSwipe.close(); void addFromList(item); }}
                              onDismiss={() => { rowSwipe.close(); hide(item); }}
                            >
                              <DiscoveryCard
                                item={item}
                                imported={imported}
                                adding={adding}
                                showPick={!picksOnly}
                                selected={selectedDoi === item.doi}
                                onSelect={() => {
                                  if (rowSwipe.isSuppressingClick()) return;
                                  setFocusedDoi(item.doi);
                                  setSelectedDoi(item.doi);
                                }}
                                onHide={() => hide(item)}
                              />
                            </PaperSwipeShell>
                          );
                        })}
                      </div>
                      {hasMore ? (
                        <div className="lib-list-end" ref={moreRef}>
                          <button type="button" className="lib-list-end__more" onClick={() => setShown((n) => n + PHONE_BATCH)}>
                            Show more
                          </button>
                          <span className="lib-list-end__count" aria-live="polite">
                            {paged.length} of {visible.length}
                          </span>
                        </div>
                      ) : collapsed && hiddenCount > 0 ? (
                        <PicksExpander
                          collapsed
                          hiddenCount={hiddenCount}
                          onToggle={() => setExpanded(true)}
                        />
                      ) : visible.length > PHONE_BATCH && (
                        <div className="lib-list-end lib-list-end--done">
                          <span className="lib-list-end__count">
                            {visible.length} papers · end of feed
                          </span>
                        </div>
                      )}
                    </>
                  )}

                  <Provenance
                    collection={collection}
                    pool={data.total_candidates}
                    rankedAt={data.ranked_at}
                    ranking={ranking}
                    paused={data.ranking_paused ? data.ranking_note ?? null : null}
                    onRegenerate={regenerate}
                  />
                </>
              )}
            </section>
          </div>
        </div>

        {selectedWork && renderDetail(false)}

        <MobileFilterSheet
            open={showFilterSheet}
            onClose={() => setShowFilterSheet(false)}
            sortOptions={(Object.keys(DISCOVERY_SORT_LABELS) as DiscoverySort[])
              .filter((m) => m !== "similar" || hasSimilarity)
              .map((m) => ({
              value: m,
              label: DISCOVERY_SORT_LABELS[m],
            }))}
            sortValue={sortMode}
            onSort={(value) => setSortMode(value as DiscoverySort)}
            groups={sheetGroups}
            activeCount={appliedChips.length}
            onReset={clearFilters}
            resultCount={visible.length}
            resultNoun={{ one: "paper", many: "papers" }}
            extra={data.handled > 0 ? (
              <section className="lib-fsheet__group">
                <h3 className="lib-fsheet__group-title">Already handled</h3>
                <button
                  type="button"
                  className="lib-fsheet__scope-row"
                  onClick={() => {
                    setShowFilterSheet(false);
                    setShowHandled(true);
                    void handled.load();
                  }}
                >
                  <span className="lib-fsheet__scope-label">
                    {data.handled === 1 ? "1 paper" : `${data.handled} papers`} you hid or added
                  </span>
                  <span className="lib-fsheet__scope-hint">Show</span>
                </button>
              </section>
            ) : undefined}
          />

        {lastVerdict && (
          <UndoVerdict
            title={lastVerdict.item.title}
            onUndo={() => void undo(lastVerdict.item.doi, lastVerdict.item, lastVerdict.at)}
            onDismiss={clearLastVerdict}
          />
        )}
      </div>
    </>
  );
}

// ── The bar and the meta line (phone) ──────────────────────────────

/**
 * The foot of a feed showing its top picks only: how many other papers there
 * are, and a toggle to show or fold them.
 */
function PicksExpander({ collapsed, hiddenCount, onToggle }: {
  collapsed: boolean;
  hiddenCount: number;
  onToggle: () => void;
}) {
  return (
    <div className="lib-list-end dsc-picks-more">
      <span className="lib-list-end__count">
        {collapsed
          ? `Showing top picks · ${hiddenCount} more paper${hiddenCount === 1 ? "" : "s"} in this feed`
          : "Showing every paper"}
      </span>
      <button type="button" className="lib-list-end__more" onClick={onToggle} aria-expanded={!collapsed}>
        {collapsed ? `Show all ${hiddenCount} more` : "Show top picks only"}
      </button>
    </div>
  );
}

/**
 * The line over the first paper: counts, the link to Watching for this
 * collection, the current sort and the sort-and-filter sheet.
 */
function PhoneMeta({ loading, total, visible, picksOnly, pool, filterCount, newCount, sortLabel, onOpenSheet, watchCount, onWatchTopic }: {
  loading: boolean;
  total: number;
  visible: number;
  picksOnly: boolean;
  pool: number;
  filterCount: number;
  newCount: number;
  sortLabel: string;
  onOpenSheet: () => void;
  watchCount: number;
  onWatchTopic: () => void;
}) {
  return (
    <div className="dsc-pmeta">
      {!loading && (
        <span className="dsc-pmeta__count" aria-live="polite" title={feedPoolTitle(total, pool) || undefined}>
          {feedCountLabel(visible, total, picksOnly)}
        </span>
      )}
      {!loading && newCount > 0 && (
        <span className="dsc-pmeta__new"><span className="wch-card__dot" aria-hidden="true" />{newCount} new</span>
      )}
      <button
        type="button"
        className="dsc-pmeta__watch"
        onClick={onWatchTopic}
        aria-label={watchCount > 0
          ? `${watchCount} watched topic${watchCount === 1 ? "" : "s"} · Open Watching`
          : "Watch a topic for this collection"}
        title={watchCount > 0 ? "Topics watched for this collection" : "Watch a topic for this collection"}
      >
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12Z" /><circle cx="12" cy="12" r="3" />
        </svg>
        {/* Said in words: an eye and a "+" alone did not say "watch a topic". */}
        <span className="dsc-pmeta__watch-label">
          {watchCount > 0 ? `${watchCount} watched` : "Watch topic"}
        </span>
      </button>
      <button type="button" className="dsc-pscope__sort" onClick={onOpenSheet} aria-haspopup="dialog" aria-label={`Sorted by ${sortLabel}. Sort and filter`}>
        {sortLabel}
        <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.25" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <polyline points="8 9 12 5 16 9" /><polyline points="16 15 12 19 8 15" />
        </svg>
      </button>
      <button
        type="button"
        className={`lib-filter-btn dsc-pmeta__filter${filterCount > 0 ? " lib-filter-btn--active" : ""}`}
        aria-haspopup="dialog"
        aria-label={filterCount > 0
          ? `Sort and filter (${filterCount} ${filterCount === 1 ? "filter" : "filters"} on)`
          : "Sort and filter"}
        title="Sort and filter"
        onClick={onOpenSheet}
      >
        <IconSliders />
        {filterCount > 0 && <span className="lib-filter-btn__badge" aria-hidden="true">{filterCount}</span>}
      </button>
    </div>
  );
}

// ── Scope line (desktop) ───────────────────────────────────────────

/**
 * Which collection is open, as the first line of the list, styled like the
 * library's scope bar; the "Discover" crumb leads back out.
 */
function FeedScope({ collection, accent, documents, countLabel, total, pool, empty, loading, onBack }: {
  collection: string;
  accent: string;
  documents: number;
  countLabel: string;
  /** Papers in the feed. */
  total: number;
  /** Papers citing the collection at all: the sidebar's number. */
  pool: number;
  /** The feed has no recommendations at all. */
  empty: boolean;
  loading: boolean;
  onBack: () => void;
}) {
  const parts = collection ? collection.split("/") : [];
  const own = parts.length > 0 ? parts[parts.length - 1] : collectionLabel(collection);
  const parents = parts.slice(0, -1);

  return (
    <div className="dsc-scope" style={{ "--scope-col": accent } as React.CSSProperties}>
      <nav className="dsc-scope__crumbs" aria-label="Discovery">
        <button type="button" className="lib-scopebar__crumb dsc-scope__home" onClick={onBack} title="Back to every collection">
          <DiscoverMark />
          Discover
        </button>
        {parents.map((name, i) => (
          <span key={`${name}-${i}`} className="lib-scopebar__crumb-wrap">
            <span className="lib-scopebar__sep" aria-hidden="true">/</span>
            <span className="dsc-scope__parent">{name}</span>
          </span>
        ))}
        <span className="lib-scopebar__crumb-wrap">
          <span className="lib-scopebar__sep" aria-hidden="true">/</span>
          <h1 className="lib-scopebar__here" title={collectionLabel(collection)}>
            <span className="lib-scopebar__dot" aria-hidden="true" />
            <span className="dsc-scope__label">{own}</span>
          </h1>
        </span>
      </nav>
      {!loading && (
        <span className="lib-scopebar__meta" aria-live="polite" title={feedPoolTitle(total, pool) || undefined}>
          {countLabel}
          {/* "citing the N papers here" qualifies a count of recommendations;
              beside "No new papers" it reads as a contradiction. When the
              feed is a cut of a bigger pool, the pool is the sidebar's
              number, so it is named here too. */}
          {!empty && (
            <span className="dsc-scope__sub">
              {" · "}
              {pool > total
                ? `from ${pool.toLocaleString()} citing the ${documents === 1 ? "one paper" : `${documents} papers`} here`
                : `citing the ${documents === 1 ? "one paper" : `${documents} papers`} here`}
            </span>
          )}
        </span>
      )}
    </div>
  );
}

// ── Toolbar ────────────────────────────────────────────────────────

/**
 * The feed's toolbar: search, source, venue, top picks, new, handled, then
 * the ranking's status. Counts are on the scope line and sorting is on the
 * column heads.
 */
function Toolbar({
  filters, onFilters, laneOptions, onToggleLane, venueOptions, venueIDs, onVenueIDs,
  filtersActive, onClearFilters, searchInputRef, ranked, newCount,
  ranking, rankingSince, rankError, rankPaused, hasPending, onTakeRanking, onRetryRanking,
  handledCount, handledOpen, onToggleHandled, mapAvailable, mapOpen, onToggleMap,
  watchCount, onWatchTopic,
}: {
  filters: DiscoveryFilters;
  onFilters: (update: (f: DiscoveryFilters) => DiscoveryFilters) => void;
  /** Where papers came from; empty when the feed holds one source. */
  laneOptions: FacetOption[];
  onToggleLane: (id: string) => void;
  venueOptions: FacetOption[];
  venueIDs: number[];
  onVenueIDs: (ids: number[]) => void;
  filtersActive: boolean;
  onClearFilters: () => void;
  searchInputRef: React.RefObject<HTMLInputElement | null>;
  ranked: boolean;
  /** Papers that arrived since the previous visit. */
  newCount: number;
  ranking: boolean;
  rankingSince: number | null;
  rankError: string | null;
  /** Why the model's ranking is paused (AI credits), when it is. */
  rankPaused: string | null;
  hasPending: boolean;
  onTakeRanking: () => void;
  onRetryRanking: () => void;
  handledCount: number;
  handledOpen: boolean;
  onToggleHandled: () => void;
  /** There is a feed to draw a map of. */
  mapAvailable: boolean;
  mapOpen: boolean;
  onToggleMap: () => void;
  /** Topics watched for this collection, and the way to the watching page. */
  watchCount: number;
  onWatchTopic: () => void;
}) {
  return (
    <div className="lib-toolbar lib-toolbar--discover" role="search">
      <div className="lib-searchbar__input-wrap lib-searchbar__input-wrap--signature">
        <span className="lib-searchbar__icon"><IconSearch /></span>
        <input
          ref={searchInputRef}
          className="lib-searchbar__input"
          type="search"
          placeholder="Search title, author, venue…"
          value={filters.query}
          onChange={(e) => onFilters((f) => ({ ...f, query: e.target.value }))}
          aria-label="Search recommendations (press / to focus)"
        />
        {filters.query ? (
          <button
            className="lib-searchbar__clear"
            onClick={() => onFilters((f) => ({ ...f, query: "" }))}
            title="Clear"
            aria-label="Clear search"
          ><IconX /></button>
        ) : (
          <kbd className="lib-searchbar__kbd" aria-hidden="true">/</kbd>
        )}
      </div>

      <div className="lib-toolbar__facets" role="group" aria-label="Filters">
        {laneOptions.length > 0 && (
          <FilterMenu
            label="Source"
            options={laneOptions}
            selected={filters.lanes}
            onToggle={onToggleLane}
            onClear={() => onFilters((f) => ({ ...f, lanes: [] }))}
          />
        )}
        {venueOptions.length > 0 && (
          <FilterMenu
            label="Venue"
            options={venueOptions}
            selected={venueIDs.map(String)}
            onToggle={(id) => {
              const n = Number(id);
              onVenueIDs(venueIDs.includes(n) ? venueIDs.filter((x) => x !== n) : [...venueIDs, n]);
            }}
            onClear={() => onVenueIDs([])}
            searchPlaceholder="Find a venue…"
          />
        )}

        {ranked && (
          <button
            type="button"
            role="switch"
            aria-checked={filters.recommendedOnly}
            className={`lib-facet__trigger discover-picks-toggle${filters.recommendedOnly ? " lib-facet__trigger--active" : ""}`}
            onClick={() => onFilters((f) => ({ ...f, recommendedOnly: !f.recommendedOnly }))}
            title="Show only the papers the assistant singled out and explained"
          >
            <span className="lib-facet__label">Top picks</span>
          </button>
        )}

        {/* Only offered when something is new, or while on (so it can be
            switched off). */}
        {(newCount > 0 || filters.newOnly) && (
          <button
            type="button"
            role="switch"
            aria-checked={filters.newOnly}
            className={`lib-facet__trigger discover-new-toggle${filters.newOnly ? " lib-facet__trigger--active" : ""}`}
            onClick={() => onFilters((f) => ({ ...f, newOnly: !f.newOnly }))}
            title="Show only papers that arrived since your last visit"
          >
            <span className="lib-facet__label">New</span>
            <span className="lib-facet__count">{newCount}</span>
          </button>
        )}

        {filtersActive && (
          <button type="button" className="lib-facets__reset" onClick={onClearFilters} title="Clear every filter">
            Clear
          </button>
        )}

        {/* Papers already answered for (the feed excludes them); shown once
            there are any. */}
        {handledCount > 0 && (
          <button
            type="button"
            className={`lib-facet__trigger discover-handled-toggle${handledOpen ? " lib-facet__trigger--active" : ""}`}
            aria-expanded={handledOpen}
            onClick={onToggleHandled}
            title="Papers you've hidden or already sent to your library"
          >
            <span className="lib-facet__label">Handled</span>
            <span className="lib-facet__count">{handledCount}</span>
          </button>
        )}
      </div>

      <div className="lib-toolbar__end">
        <RankStatus
          ranking={ranking}
          rankingSince={rankingSince}
          rankError={rankError}
          rankPaused={rankPaused}
          hasPending={hasPending}
          onTake={onTakeRanking}
          onRetry={onRetryRanking}
        />

        <button
          type="button"
          className="dsc-maptoggle dsc-watchtoggle"
          onClick={onWatchTopic}
          title={watchCount > 0
            ? `${watchCount} watched topic${watchCount === 1 ? "" : "s"} · Open Watching`
            : "Watch a topic for this collection"}
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12Z" /><circle cx="12" cy="12" r="3" />
          </svg>
          {watchCount > 0 ? `Watching ${watchCount}` : "Watch a topic"}
        </button>

        {mapAvailable && (
          <button
            type="button"
            className="dsc-maptoggle"
            aria-pressed={mapOpen}
            onClick={onToggleMap}
            title={mapOpen ? "Hide the map of this feed" : "Show these papers and the ones of yours they cite, as a map"}
          >
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <circle cx="6" cy="7" r="2.5" /><circle cx="18" cy="6" r="2.5" /><circle cx="13" cy="18" r="2.5" />
              <path d="M8.3 8.1 11.6 16M16.6 8l-2.6 7.6M8.5 6.8l7-.6" />
            </svg>
            Map
          </button>
        )}
      </div>
    </div>
  );
}

// ── Toolbar, on a phone ────────────────────────────────────────────

/**
 * The phone toolbar: the search field and, when something is on, a line of
 * applied-filter chips and the ranking status. The other controls live in the
 * filter sheet. Mirrors the library's phone toolbar.
 */
function PhoneToolbar({
  loading, filters, onFilters, searchInputRef,
  appliedChips, filtersActive, onClearFilters,
  ranking, rankingSince, rankError, rankPaused, hasPending, onTakeRanking, onRetryRanking,
}: {
  loading: boolean;
  filters: DiscoveryFilters;
  onFilters: (update: (f: DiscoveryFilters) => DiscoveryFilters) => void;
  searchInputRef: React.RefObject<HTMLInputElement | null>;
  appliedChips: { key: string; label: string; onRemove: () => void }[];
  filtersActive: boolean;
  onClearFilters: () => void;
  ranking: boolean;
  rankingSince: number | null;
  rankError: string | null;
  /** Why the model's ranking is paused (AI credits), when it is. */
  rankPaused: string | null;
  hasPending: boolean;
  onTakeRanking: () => void;
  onRetryRanking: () => void;
}) {
  // The second line only shows while there is a filter or ranking state.
  const showApplied = !loading && (
    appliedChips.length > 0 || filtersActive || ranking || hasPending || !!rankError || !!rankPaused
  );

  return (
    <div className="lib-filterbar lib-filterbar--top lib-filterbar--discover dsc-psearch" role="search">
      <div className="lib-searchbar__input-wrap lib-searchbar__input-wrap--signature">
        <span className="lib-searchbar__icon"><IconSearch /></span>
        <input
          ref={searchInputRef}
          className="lib-searchbar__input"
          type="search"
          enterKeyHint="search"
          placeholder="Search these papers…"
          value={filters.query}
          onChange={(e) => onFilters((f) => ({ ...f, query: e.target.value }))}
          aria-label="Search recommendations"
        />
        {filters.query && (
          <button
            className="lib-searchbar__clear"
            onClick={() => onFilters((f) => ({ ...f, query: "" }))}
            title="Clear"
            aria-label="Clear search"
          ><IconX /></button>
        )}
      </div>

      {showApplied && (
        <div className="lib-applied">
          {appliedChips.map((chip) => (
            <button
              key={chip.key}
              type="button"
              className="lib-applied__chip"
              onClick={chip.onRemove}
              aria-label={`Remove filter ${chip.label}`}
            >
              <span className="lib-applied__label">{chip.label}</span>
              <IconX />
            </button>
          ))}

          {filtersActive && (
            <button type="button" className="lib-applied__clear" onClick={onClearFilters}>
              Clear
            </button>
          )}

          <RankStatus
            ranking={ranking}
            rankingSince={rankingSince}
            rankError={rankError}
            rankPaused={rankPaused}
            hasPending={hasPending}
            onTake={onTakeRanking}
            onRetry={onRetryRanking}
          />
        </div>
      )}
    </div>
  );
}

/** Close a popover on outside click or Escape. */
function useDismissable(open: boolean, ref: React.RefObject<HTMLElement | null>, close: () => void) {
  useEffect(() => {
    if (!open) return;
    const onClick = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) close();
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") close(); };
    document.addEventListener("mousedown", onClick);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onClick);
      document.removeEventListener("keydown", onKey);
    };
  }, [open, ref, close]);
}

// ── Ranking status ─────────────────────────────────────────────────

/**
 * What the ranking pass is doing, in one non-blocking toolbar slot: working,
 * working longer than expected, finished but held back (so it does not
 * reshuffle a list being read), or failed. The pass can take up to a minute.
 */
function RankStatus({ ranking, rankingSince, rankError, rankPaused, hasPending, onTake, onRetry }: {
  ranking: boolean;
  rankingSince: number | null;
  rankError: string | null;
  rankPaused: string | null;
  hasPending: boolean;
  onTake: () => void;
  onRetry: () => void;
}) {
  // Ticks only while a pass runs, every two seconds: it changes one word.
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    if (!ranking || rankingSince === null) { setSlow(false); return; }
    const id = setInterval(() => setSlow(Date.now() - rankingSince > 10_000), 2000);
    return () => clearInterval(id);
  }, [ranking, rankingSince]);

  // The slot is always mounted: several screen readers ignore a live region
  // that is inserted already filled.
  return (
    <span className="discover-rank-slot" role="status" aria-live="polite">
      {hasPending ? (
        <button
          type="button"
          className="discover-rank-status discover-rank-status--ready"
          onClick={onTake}
          title="New ranking ready. Click to apply it."
        >
          <span className="discover-rank-status__dot" aria-hidden="true" />
          New order ready
        </button>
      ) : ranking ? (
        <span className="discover-rank-status">
          <span className="spinner" style={{ width: 11, height: 11, borderWidth: 2 }} aria-hidden="true" />
          {slow ? "Still ranking…" : "Ranking…"}
        </span>
      ) : rankPaused ? (
        // Not an error and nothing to retry: the feed below is in its own
        // order until the credits renew.
        <span className="discover-rank-status discover-rank-status--muted" title={rankPaused}>
          AI ranking paused
        </span>
      ) : rankError ? (
        <span className="discover-rank-status discover-rank-status--muted">
          Ranking unavailable
          <button type="button" className="discover-rank-status__action" onClick={onRetry}>Retry</button>
        </span>
      ) : null}
    </span>
  );
}

// ── Provenance ─────────────────────────────────────────────────────

/**
 * Where the feed comes from and when it was last ranked, as a footnote below
 * the list.
 */
function Provenance({ collection, pool, rankedAt, ranking, paused, onRegenerate }: {
  collection: string;
  pool: number;
  rankedAt?: string;
  ranking: boolean;
  /** Why ranking is paused (AI credits), when it is. */
  paused?: string | null;
  onRegenerate: () => void;
}) {
  const [showSource, setShowSource] = useState(false);

  return (
    <div className="discover-brief">
      <p className="discover-brief__meta">
        <button
          type="button"
          className="discover-brief__link"
          aria-expanded={showSource}
          onClick={() => setShowSource((v) => !v)}
        >
          Where these come from
        </button>
        {rankedAt && (
          <span title={new Date(rankedAt).toLocaleString()}>
            Ranked {relativeTime(rankedAt)}
          </span>
        )}
        {/* The toolbar shows ranking progress; this stays a plain action. */}
        {!paused && (
          <button
            type="button"
            className="discover-brief__link"
            onClick={onRegenerate}
            disabled={ranking}
          >
            Rank again
          </button>
        )}
      </p>
      {paused && <p className="discover-brief__meta" role="note">{paused}</p>}

      {showSource && (
        <div className="discover-brief__source">
          <p>
            Papers that cite {collectionLabel(collection)} but aren't in your library
            {pool > 0 ? ` (${pool.toLocaleString()} right now)` : ""}, from OpenCitations and OpenAlex.
          </p>
          <p>
            Ranked by how many of your papers each builds on, recency, and your recent reading. A language
            model reorders the top picks and writes the line under each.
          </p>
        </div>
      )}
    </div>
  );
}

function relativeTime(iso: string): string {
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return "recently";
  const mins = Math.round((Date.now() - then) / 60000);
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins}m ago`;
  const hours = Math.round(mins / 60);
  if (hours < 24) return `${hours}h ago`;
  return `${Math.round(hours / 24)}d ago`;
}

// ── Feed card (phone) ──────────────────────────────────────────────

/**
 * One recommendation, on a phone: title, byline, the assistant's reason when
 * there is one, and a tag line saying why it is here. Its one control is
 * "not relevant", so a recommendation can be answered in one tap.
 */
export function DiscoveryCard({ item, imported, adding = false, selected, onSelect, onHide, showPick = true }: {
  item: DiscoveryItem;
  imported: boolean;
  /** Mark the assistant's picks; off where every card is one. */
  showPick?: boolean;
  /** Its import is being asked for right now (a swipe). */
  adding?: boolean;
  selected: boolean;
  onSelect: () => void;
  onHide: () => void;
}) {
  const title = item.title?.trim() || "Untitled paper";
  const reason = item.reason?.trim();
  const oaLabel = getOpenAccessLabel(item.doi);
  const byline = [item.authors ? shortAuthors(item.authors) : "", [item.venue, item.pub_year].filter(Boolean).join(" ")]
    .filter(Boolean)
    .join(" · ");
  // Without a reason, show the strongest factual signal that is not the
  // overlap already on the tag line.
  const fact = reason ? "" : item.signals.find((s, i) => i > 0 || !s.startsWith("Cites ")) ?? "";
  const laneTag = LANE_TAGS[itemLane(item)];

  return (
    <article
      className={`dsc-card${selected ? " dsc-card--selected" : ""}${imported ? " dsc-card--imported" : ""}`}
      data-discover-doi={item.doi}
      role="button"
      tabIndex={0}
      aria-label={title}
      aria-current={selected ? "true" : undefined}
      onClick={onSelect}
      onKeyDown={(e) => {
        if (e.target !== e.currentTarget) return;
        if (e.key !== "Enter" && e.key !== " ") return;
        e.preventDefault();
        onSelect();
      }}
    >
      <div className="dsc-card__body">
        <h3 className={`dsc-card__title${item.title?.trim() ? "" : " dsc-card__title--untitled"}`}>
          {/* Found since the last visit: the same dot Watching's cards wear. */}
          {item.is_new && <span className="wch-card__dot dsc-card__new" aria-label="New" />}
          {title}
        </h3>
        {byline && <p className="dsc-card__byline">{byline}</p>}
        {reason && <p className="dsc-card__why">{reason}</p>}
        <p className="dsc-card__tags">
          {laneTag && <span className="dsc-row__lane">{laneTag}</span>}
          {item.overlap > 0 && itemLane(item) === "cites" && (
            <span className="dsc-card__cites">
              Cites {item.overlap} of your papers
            </span>
          )}
          {reason && showPick && (
            <span className="dsc-row__pick">
              Pick
            </span>
          )}
          {oaLabel && <span className={`discover-oa-badge discover-oa-badge--${oaLabel.toLowerCase()}`}>{oaLabel}</span>}
          {imported && <span className="dsc-row__queued">Queued</span>}
          {adding && !imported && <span className="dsc-row__queued dsc-card__adding">Adding…</span>}
          {fact && <span className="dsc-card__fact">{fact}</span>}
        </p>
      </div>
      <button
        type="button"
        className="dsc-card__hide"
        aria-label={`Hide ${title} from this collection`}
        onClick={(e) => { e.stopPropagation(); onHide(); }}
        onKeyDown={(e) => e.stopPropagation()}
      >
        <IconX />
      </button>
    </article>
  );
}

// ── Answers already given ──────────────────────────────────────────

/**
 * Everything the reader has hidden or sent to the library from this
 * collection, each restorable, so a mis-click is recoverable. Opens under the
 * toolbar rather than over the feed, so the reader keeps their place.
 */
function HandledPanel({ items, loading, error, onRestore, onClose }: {
  items: DiscoveryHandledItem[];
  loading: boolean;
  error: boolean;
  onRestore: (doi: string) => void;
  onClose: () => void;
}) {
  return (
    <div className="discover-handled" role="region" aria-label="Papers you have handled">
      <div className="discover-handled__head">
        <span className="discover-handled__title">Already handled</span>
        <button type="button" className="discover-handled__close icon-btn" onClick={onClose} aria-label="Close">
          <IconX />
        </button>
      </div>

      {loading ? (
        <p className="discover-handled__note">Loading…</p>
      ) : error ? (
        <p className="discover-handled__note">Couldn't load these.</p>
      ) : items.length === 0 ? (
        <p className="discover-handled__note">Nothing yet.</p>
      ) : (
        <ul className="discover-handled__list">
          {items.map((it) => (
            <li key={it.doi} className="discover-handled__item">
              <span className={`discover-handled__state discover-handled__state--${it.state}`}>
                {it.state === "saved" ? "Added" : "Hidden"}
              </span>
              <span className="discover-handled__label" title={it.title || it.doi}>
                {it.title?.trim() || it.doi}
              </span>
              <button type="button" className="discover-handled__restore" onClick={() => onRestore(it.doi)}>
                Restore
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/**
 * The undo offer for the paper just hidden, styled as the library's delete
 * toast. It clears itself after 9 s.
 */
export function UndoVerdict({ title, onUndo, onDismiss }: {
  title: string;
  onUndo: () => void;
  onDismiss: () => void;
}) {
  useEffect(() => {
    const id = setTimeout(onDismiss, 9000);
    return () => clearTimeout(id);
  }, [onDismiss, title]);

  return (
    <BottomStack>
    <div className="doc-hl-undo-toast doc-hl-undo-toast--fixed" role="status" aria-live="polite">
      <span className="discover-undo__label">Hidden: {title?.trim() || "Untitled paper"}</span>
      <button className="doc-hl-undo-toast__btn" onClick={onUndo}>Undo</button>
    </div>
    </BottomStack>
  );
}

// ── Empty states ───────────────────────────────────────────────────

/**
 * Nothing to show, and which of the three reasons it is: citation data not
 * yet arrived, every citer already in the library, or the reader answered
 * for everything (with a link to what they handled).
 */
function EmptyFeed({ collection, withCitations, handled, onShowHandled }: {
  collection: string;
  withCitations: number;
  handled: number;
  onShowHandled: () => void;
}) {
  return (
    <div className="discover-empty">
      {/* The collection's own name, not its full path. */}
      <p>Nothing new for {collectionOwnLabel(collection)}.</p>
      {withCitations === 0 ? (
        <p className="discover-empty-hint">
          Citation data hasn't arrived yet.
        </p>
      ) : handled > 0 ? (
        <p className="discover-empty-hint">
          You've been through {handled === 1 ? "the one paper" : `all ${handled} papers`} citing this
          collection.{" "}
          <button type="button" className="discover-import-retry" onClick={onShowHandled}>
            See what you handled
          </button>
        </p>
      ) : (
        <p className="discover-empty-hint">
          Everything citing this collection is already somewhere in your library.
        </p>
      )}
    </div>
  );
}
