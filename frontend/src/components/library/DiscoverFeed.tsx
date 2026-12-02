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
  feedHasSimilarity,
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
 *
 * The reader has already chosen this collection, and that choice is the page's
 * entire scope — every row cites a paper in it, every count is about it, and
 * the assistant's reasoning was written against it. There is no collection
 * filter here because there is nothing to filter: mixing collections and then
 * offering chips to unmix them is what this replaced.
 *
 * Everything that decides *what* appears and *in what order* lives on the
 * server (backend/discovery) — citation overlap within the collection, recency,
 * reading signals, then an LLM pass that rewrites the ordering and writes the
 * one-line case each recommendation carries. The page's job is to stay out of
 * the way of that: the library's chrome, a row down to a title, a byline, one
 * line of reasoning, and everything else on the detail pane a row opens.
 */
export default function DiscoverFeed({ collection, collectionNames, onBack, refreshKey, phoneHead, initialDoi = null }: Props) {
  const navigate = useNavigate();
  const {
    data, loading, error, ranking, rankingSince, rankError,
    pending, applyPending, setHold, reload, regenerate,
    answer, undo, lastVerdict, clearLastVerdict, verdictError,
  } = useDiscovery(collection);
  const handled = useHandledDiscoveries(collection);
  // Topic watches are kept on the watching page. The feed only says how many
  // feed this collection, and is the way over: to their papers when there are
  // some, to a new watch for this collection when there are none.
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

  // The phone gets different controls, not smaller ones: one field, one sheet
  // trigger and a line of what is on, in place of a row of pills and menus
  // that a 390px bar can only ever show half of.
  const isPhone = useIsPhone();

  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const pageRef = useRef<HTMLDivElement | null>(null);
  const [isSplit, setIsSplit] = useState(false);

  // Anything with a pointer gets the workspace: the library's chrome, a table
  // whose rows are one line each, and the open paper as a sheet beside it. The
  // phone keeps its own list of cards and its own sheet.
  const desktop = !isPhone;
  // A table of one-line rows holds the whole feed (the server caps it at 120),
  // so there is nothing to page through. The phone's cards arrive a batch at a
  // time as the reader scrolls, the way the library's do: a pager at the foot
  // of a list is a control to aim at, on the one device where scrolling is free.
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

  // Reordering only invalidates the page. The open paper is found by DOI, so
  // sorting by year with a paper open re-sorts the list around it instead of
  // shutting the pane the reader was in the middle of.
  useEffect(() => { setPage(0); setShown(PHONE_BATCH); }, [sortMode]);

  // Whether a finished ranking may reorder the list right now. Reading a paper,
  // typing a query or turning a page all mean "no": the answer arrives on the
  // toolbar as something to take, instead of moving the list mid-read.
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

  // A ranked feed opens on its top picks alone: a hundred rows at once is a
  // wall, and the picks are the part the model vouched for. The rest stay one
  // click away under the list. A search looks through everything, and a
  // narrowing that leaves no picks shows what it found instead of nothing.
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

  // Memoised because the keyboard cursor's listener depends on it: a fresh
  // array every render would re-attach the document handler every render.
  const paged = useMemo(
    () => visible.slice(page * perPage, (page + 1) * perPage),
    [visible, page, perPage]
  );
  const lastPage = Math.max(0, Math.ceil(visible.length / perPage) - 1);
  const pagedRef = useRef<DiscoveryItem[]>(paged);
  pagedRef.current = paged;

  // Opening the feed is the visit the server counts new papers from, so the
  // front page and the chips stop calling this collection's papers new.
  useEffect(() => {
    if (!loading && !error) noteCollectionOpened(collection);
  }, [loading, error, collection]);

  // Arriving from the front page with a paper picked: open it once the feed
  // has it, then take it out of the address so Back and reloads do not
  // open it again.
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

  // The phone's next batch is pulled in before the reader reaches the end of
  // the one on screen; the button under the list is what happens where there
  // is no observer.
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

  // The list's single tab stop. It is wherever the cursor is, and the first
  // row when the cursor is nowhere — so Tab always reaches the list, and never
  // has to walk through it.
  const cursorDoi = focusedDoi ?? selectedDoi ?? paged[0]?.doi ?? null;

  /**
   * Hide one paper, and leave the reader somewhere sensible.
   *
   * The row under the one that just went is where their attention already is,
   * so the cursor lands there rather than being dropped — a keyboard reader
   * hiding four papers in a row should not have to re-find the list between
   * each. If the paper was open, the pane moves on with the cursor where there
   * is a pane beside the list to move: a detail pane arguing for a paper the
   * reader has just rejected is the page contradicting itself, and the next
   * paper is what they were going to open anyway. On a phone the sheet is over
   * the list, so it closes and gives the list back.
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
   * Add a paper straight from the list (a phone's swipe): in one step when
   * its open-access copy can be fetched, otherwise the paper opens, and its
   * pane says what the import needs — the same fallback the library's picks
   * use.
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
   * j/k and the arrows are one cursor over the page on screen, and Enter opens
   * what it is standing on — the same keys the library list answers to, doing
   * the same thing, because a reader who has learned one shelf should not have
   * to learn the other. `x` takes the row off the feed.
   *
   * The cursor walks the rendered page rather than the whole result set: it
   * cannot open a paper the list is not showing. At the end of a page it
   * reaches for the next one, which is where the reader was going anyway.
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
        // Once a paper is open the pane follows the cursor: moving it is how
        // you read down a shelf.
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

  // Real focus follows the cursor, so a screen reader announces the row the
  // reader moved to rather than the one they left, and so the row scrolls into
  // view on its own.
  useEffect(() => {
    if (!focusedDoi) return;
    const el = document.querySelector<HTMLElement>(`[data-discover-doi="${CSS.escape(focusedDoi)}"]`);
    el?.scrollIntoView({ block: "nearest" });
    if (!(document.activeElement instanceof HTMLInputElement)) el?.focus({ preventScroll: true });
  }, [focusedDoi, page]);

  // A ranking can still replace the feed under a page the user is reading (they
  // asked for it, or nothing was open when it landed). The open paper survives
  // — the detail is resolved by DOI, not by index — but a page number past the
  // end of a now-shorter list would not, so it falls back to the first page.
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

  // Every facet as a section of the phone's sheet. The same options the
  // desktop pills carry, in the shape a thumb can hold them.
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
  // The same papers as the table, drawn with the papers of the reader's that
  // each one cites. It is linked both ways: a row lights its dot, a dot opens
  // its row, and what the filters or the reader take off the table goes grey
  // or goes away on the map too.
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
   * Every recommendation this visit has shown, including the ones since
   * hidden or sent to the library.
   *
   * The map is laid out over this, not over the live feed, because a layout
   * restarts when its papers change: drawing only what is left would make the
   * whole picture jump every time the reader dismissed a row. Papers that
   * have left the feed stay in the layout and are simply not drawn.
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
  /** While the table is narrowed, light what it kept — and the reader's own
   *  papers, which are what the kept ones are being read against. */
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
      // The feed already carries the cached count, so the pane shows it at
      // once; the lazy OpenAlex lookup refreshes it when it lands.
      ...(selected.cited_by >= 0 ? { cited_by_count: selected.cited_by } : {}),
    };
    const e = enrich[base.doi.toLowerCase()]?.data;
    if (!e) return base;
    // A citer neither source titled leaves the cached row reading "Untitled
    // paper"; borrow the title from the lazy OpenAlex lookup. Never let an empty
    // enrichment title clobber one the row already had.
    return { ...base, ...e, title: base.title.trim() || e.title || base.title };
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
    const countLabel = loading
      ? ""
      : total === 0
      ? "No new papers"
      : visible.length === total
      ? `${total} paper${total === 1 ? "" : "s"}`
      : `${visible.length} of ${total}`;

    return (
      <>
        <div
          className={`dsc dsc--feed${open && isSplit ? " dsc--detail-open" : ""}`}
          ref={pageRef}
        >
          {/* The bar: the library's toolbar, with what there is to filter by
              inside one collection. Sorting is not here — the column heads do
              it, as they do in the library. */}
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
              // "Top picks" filters a feed; over an empty one it is a switch
              // that can only ever empty it further.
              ranked={data.ranked && total > 0}
              newCount={data.new_count ?? 0}
              ranking={ranking}
              rankingSince={rankingSince}
              rankError={rankError}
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
                      model={data.model}
                      rankedAt={data.ranked_at}
                      ranking={ranking}
                      onRegenerate={regenerate}
                    />
                  </>
                )}
              </div>
            </div>

            {/* The open paper, as the library has it: a sheet on the right
                that the table makes room for. It is one element for as long
                as any paper is open, so walking from row to row turns its
                contents over and nothing else on the screen moves. */}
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

        {/* The field, and a line of what is narrowing the list, scroll away
            with the rows: back at the top they are where they were. */}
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
          hasPending={pending !== null}
          onTakeRanking={takeRanking}
          onRetryRanking={regenerate}
        />

        <PhoneMeta
          loading={loading}
          total={data.items.length}
          visible={visible.length}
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

                  {/* Provenance is a footnote, so it sits where a footnote
                      sits. The papers are what the reader came for; the note
                      on where they came from is what they check afterwards. */}
                  <Provenance
                    collection={collection}
                    pool={data.total_candidates}
                    model={data.model}
                    rankedAt={data.ranked_at}
                    ranking={ranking}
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
 * The line over the first paper: how many there are and how many are new,
 * the way over to Watching for this collection, the order the list is in,
 * and the sort-and-filter sheet. The collection's name is the lit chip above
 * it, so the line does not repeat it.
 */
/**
 * The foot of a feed showing its top picks only: how many other papers there
 * are, and the way to them. Once open, the same place folds them away again.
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

function PhoneMeta({ loading, total, visible, filterCount, newCount, sortLabel, onOpenSheet, watchCount, onWatchTopic }: {
  loading: boolean;
  total: number;
  visible: number;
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
        <span className="dsc-pmeta__count" aria-live="polite">
          {visible === total ? `${total} ${total === 1 ? "paper" : "papers"}` : `${visible} of ${total}`}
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
        {watchCount > 0 ? watchCount : <span className="dsc-pmeta__watch-plus">+</span>}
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
 * Which collection is open, as the first line of the list.
 *
 * It is the library's scope bar: the same strip, in the same place, pinned
 * over the column heads on the toolbar's own material. "Discover" is the
 * crumb that leads back out, the way "Library" is there, so a reader who has
 * found their way around one shelf has found their way around this one.
 */
function FeedScope({ collection, accent, documents, countLabel, empty, loading, onBack }: {
  collection: string;
  accent: string;
  documents: number;
  countLabel: string;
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
        <span className="lib-scopebar__meta" aria-live="polite">
          {countLabel}
          {/* "citing the N papers here" qualifies a count of recommendations;
              beside "No new papers" it reads as a contradiction. */}
          {!empty && (
            <span className="dsc-scope__sub">
              {" · "}citing the {documents === 1 ? "one paper" : `${documents} papers`} here
            </span>
          )}
        </span>
      )}
    </div>
  );
}

// ── Toolbar ────────────────────────────────────────────────────────

/**
 * The library toolbar, with what is left to filter by inside one collection:
 * search, venue, top-picks and the papers already answered for, then the
 * ranking's status.
 *
 * It carries neither a count nor a sort. The scope line under it says how
 * many papers there are, and the column heads sort them, as they do in the
 * library. The collection and theme facets are gone too: the first because
 * the page is one collection, the second because the model no longer invents
 * thematic labels to group a feed by — it rates and explains papers, one at a
 * time.
 */
function Toolbar({
  filters, onFilters, laneOptions, onToggleLane, venueOptions, venueIDs, onVenueIDs,
  filtersActive, onClearFilters, searchInputRef, ranked, newCount,
  ranking, rankingSince, rankError, hasPending, onTakeRanking, onRetryRanking,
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

        {/* A filter, so it wears the facets' pill rather than a toggle of its
            own — it sits in their row and does their job. */}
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

        {/* Only offered when there is something new: on a first visit, or a
            return with nothing arrived, it could only empty the feed. Kept
            while on, so the reader can always switch it back off. */}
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

        {/* What the reader has already answered for. It sits with the filters
            because it is one — the feed is the papers minus these — and it
            only appears once there is something behind it, so a first visit
            is not offered a list of nothing. */}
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
 * The same controls, in the shape a phone can hold them.
 *
 * The desktop bar is a field, a venue menu, two toggles, a count, a ranking
 * status and a sort menu — seven controls that a 390px row can only show by
 * clipping four of them off the right edge. Here they are three things: the
 * field, one trigger that opens all of them as a sheet, and a line underneath
 * saying what is on, which costs nothing while nothing is.
 *
 * It is the library's phone toolbar, control for control, because a reader
 * who has filtered one list in this app has filtered both.
 */
function PhoneToolbar({
  loading, filters, onFilters, searchInputRef,
  appliedChips, filtersActive, onClearFilters,
  ranking, rankingSince, rankError, hasPending, onTakeRanking, onRetryRanking,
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
  hasPending: boolean;
  onTakeRanking: () => void;
  onRetryRanking: () => void;
}) {
  // The second line is worth its height while it has something to say: what
  // is doing the filtering, or what the ranking is up to. The count is in the
  // bar above.
  const showApplied = !loading && (
    appliedChips.length > 0 || filtersActive || ranking || hasPending || !!rankError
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
 * What the ranking pass is doing, in one slot of the toolbar.
 *
 * The pass takes anywhere from a couple of seconds to the better part of a
 * minute, and the list underneath is already ordered and readable the whole
 * time. So this never blocks, never covers the feed, and says which of the four
 * things is true: working, working longer than expected, finished but held back
 * so it doesn't reshuffle a list being read, or failed.
 */
function RankStatus({ ranking, rankingSince, rankError, hasPending, onTake, onRetry }: {
  ranking: boolean;
  rankingSince: number | null;
  rankError: string | null;
  hasPending: boolean;
  onTake: () => void;
  onRetry: () => void;
}) {
  // Only ticks while a pass is running, and only once every two seconds: it
  // exists to change one word, not to animate a counter.
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    if (!ranking || rankingSince === null) { setSlow(false); return; }
    const id = setInterval(() => setSlow(Date.now() - rankingSince > 10_000), 2000);
    return () => clearInterval(id);
  }, [ranking, rankingSince]);

  // The slot itself is always in the DOM so it is a live region assistive
  // technology is already watching — one mounted at the moment it fills
  // announces nothing in several screen readers.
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
 * Where the feed comes from and when it was last ranked.
 *
 * This is the one line of prose on the page, and it is about the machinery, not
 * about the reader's field. An earlier version opened with the assistant's
 * "briefing" on where research was heading — a paragraph nobody could check,
 * that read much the same every week, and that sat between the reader and the
 * papers they came for. What remains is a disclosure they can open once, set
 * where a footnote belongs: after the thing it annotates.
 */
function Provenance({ collection, pool, model, rankedAt, ranking, onRegenerate }: {
  collection: string;
  pool: number;
  model?: string;
  rankedAt?: string;
  ranking: boolean;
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
            Ranked {relativeTime(rankedAt)}{model ? ` by ${model}` : ""}
          </span>
        )}
        {/* The toolbar owns the "it is working" message; this stays a plain
            action so the page never says the same thing twice. */}
        <button
          type="button"
          className="discover-brief__link"
          onClick={onRegenerate}
          disabled={ranking}
        >
          Rank again
        </button>
      </p>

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
 * One recommendation, on a phone.
 *
 * The library's phone row, asked discovery's question: a title, one line of
 * who and where, the assistant's sentence when it wrote one, and a last line
 * that says why the paper is on this list at all — how many of the
 * collection's papers it cites. Four short lines where there used to be
 * seven, so a screen holds four or five papers instead of two and a half.
 *
 * The one control on it is "not relevant", in the corner where the library
 * keeps its bookmark: answering a recommendation has to be cheaper than
 * reading it again next week, which means one tap, from the list, without
 * opening anything.
 */
export function DiscoveryCard({ item, imported, adding = false, selected, onSelect, onHide }: {
  item: DiscoveryItem;
  imported: boolean;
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
  // A paper the model did not single out still says something for itself:
  // the strongest factual signal that is not the overlap the last line shows.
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
              Cites {item.overlap} here
            </span>
          )}
          {reason && (
            <span className="dsc-row__pick">
              <svg width="10" height="10" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                <path d="M12 2l2.4 7.2L22 12l-7.6 2.8L12 22l-2.4-7.2L2 12l7.6-2.8z" />
              </svg>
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
 * Everything the reader has hidden or already sent to the library from this
 * collection, and the way back out of each.
 *
 * It exists because a feed that silently swallows papers is worse than one
 * that never forgets them: a mis-click has to be recoverable, and "where did
 * that go?" has to have an answer. It opens from the toolbar, under the
 * controls rather than over the feed, so taking a paper back does not mean
 * losing your place in the list it is coming back to.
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
 * The undo offer for the paper just hidden.
 *
 * It borrows the library's delete toast wholesale — same shape, same corner,
 * same word — because it is the same promise, and a second dialect of "undo"
 * in one application is a thing to learn rather than a thing to use. It clears
 * itself after a while: an undo offer that outlives the reader's memory of the
 * action is just clutter.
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
 * Nothing to show — and which of the three reasons it is.
 *
 * The reasons want different things from the reader. Waiting for citation data
 * means come back later; everything already owned means the collection is
 * genuinely caught up; and a feed the reader emptied themselves means the
 * papers are one click away in the list of what they handled, which is the
 * case an empty page must never let read as "there was never anything here".
 */
function EmptyFeed({ collection, withCitations, handled, onShowHandled }: {
  collection: string;
  withCitations: number;
  handled: number;
  onShowHandled: () => void;
}) {
  return (
    <div className="discover-empty">
      {/* The collection's own name, as the scope line above says it — not
          its full path, which reads as a file path ("Machine learning/Vision"). */}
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
