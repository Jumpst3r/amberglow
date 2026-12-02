import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import BottomStack from "../BottomStack";
import DiscoverDetailPane, { type DiscoverWork } from "../library/DiscoverDetailPane";
import FilterMenu, { type FacetOption } from "../library/FilterMenu";
import { IconPlus, IconSearch, IconX } from "../library/icons";
import PaperSwipeShell from "../library/PaperSwipeShell";
import DiscoverPhoneShell from "../library/DiscoverPhoneShell";
import { useDiscoveryCollections } from "../../hooks/useDiscovery";
import { useLibraryScope } from "../../hooks/LibraryScopeContext";
import { useIsPhone, useMediaQuery } from "../../hooks/useMediaQuery";
import { useLongPress } from "../../hooks/useLongPress";
import { useRowSwipe } from "../../hooks/useRowSwipe";
import { usePaperEnrichment } from "../../hooks/usePaperEnrichment";
import { authorPageUrl, splitAuthors } from "../../lib/authors";
import { getCollectionColor } from "../../lib/collectionColors";
import { importDiscoveredPaper } from "../../lib/discoveredImport";
import { collectionOwnLabel, sortCollections } from "../../lib/discovery";
import { useTaxonomyVenues } from "../../lib/taxonomyVenues";
import { useTrailingThrottle, useUserEvents } from "../../lib/userEvents";
import {
  NO_WATCH_FILTERS, filterWatchlist, groupWatchlist, hasWatchFilters, parseWatchLocation, sortWatchlist,
  watchItemCollection, watchesUrl,
  type WatchFilters, type WatchLocation, type WatchSort, type WatchView,
  type WatchlistAuthor, type WatchlistItem, type WatchlistWatch,
} from "../../lib/watchlist";
import {
  UNDO_MS, clearWatchlistNotice, dismissWatchItem, enterWatchlistPage, leaveWatchlistPage, loadWatchlist,
  noteWatchItemSaved, onWatchAction, removeWatchLater, restoreWatchItem, undoRemoval, unfollowAuthorLater,
  useWatchlistState, type WatchAction,
} from "../../lib/watchlistStore";
import FollowAuthorDialog from "./FollowAuthorDialog";
import { useWatchMenus } from "./useWatchMenus";
import WatchMenu, { type WatchMenuItem, type WatchMenuState } from "./WatchMenu";
import { MenuIcon } from "./watchMenuIcons";
import { AuthorRow, PaperRow, TopicRow, WatchTableHead, WatchTableSection, WatchTableSkeleton } from "./WatchTable";
import { authorColumns, paperColumns, statusOf, topicColumns } from "../../lib/watchColumns";
import WatchTopicDialog from "./WatchTopicDialog";
import { EmptyState, IconPerson, IconTopic, WatchMark } from "./watchParts";
import { AuthorListRow, SourceChips, TopicListRow, WatchCard, type SourceChip } from "./WatchPhoneParts";
import { RefRowSkeletonList } from "../library/Skeletons";

/** Something just undone-able: a paper dismissed, a watch or a follow dropped. */
interface Undoable {
  key: string;
  label: string;
  undo: () => Promise<void> | void;
}

type Dialog = { kind: "topic"; editing?: WatchlistWatch; collection?: string | null } | { kind: "author" } | null;

const PAGE = 80;
const SEARCH_ID = "wch-search-input";

const fold = (s: string) => s.normalize("NFKD").replace(/[̀-ͯ]/g, "").toLowerCase();
const matches = (hay: string, q: string) => {
  const words = fold(q).split(/\s+/).filter(Boolean);
  const h = fold(hay);
  return words.every((w) => h.includes(w));
};

/**
 * Watching: the reader's topic watches and followed authors, laid out as the
 * discovery feed and the library are: the toolbar band across the top, a
 * scope line naming what is shown, column heads that sort, one-line rows,
 * and the open paper as a sheet on the right.
 *
 * The sidebar's panel is the navigation: "All papers", one row per topic and
 * per author (each narrows the papers to its own), and the Topics and Authors
 * heads, which open the same table of the requests themselves. Every row,
 * here and there, answers a right-click with what can be done to it.
 *
 * Which view is open and what the papers are narrowed to live in the URL, so
 * the sidebar, an inbox entry, a reload and Back all land on the same thing.
 */
export default function WatchesPage() {
  const navigate = useNavigate();
  const [params, setParams] = useSearchParams();
  const loc = useMemo(() => parseWatchLocation(params), [params]);
  const { data, loaded, loading, error, notice: storeNotice } = useWatchlistState();
  const isPhone = useIsPhone();
  const taxonomyVenues = useTaxonomyVenues();

  const { collections: discoveryCollections, loading: collectionsLoading } = useDiscoveryCollections();
  const { collections: ownPaths } = useLibraryScope();
  const collectionNames = useMemo(() => sortCollections(discoveryCollections).map((c) => c.name), [discoveryCollections]);
  const known = useMemo(
    () => (collectionsLoading ? null : new Set(collectionNames)),
    [collectionsLoading, collectionNames],
  );

  // A visit is recorded on the way in and on the way out (see the store).
  useEffect(() => {
    void enterWatchlistPage();
    return () => leaveWatchlistPage();
  }, []);

  // The daily lookups announce what they find in the inbox; an open page
  // picks the same papers up when the inbox hears of them.
  const reloadSoon = useTrailingThrottle(useCallback(() => { void loadWatchlist(); }, []), 15_000, 1_000);
  useUserEvents({ notifications: reloadSoon });

  // ── Where the page is ──────────────────────────────────────────
  const go = useCallback((next: Partial<WatchLocation>, replace = false) => {
    navigate(watchesUrl({ ...loc, compose: false, ...next }), { replace });
  }, [navigate, loc]);

  // The search box answers each keystroke from its own state and writes the
  // address a moment later: navigating per key from an address that has not
  // caught up yet drops letters typed quickly.
  const [query, setQuery] = useState(loc.q);
  const [lastQ, setLastQ] = useState(loc.q);
  if (loc.q !== lastQ) { setLastQ(loc.q); setQuery(loc.q); }
  useEffect(() => {
    if (query === loc.q) return;
    const id = window.setTimeout(() => go({ q: query }, true), 300);
    return () => window.clearTimeout(id);
  }, [query, loc.q, go]);

  const filters: WatchFilters = useMemo(
    () => ({ topic: loc.topic, author: loc.author, collection: loc.collection, query }),
    [loc.topic, loc.author, loc.collection, query],
  );
  const onFilters = useCallback((patch: Partial<WatchFilters>) => {
    if (patch.query !== undefined) setQuery(patch.query);
    const next: Partial<WatchLocation> = { view: "new" };
    if ("topic" in patch) next.topic = patch.topic ?? null;
    if ("author" in patch) next.author = patch.author ?? null;
    if ("collection" in patch) next.collection = patch.collection ?? null;
    if (Object.keys(next).length === 1) return;
    if (patch.query !== undefined) next.q = patch.query;
    // Picking a topic or an author is a step Back undoes.
    go(next);
  }, [go]);

  // ── Dialogs ────────────────────────────────────────────────────
  const [dialog, setDialog] = useState<Dialog>(null);
  // `?compose=topic` (the discovery feed's link) opens the dialog once, on
  // the collection it names, and is then taken out of the address.
  useEffect(() => {
    if (!loc.compose) return;
    setDialog({ kind: "topic", collection: loc.collection });
    setParams((p) => { const n = new URLSearchParams(p); n.delete("compose"); n.delete("collection"); return n; }, { replace: true });
  }, [loc.compose, loc.collection, setParams]);

  // ── Undo ───────────────────────────────────────────────────────
  const [undoable, setUndoable] = useState<Undoable | null>(null);
  const [localNotice, setLocalNotice] = useState<string | null>(null);
  const notice = localNotice ?? storeNotice;
  useEffect(() => {
    if (!undoable) return;
    const id = window.setTimeout(() => setUndoable((u) => (u?.key === undoable.key ? null : u)), UNDO_MS);
    return () => window.clearTimeout(id);
  }, [undoable]);
  const attempt = useCallback(async (fn: () => Promise<void> | void) => {
    setLocalNotice(null);
    clearWatchlistNotice();
    try { await fn(); } catch (e) { setLocalNotice(e instanceof Error ? e.message : "Something went wrong."); }
  }, []);

  // ── The papers on screen ───────────────────────────────────────
  const visible = useMemo(
    () => sortWatchlist(filterWatchlist(data.items, filters), loc.sort),
    [data.items, filters, loc.sort],
  );
  const [shown, setShown] = useState(PAGE);
  const signature = JSON.stringify([filters, loc.sort, loc.view]);
  useEffect(() => { setShown(PAGE); }, [signature]);
  const page = useMemo(() => visible.slice(0, shown), [visible, shown]);
  const groups = useMemo(() => groupWatchlist(page, loc.sort), [page, loc.sort]);
  const freshVisible = useMemo(() => visible.filter((it) => it.is_new).length, [visible]);

  // The tables of topics and authors answer the same search box.
  const topics = useMemo(
    () => data.watches.filter((w) => matches(`${w.query} ${w.collection}`, query)),
    [data.watches, query],
  );
  const authors = useMemo(
    () => data.authors.filter((a) => matches(`${a.name} ${a.affiliation ?? ""}`, query)),
    [data.authors, query],
  );

  // ── Columns follow the width the table has ─────────────────────
  const tableRef = useRef<HTMLDivElement | null>(null);
  const [tableWidth, setTableWidth] = useState(960);
  useEffect(() => {
    const el = tableRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([entry]) => setTableWidth(entry.contentRect.width));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const oneSource = loc.topic !== null || loc.author !== null;
  const pCols = useMemo(() => paperColumns(tableWidth, oneSource), [tableWidth, oneSource]);
  const tCols = useMemo(() => topicColumns(tableWidth), [tableWidth]);
  const aCols = useMemo(() => authorColumns(tableWidth), [tableWidth]);

  // ── The open paper and the keyboard cursor ─────────────────────
  const [selectedDoi, setSelectedDoi] = useState<string | null>(null);
  /** The cursor: a paper's DOI, or `t:<id>` / `a:<id>` on the other tables. */
  const [focusedKey, setFocusedKey] = useState<string | null>(null);
  const [importedDois, setImportedDois] = useState<ReadonlySet<string>>(() => new Set());
  const selected = useMemo(() => data.items.find((it) => it.doi === selectedDoi) ?? null, [data.items, selectedDoi]);
  const { enrich, fetchEnrichment, loading: enrichLoading, error: enrichError } = usePaperEnrichment(selected ? selectedDoi : null);
  const isSplit = useMediaQuery("(min-width: 1100px)");

  // A different list puts the cursor away; the open paper stays open if it is
  // still in it.
  useEffect(() => { setFocusedKey(null); }, [signature]);
  useEffect(() => { if (loc.view !== "new") setSelectedDoi(null); }, [loc.view]);

  // `?open=<doi>` (the phone's Discover front page) opens that paper once the
  // list has it, and is then taken out of the address.
  const openParam = params.get("open");
  useEffect(() => {
    if (!openParam || !loaded) return;
    const key = openParam.toLowerCase();
    const hit = data.items.find((it) => it.doi.toLowerCase() === key);
    if (hit) { setFocusedKey(hit.doi); setSelectedDoi(hit.doi); }
    setParams((p) => { const n = new URLSearchParams(p); n.delete("open"); return n; }, { replace: true });
  }, [openParam, loaded, data.items, setParams]);

  const dismiss = useCallback((item: WatchlistItem) => {
    const at = data.items.findIndex((it) => it.doi === item.doi);
    // Reading down the list: the pane (and the cursor) move on to the next
    // paper rather than closing on the reader.
    const shownAt = page.findIndex((it) => it.doi === item.doi);
    const neighbour = shownAt >= 0 ? (page[shownAt + 1] ?? page[shownAt - 1] ?? null) : null;
    if (selectedDoi === item.doi) setSelectedDoi(neighbour?.doi ?? null);
    if (focusedKey === item.doi) setFocusedKey(neighbour?.doi ?? null);
    setUndoable({
      key: `paper:${item.doi}`,
      label: `Removed “${item.title.trim() || "Untitled paper"}”`,
      undo: () => restoreWatchItem(item, Math.max(0, at)),
    });
    void attempt(() => dismissWatchItem(item));
  }, [data.items, page, selectedDoi, focusedKey, attempt]);

  const noteImported = useCallback((item: WatchlistItem) => {
    setImportedDois((prev) => new Set([...prev, item.doi.toLowerCase()]));
    noteWatchItemSaved(item);
  }, []);

  /** "Add to …" from a row's menu: one step when the paper allows it, else
   *  the pane, which explains what the paper needs. */
  const [addingDois, setAddingDois] = useState<ReadonlySet<string>>(() => new Set());
  const addPaper = useCallback(async (item: WatchlistItem) => {
    setLocalNotice(null);
    const key = item.doi.toLowerCase();
    setAddingDois((prev) => new Set([...prev, key]));
    const r = await importDiscoveredPaper({
      doi: item.doi, title: item.title, authors: item.authors, year: item.pub_year,
      collection: watchItemCollection(item, filters),
    });
    setAddingDois((prev) => { const next = new Set(prev); next.delete(key); return next; });
    if (r.status === "done") { noteImported(item); return; }
    if (r.status === "error") { setLocalNotice(r.message || "Couldn't add that paper."); return; }
    setFocusedKey(item.doi);
    setSelectedDoi(item.doi);
  }, [filters, noteImported]);

  const removeTopic = useCallback((w: WatchlistWatch) => {
    const key = removeWatchLater(w);
    setUndoable({ key, label: `Stopped watching “${w.query}”`, undo: () => undoRemoval(key) });
    if (loc.topic === w.id) go({ topic: null }, true);
  }, [go, loc.topic]);

  const removeAuthor = useCallback((a: WatchlistAuthor) => {
    const key = unfollowAuthorLater(a);
    setUndoable({ key, label: `Unfollowed ${a.name}`, undo: () => undoRemoval(key) });
    if (loc.author === a.author_id) go({ author: null }, true);
  }, [go, loc.author]);

  // Requests from the sidebar's menus (and this page's own).
  const actionRef = useRef<(a: WatchAction) => void>(() => undefined);
  actionRef.current = (a: WatchAction) => {
    if (a.kind === "add-topic") setDialog({ kind: "topic", collection: a.collection ?? loc.collection });
    else if (a.kind === "follow-author") setDialog({ kind: "author" });
    else if (a.kind === "edit-topic") setDialog({ kind: "topic", editing: a.watch });
    else if (a.kind === "remove-topic") removeTopic(a.watch);
    else if (a.kind === "unfollow-author") removeAuthor(a.author);
  };
  useEffect(() => onWatchAction((a) => actionRef.current(a)), []);

  // ── Menus ──────────────────────────────────────────────────────
  const [menu, setMenu] = useState<WatchMenuState | null>(null);
  const closeMenu = useCallback(() => setMenu(null), []);
  const { topicItems, authorItems } = useWatchMenus(setLocalNotice);

  const paperItems = useCallback((it: WatchlistItem): WatchMenuItem[] => {
    const shelf = watchItemCollection(it, filters);
    const imported = importedDois.has(it.doi.toLowerCase());
    const items: WatchMenuItem[] = [
      { label: "View details", icon: MenuIcon.eye, onSelect: () => { setFocusedKey(it.doi); setSelectedDoi(it.doi); } },
      {
        label: imported ? "Added" : shelf ? `Add to ${collectionOwnLabel(shelf)}` : "Add to library",
        icon: imported ? MenuIcon.check : MenuIcon.download,
        disabled: imported,
        onSelect: () => void addPaper(it),
      },
    ];
    // Narrowing to what found it is only worth offering when the list is not
    // already narrowed to exactly that.
    for (const s of it.sources) {
      if (s.kind === "topic" && s.watch_id != null && s.watch_id !== loc.topic) {
        items.push({ label: `Only “${s.query}”`, icon: MenuIcon.hash, onSelect: () => onFilters({ topic: s.watch_id ?? null, author: null }) });
      }
      if (s.kind === "author" && s.author_id && s.author_id !== loc.author) {
        items.push({ label: `Only ${s.name}`, icon: MenuIcon.person, onSelect: () => onFilters({ author: s.author_id ?? null, topic: null }) });
      }
    }
    items.push(
      "sep",
      { label: "Open DOI", icon: MenuIcon.link, href: `https://doi.org/${it.doi}`, external: true },
      { label: "Copy DOI", icon: MenuIcon.copy, onSelect: () => void navigator.clipboard?.writeText(it.doi).catch(() => undefined) },
      "sep",
      { label: "Not interested", icon: MenuIcon.x, onSelect: () => dismiss(it) },
    );
    return items;
  }, [filters, importedDois, addPaper, loc.topic, loc.author, onFilters, dismiss]);

  // ── Keyboard ───────────────────────────────────────────────────
  // j/k (and the arrows) walk the rows on screen, Enter opens the one the
  // cursor is on, x says "not interested", / goes to the search: the keys
  // the library and discovery answer to, doing the same things.
  const keys = useMemo(() => (
    loc.view === "new" ? page.map((it) => it.doi)
      : loc.view === "topics" ? topics.map((w) => `t:${w.id}`)
      : authors.map((a) => `a:${a.author_id}`)
  ), [loc.view, page, topics, authors]);

  const openKey = useCallback((key: string) => {
    if (key.startsWith("t:")) go({ view: "new", topic: Number(key.slice(2)), author: null, collection: null, q: "" });
    else if (key.startsWith("a:")) go({ view: "new", author: key.slice(2), topic: null, collection: null, q: "" });
    else setSelectedDoi(key);
  }, [go]);

  useEffect(() => {
    if (dialog || menu) return;
    const handler = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented) return;
      const t = e.target as HTMLElement | null;
      if (t?.tagName === "INPUT" || t?.tagName === "TEXTAREA" || t?.tagName === "SELECT" || t?.isContentEditable) return;
      if (t?.closest?.("[role=dialog], .page-modal, [role=menu]")) return;

      const cursor = focusedKey ?? selectedDoi;
      const at = cursor ? keys.indexOf(cursor) : -1;

      if (e.key === "j" || e.key === "k" || e.key === "ArrowDown" || e.key === "ArrowUp") {
        if (keys.length === 0) return;
        e.preventDefault();
        const forward = e.key === "j" || e.key === "ArrowDown";
        if (loc.view === "new" && forward && at === keys.length - 1 && page.length < visible.length) setShown((n) => n + PAGE);
        const all = loc.view === "new" ? visible.map((it) => it.doi) : keys;
        const nextIdx = at < 0 ? 0 : forward ? Math.min(at + 1, all.length - 1) : Math.max(at - 1, 0);
        const next = all[nextIdx];
        if (!next) return;
        setFocusedKey(next);
        // Once a paper is open, the pane follows the cursor.
        if (selectedDoi && loc.view === "new") setSelectedDoi(next);
        return;
      }
      if (e.key === "Enter" || e.key === "o") {
        const target = keys[at];
        if (!target) return;
        e.preventDefault();
        openKey(target);
        return;
      }
      if ((e.key === "x" || e.key === "X") && loc.view === "new") {
        const target = page[at];
        if (!target) return;
        e.preventDefault();
        dismiss(target);
        return;
      }
      if (e.key === "/") {
        e.preventDefault();
        document.getElementById(SEARCH_ID)?.focus();
        return;
      }
      // The pane closes itself on Escape; here it clears the cursor.
      if (e.key === "Escape" && !selectedDoi && focusedKey) {
        e.preventDefault();
        setFocusedKey(null);
      }
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [loc.view, dialog, menu, keys, page, visible, focusedKey, selectedDoi, dismiss, openKey]);

  // The cursor's row scrolls into view, and takes the focus when the focus is
  // already in the table.
  useEffect(() => {
    if (!focusedKey) return;
    const el = document.querySelector<HTMLElement>(`[data-watch-key="${CSS.escape(focusedKey)}"]`);
    el?.scrollIntoView({ block: "nearest" });
    if (el && tableRef.current?.contains(document.activeElement)) el.focus({ preventScroll: true });
  }, [focusedKey]);

  // ── The pane ───────────────────────────────────────────────────
  const selectedWork: DiscoverWork | undefined = useMemo(() => {
    if (!selected) return undefined;
    const base: DiscoverWork = {
      doi: selected.doi,
      title: selected.title,
      authors: splitAuthors(selected.authors),
      year: parseInt(selected.pub_year, 10) || 0,
      venue: selected.venue,
      type: "",
      ...(selected.cited_by >= 0 ? { cited_by_count: selected.cited_by } : {}),
    };
    const e = enrich[base.doi.toLowerCase()]?.data;
    return e ? { ...base, ...e, title: base.title.trim() || e.title || base.title } : base;
  }, [selected, enrich]);

  const selectedAt = selected ? visible.findIndex((it) => it.doi === selected.doi) : -1;
  const step = (by: number) => {
    const next = visible[selectedAt + by];
    return next ? () => { setSelectedDoi(next.doi); setFocusedKey(next.doi); } : undefined;
  };
  const detailOpen = loc.view === "new" && !!selected && !!selectedWork;
  const renderDetail = (docked: boolean) => (selected && selectedWork ? (
    <DiscoverDetailPane
      nav={selectedAt >= 0 ? { index: selectedAt + 1, total: visible.length, onPrev: step(-1), onNext: step(1) } : undefined}
      work={selectedWork}
      collection={watchItemCollection(selected, filters) || undefined}
      signals={selected.sources.map((s) => (s.kind === "topic" ? `Matches your topic “${s.query}”` : `By ${s.name}, whom you follow`))}
      inLibrary={false}
      imported={importedDois.has(selected.doi.toLowerCase())}
      onImported={() => noteImported(selected)}
      onHide={() => dismiss(selected)}
      onChangeAuthor={(name, doi) => navigate(authorPageUrl(name, doi))}
      onClose={() => setSelectedDoi(null)}
      enrichLoading={enrichLoading}
      enrichError={enrichError}
      onRetryEnrich={() => selectedDoi && fetchEnrichment(selectedDoi)}
      docked={docked}
    />
  ) : null);

  // ── "From": which topic or author ──────────────────────────────
  const sourceOptions: FacetOption[] = useMemo(() => {
    const perTopic = new Map<number, number>();
    const perAuthor = new Map<string, number>();
    for (const it of data.items) {
      for (const s of it.sources) {
        if (s.kind === "topic" && s.watch_id != null) perTopic.set(s.watch_id, (perTopic.get(s.watch_id) ?? 0) + 1);
        if (s.kind === "author" && s.author_id) perAuthor.set(s.author_id, (perAuthor.get(s.author_id) ?? 0) + 1);
      }
    }
    return [
      ...data.watches.map((w) => ({ id: `t:${w.id}`, label: w.query, count: perTopic.get(w.id) ?? 0, hint: "Topic" })),
      ...data.authors.map((a) => ({ id: `a:${a.author_id}`, label: a.name, count: perAuthor.get(a.author_id) ?? 0, hint: "Author" })),
    ];
  }, [data]);
  const sourceSelected = filters.topic !== null ? [`t:${filters.topic}`] : filters.author !== null ? [`a:${filters.author}`] : [];
  const pickSource = (id: string) => {
    if (sourceSelected[0] === id) { onFilters({ topic: null, author: null }); return; }
    if (id.startsWith("t:")) onFilters({ topic: Number(id.slice(2)), author: null });
    else onFilters({ author: id.slice(2), topic: null });
  };

  // ── What is shown ──────────────────────────────────────────────
  const firstLoad = !loaded && loading;
  const topic = loc.topic !== null ? data.watches.find((w) => w.id === loc.topic) ?? null : null;
  const author = loc.author !== null ? data.authors.find((a) => a.author_id === loc.author) ?? null : null;
  const nothingWatched = loaded && data.watches.length === 0 && data.authors.length === 0;
  const active = hasWatchFilters(filters);
  const rowBase = (key: string) => ({
    rowKey: key,
    focused: focusedKey === key,
    tabbable: key === (focusedKey ?? keys[0]),
    onFocus: () => setFocusedKey(key),
  });

  const openMenuAt = (title: string, items: WatchMenuItem[]) => (at: { x: number; y: number }) => setMenu({ title, items, ...at });

  const scope = (() => {
    const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;
    if (loc.view === "topics") {
      return {
        label: "Topics", icon: <IconTopic />,
        meta: `${plural(data.watches.length, "topic", "topics")} of ${data.max_watches}, searched every day`,
      };
    }
    if (loc.view === "authors") {
      return {
        label: "Authors", icon: <IconPerson />,
        meta: `${plural(data.authors.length, "author", "authors")}, checked every day`,
      };
    }
    // "3 of 12" only while words are cutting the list down; picking a topic
    // or an author is a different list, not a cut of this one.
    const before = query.trim() ? filterWatchlist(data.items, { ...filters, query: "" }).length : visible.length;
    const count = before === visible.length
      ? plural(visible.length, "paper", "papers")
      : `${visible.length} of ${before} papers`;
    const fresh = freshVisible > 0 ? ` · ${freshVisible} new` : "";
    if (topic) {
      const status = statusOf(topic, known);
      return {
        label: topic.query,
        color: getCollectionColor(topic.collection, ownPaths).solid,
        meta: `${count}${fresh} · for ${topic.collection ? collectionOwnLabel(topic.collection) : "Unfiled papers"}`,
        status,
        menu: () => topicItems(topic),
      };
    }
    if (author) {
      return {
        label: author.name, icon: <IconPerson />,
        meta: `${count}${fresh}${author.affiliation ? ` · ${author.affiliation}` : ""}`,
        menu: () => authorItems(author),
      };
    }
    return { label: "All papers", meta: `${count}${fresh}` };
  })();

  const papersBody = () => {
    if (firstLoad) return <><WatchTableHead kind="papers" cols={pCols} sort={loc.sort} onSort={(sort) => go({ sort }, true)} /><WatchTableSkeleton cols={pCols} /></>;
    if (nothingWatched) {
      return (
        <EmptyState
          title="Nothing watched yet"
          action={(
            <>
              <button type="button" className="wch-btn wch-btn--primary" onClick={() => setDialog({ kind: "topic" })}>Watch a topic</button>
              <button type="button" className="wch-btn" onClick={() => setDialog({ kind: "author" })}>Follow an author</button>
            </>
          )}
        >
          Tell us what to keep an eye on: a research topic, or an author whose work you follow. New papers are collected here every day, and you'll get a note in your inbox when some arrive.
        </EmptyState>
      );
    }
    if (visible.length === 0) {
      return active ? (
        <EmptyState
          title="No papers match"
          action={<button type="button" className="wch-btn" onClick={() => onFilters(NO_WATCH_FILTERS)}>Show all papers</button>}
        >
          Nothing found so far fits what you're looking for.
        </EmptyState>
      ) : (
        <EmptyState title="Nothing yet">
          Your topics and authors are checked every day. New papers will show up here, and you'll get a note in your inbox.
        </EmptyState>
      );
    }
    return (
      <>
        <WatchTableHead kind="papers" cols={pCols} sort={loc.sort} onSort={(sort) => go({ sort }, true)} />
        <div className="dsc-rows">
          {groups.map((g) => (
            <div key={g.key} role="group" aria-label={g.label || "Papers"}>
              {g.label && (
                <WatchTableSection label={g.label} count={g.key === "new" ? freshVisible : visible.length - freshVisible} fresh={g.key === "new"} />
              )}
              {g.items.map((it) => (
                <PaperRow
                  key={it.doi}
                  item={it}
                  cols={pCols}
                  imported={importedDois.has(it.doi.toLowerCase())}
                  taxonomyVenues={taxonomyVenues}
                  selected={selectedDoi === it.doi}
                  {...rowBase(it.doi)}
                  onOpen={() => { setFocusedKey(it.doi); setSelectedDoi((cur) => (cur === it.doi ? null : it.doi)); }}
                  onHide={() => dismiss(it)}
                  onMenu={openMenuAt(it.title.trim() || "Untitled paper", paperItems(it))}
                  onSource={(s) => (s.kind === "topic"
                    ? onFilters({ topic: s.watch_id ?? null, author: null })
                    : onFilters({ author: s.author_id ?? null, topic: null }))}
                />
              ))}
            </div>
          ))}
        </div>
        <div className="wch-foot">
          <span className="wch-foot__count">
            {page.length < visible.length ? `Showing ${page.length} of ${visible.length} papers` : `${visible.length} ${visible.length === 1 ? "paper" : "papers"}`}
          </span>
          {page.length < visible.length && (
            <button type="button" className="wch-btn wch-btn--sm" onClick={() => setShown((n) => n + PAGE)}>Show more</button>
          )}
        </div>
      </>
    );
  };

  const topicsBody = () => {
    if (firstLoad) return <><WatchTableHead kind="topics" cols={tCols} /><WatchTableSkeleton cols={tCols} count={4} /></>;
    if (data.watches.length === 0) {
      return (
        <EmptyState
          title="No topics yet"
          action={<button type="button" className="wch-btn wch-btn--primary" onClick={() => setDialog({ kind: "topic" })}>Watch a topic</button>}
        >
          Describe a research topic in a few words, such as “open-vocabulary 3D segmentation”, and new papers on it are collected here every day.
        </EmptyState>
      );
    }
    if (topics.length === 0) return <EmptyState title="No topics match">No topic you watch fits “{query}”.</EmptyState>;
    return (
      <>
        <WatchTableHead kind="topics" cols={tCols} />
        <div className="dsc-rows">
          {topics.map((w) => (
              <TopicRow
                key={w.id}
                watch={w}
                cols={tCols}
                known={known}
                allCollections={ownPaths}
                {...rowBase(`t:${w.id}`)}
                onOpen={() => openKey(`t:${w.id}`)}
                onMenu={openMenuAt(w.query, topicItems(w))}
              />
          ))}
        </div>
        {data.watches.length >= data.max_watches && (
          <p className="wch-foot wch-foot__count">You've reached the limit of {data.max_watches} topics. Stop watching one to add another.</p>
        )}
      </>
    );
  };

  const authorsBody = () => {
    if (firstLoad) return <><WatchTableHead kind="authors" cols={aCols} /><WatchTableSkeleton cols={aCols} count={4} /></>;
    if (data.authors.length === 0) {
      return (
        <EmptyState
          title="No authors yet"
          action={<button type="button" className="wch-btn wch-btn--primary" onClick={() => setDialog({ kind: "author" })}>Follow an author</button>}
        >
          Follow researchers whose work you want to keep up with, and their new papers are collected here. You can also follow anyone from their author page.
        </EmptyState>
      );
    }
    if (authors.length === 0) return <EmptyState title="No authors match">No author you follow fits “{query}”.</EmptyState>;
    return (
      <>
        <WatchTableHead kind="authors" cols={aCols} />
        <div className="dsc-rows">
          {authors.map((a) => (
              <AuthorRow
                key={a.author_id}
                author={a}
                cols={aCols}
                {...rowBase(`a:${a.author_id}`)}
                onOpen={() => openKey(`a:${a.author_id}`)}
                onMenu={openMenuAt(a.name, authorItems(a))}
              />
          ))}
        </div>
      </>
    );
  };

  // ── The phone ──────────────────────────────────────────────────
  // A different layout, not a smaller one (see WatchPhoneParts): cards, a
  // row of topics and authors to narrow by, and the views as tabs.
  const SORT_LABELS: Record<WatchSort, string> = { found: "Recently found", published: "Newest published", cited: "Most cited" };
  const openSortMenu = (at: { x: number; y: number }) => setMenu({
    title: "Sort papers by",
    items: (Object.keys(SORT_LABELS) as (WatchSort)[]).map((s) => ({
      label: SORT_LABELS[s],
      icon: s === loc.sort ? MenuIcon.check : <span className="wch-menu__blank" aria-hidden="true" />,
      onSelect: () => go({ sort: s }, true),
    })),
    ...at,
  });
  const openAddMenu = (at: { x: number; y: number }) => setMenu({
    title: "Keep an eye on…",
    items: [
      { label: "Watch a topic…", icon: MenuIcon.hash, hint: "New papers on a research topic", onSelect: () => setDialog({ kind: "topic", collection: loc.collection }) },
      { label: "Follow an author…", icon: MenuIcon.personPlus, hint: "New papers by someone you read", onSelect: () => setDialog({ kind: "author" }) },
    ],
    ...at,
  });

  const sourceChips: SourceChip[] = useMemo(() => [
    ...data.watches.map((w) => ({
      id: `t:${w.id}`, label: w.query, kind: "topic" as const, fresh: w.paused ? 0 : w.new,
      color: getCollectionColor(w.collection, ownPaths).solid, paused: w.paused,
    })),
    ...data.authors.map((a) => ({ id: `a:${a.author_id}`, label: a.name, kind: "author" as const, fresh: a.new })),
  ], [data.watches, data.authors, ownPaths]);

  // Swipes: right adds the paper (a full swipe commits, as on the library's
  // picks), left reaches "Not interested". Only the papers swipe; a topic or
  // an author is a place to go, and its menu is its ⋯.
  const pageRef = useRef(page);
  pageRef.current = page;
  const addRef = useRef(addPaper);
  addRef.current = addPaper;
  const rowSwipe = useRowSwipe({
    enabled: isPhone && loc.view === "new",
    onLeadingCommit: useCallback((doi: string) => {
      const it = pageRef.current.find((x) => x.doi === doi);
      if (it) void addRef.current(it);
    }, []),
  });

  // A long press is the menu, as the library's rows have it — the ⋯ on a
  // topic or an author, or the whole of a paper's actions.
  const menuForKey = useRef<(key: string, at: { x: number; y: number }) => void>(() => undefined);
  menuForKey.current = (key, at) => {
    if (key.startsWith("t:")) {
      const w = data.watches.find((x) => `t:${x.id}` === key);
      if (w) openMenuAt(w.query, topicItems(w))(at);
    } else if (key.startsWith("a:")) {
      const a = data.authors.find((x) => `a:${x.author_id}` === key);
      if (a) openMenuAt(a.name, authorItems(a))(at);
    } else {
      const it = data.items.find((x) => x.doi === key);
      if (it) openMenuAt(it.title.trim() || "Untitled paper", paperItems(it))(at);
    }
  };
  const longPress = useLongPress(
    useCallback((el: HTMLElement, p: { clientX: number; clientY: number }) => {
      const key = el.dataset.watchKey;
      if (key) menuForKey.current(key, { x: p.clientX, y: p.clientY });
    }, []),
    isPhone,
  );

  // The next page of papers arrives before the reader reaches the end.
  const moreRef = useRef<HTMLDivElement | null>(null);
  const hasMore = page.length < visible.length;
  useEffect(() => {
    const el = moreRef.current;
    if (!isPhone || !el || !hasMore || typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver(([entry]) => { if (entry.isIntersecting) setShown((n) => n + PAGE); }, { rootMargin: "600px" });
    io.observe(el);
    return () => io.disconnect();
  }, [isPhone, hasMore, shown]);

  const views: { id: WatchView; label: string }[] = [
    { id: "new", label: "Papers" },
    { id: "topics", label: "Topics" },
    { id: "authors", label: "Authors" },
  ];

  const dialogs = (
    <>
      {dialog?.kind === "topic" && (
        <WatchTopicDialog
          collections={collectionNames}
          watches={data.watches}
          maxWatches={data.max_watches}
          initialCollection={dialog.collection}
          editing={dialog.editing}
          onDone={() => setDialog(null)}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "author" && (
        <FollowAuthorDialog authors={data.authors} maxAuthors={data.max_authors} onClose={() => setDialog(null)} />
      )}
    </>
  );
  const undoToast = undoable && (
        <BottomStack>
          <div className="doc-hl-undo-toast doc-hl-undo-toast--fixed" role="status" aria-live="polite">
            <span className="discover-undo__label">{undoable.label}</span>
            <button
              className="doc-hl-undo-toast__btn"
              onClick={() => { const u = undoable; setUndoable(null); void attempt(u.undo); }}
            >
              Undo
            </button>
          </div>
        </BottomStack>
  );
  // On a phone Watching is the second half of the Discover tab.
  const phoneHeader = <DiscoverPhoneShell active={{ kind: "watching" }} collections={discoveryCollections} />;

  if (isPhone) {
    const selectedSource = filters.topic !== null ? `t:${filters.topic}` : filters.author !== null ? `a:${filters.author}` : null;
    const anchorOf = (el: HTMLElement) => { const r = el.getBoundingClientRect(); return { x: r.left, y: r.bottom + 4 }; };
    const pCount = firstLoad ? null : visible.length === data.items.length ? `${visible.length}` : `${visible.length} of ${data.items.length}`;

    const phonePapers = () => {
      if (firstLoad) return <RefRowSkeletonList count={6} />;
      if (nothingWatched || visible.length === 0) return papersBody();
      return (
        <>
          <div className="discover-ref-list wch-cards" ref={rowSwipe.attach}>
            {groups.map((g) => (
              <div key={g.key} role="group" aria-label={g.label || "Papers"}>
                {g.label && (
                  <WatchTableSection label={g.label} count={g.key === "new" ? freshVisible : visible.length - freshVisible} fresh={g.key === "new"} />
                )}
                {g.items.map((it) => {
                  const imported = importedDois.has(it.doi.toLowerCase());
                  const adding = addingDois.has(it.doi.toLowerCase());
                  return (
                    <PaperSwipeShell
                      key={it.doi}
                      id={it.doi}
                      canAdd={!imported && !adding}
                      addLabel={(() => { const shelf = watchItemCollection(it, filters); return shelf ? `Add to ${collectionOwnLabel(shelf)}` : "Add to library"; })()}
                      onAdd={() => { rowSwipe.close(); void addPaper(it); }}
                      onDismiss={() => { rowSwipe.close(); dismiss(it); }}
                    >
                      <WatchCard
                        item={it}
                        imported={imported}
                        adding={adding}
                        selected={selectedDoi === it.doi}
                        narrowedTo={selectedSource}
                        onOpen={() => { if (rowSwipe.isSuppressingClick()) return; setFocusedKey(it.doi); setSelectedDoi(it.doi); }}
                        onHide={() => dismiss(it)}
                        onMenu={openMenuAt(it.title.trim() || "Untitled paper", paperItems(it))}
                        onSource={(s) => (s.kind === "topic"
                          ? onFilters({ topic: s.watch_id ?? null, author: null })
                          : onFilters({ author: s.author_id ?? null, topic: null }))}
                        longPress={longPress}
                      />
                    </PaperSwipeShell>
                  );
                })}
              </div>
            ))}
          </div>
          {hasMore ? (
            <div className="lib-list-end" ref={moreRef}>
              <button type="button" className="lib-list-end__more" onClick={() => setShown((n) => n + PAGE)}>Show more</button>
              <span className="lib-list-end__count" aria-live="polite">{page.length} of {visible.length}</span>
            </div>
          ) : visible.length > 12 && (
            <div className="lib-list-end lib-list-end--done">
              <span className="lib-list-end__count">{visible.length} papers · that's everything</span>
            </div>
          )}
        </>
      );
    };

    const phoneTopics = () => {
      if (firstLoad || data.watches.length === 0 || topics.length === 0) return topicsBody();
      return (
        <div className="wch-lrows">
          {topics.map((w) => (
            <TopicListRow
              key={w.id}
              watch={w}
              known={known}
              allCollections={ownPaths}
              onOpen={() => openKey(`t:${w.id}`)}
              onMenu={openMenuAt(w.query, topicItems(w))}
              longPress={longPress}
            />
          ))}
          <p className="wch-lrows__foot">
            {data.watches.length >= data.max_watches
              ? `You've reached the limit of ${data.max_watches} topics. Stop watching one to add another.`
              : `${data.watches.length} of ${data.max_watches} topics · each is searched every day`}
          </p>
        </div>
      );
    };

    const phoneAuthors = () => {
      if (firstLoad || data.authors.length === 0 || authors.length === 0) return authorsBody();
      return (
        <div className="wch-lrows">
          {authors.map((a) => (
            <AuthorListRow
              key={a.author_id}
              author={a}
              onOpen={() => openKey(`a:${a.author_id}`)}
              onMenu={openMenuAt(a.name, authorItems(a))}
              longPress={longPress}
            />
          ))}
          <p className="wch-lrows__foot">Their new papers are checked every day. You can also follow anyone from their author page.</p>
        </div>
      );
    };

    return (
      <div className="discover-page wch wch-phone">
        {phoneHeader}

        <div className="wch-pbar">
          <div className="lib-filterbar lib-filterbar--top wch-pbar__row" role="search">
            <div className="lib-searchbar__input-wrap lib-searchbar__input-wrap--signature">
              <span className="lib-searchbar__icon"><IconSearch /></span>
              <input
                id={SEARCH_ID}
                className="lib-searchbar__input"
                type="search"
                enterKeyHint="search"
                placeholder={loc.view === "topics" ? "Search topics…" : loc.view === "authors" ? "Search authors…" : "Search these papers…"}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                aria-label="Search"
              />
              {query && (
                <button className="lib-searchbar__clear" onClick={() => setQuery("")} aria-label="Clear search"><IconX /></button>
              )}
            </div>
            <button
              type="button"
              className="lib-filter-btn wch-padd"
              data-watch-menu-trigger
              aria-haspopup="menu"
              aria-label="Watch a topic or follow an author"
              onClick={(e) => openAddMenu(anchorOf(e.currentTarget))}
            >
              <IconPlus />
            </button>
          </div>
          {error && !loading && (
            <p className="discover-verdict-error" role="alert">
              {error}{" "}
              <button type="button" className="wch-inline-link" onClick={() => void loadWatchlist()}>Try again</button>
            </p>
          )}
          {notice && (
            <p className="discover-verdict-error" role="alert">
              {notice}{" "}
              <button type="button" className="wch-inline-link" onClick={() => { setLocalNotice(null); clearWatchlistNotice(); }}>Dismiss</button>
            </p>
          )}
        </div>

        {loc.view === "new" && !nothingWatched && loaded && sourceChips.length > 0 && (
          <SourceChips
            chips={sourceChips}
            selected={selectedSource}
            onPick={(id) => (id === null ? onFilters({ topic: null, author: null }) : pickSource(id))}
            onAdd={() => openAddMenu({ x: 0, y: 0 })}
          />
        )}

        {loc.view === "new" && !nothingWatched && (
          <div className={`dsc-pscope wch-pscope${scope.menu ? " wch-pscope--named" : ""}`} style={scope.color ? ({ "--scope-col": scope.color } as CSSProperties) : undefined}>
            <h1 className="dsc-pscope__title" title={scope.label}>
              {scope.color
                ? <span className="dsc-pscope__dot" style={{ background: scope.color }} aria-hidden="true" />
                : scope.icon ? <span className="wch-scope__icon" aria-hidden="true">{scope.icon}</span> : null}
              <span className="dsc-pscope__label">{scope.label}</span>
            </h1>
            {pCount !== null && <span className="dsc-pscope__count" aria-live="polite">{pCount}</span>}
            {scope.status && (
              <span className={`wch-status wch-status--${scope.status.key}${scope.status.warn ? " wch-status--warn" : ""}`}>{scope.status.label}</span>
            )}
            {scope.menu && (
              <button
                type="button"
                className="wch-pscope__more"
                data-watch-menu-trigger
                aria-haspopup="menu"
                aria-label={`Actions for ${scope.label}`}
                onClick={(e) => setMenu({ title: scope.label, items: scope.menu!(), ...anchorOf(e.currentTarget) })}
              >
                <svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="5" cy="12" r="1.8" /><circle cx="12" cy="12" r="1.8" /><circle cx="19" cy="12" r="1.8" /></svg>
              </button>
            )}
            <button
              type="button"
              className="dsc-pscope__sort"
              data-watch-menu-trigger
              aria-haspopup="menu"
              aria-label={`Sorted by ${SORT_LABELS[loc.sort]}. Change order`}
              onClick={(e) => openSortMenu(anchorOf(e.currentTarget))}
            >
              {SORT_LABELS[loc.sort]}
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.25" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <polyline points="8 9 12 5 16 9" /><polyline points="16 15 12 19 8 15" />
              </svg>
            </button>
          </div>
        )}

        {loc.view === "new" && filters.collection !== null && (
          <div className="lib-applied wch-papplied">
            <button
              type="button"
              className="lib-applied__chip"
              onClick={() => onFilters({ collection: null })}
              aria-label={`Show papers for every collection, not only ${collectionOwnLabel(filters.collection)}`}
            >
              <span className="lib-applied__label">For {collectionOwnLabel(filters.collection)}</span>
              <IconX />
            </button>
          </div>
        )}

        <div className="wch-pbody" ref={tableRef}>
          {loc.view === "new" ? phonePapers() : loc.view === "topics" ? phoneTopics() : phoneAuthors()}
        </div>

        {detailOpen && renderDetail(false)}
        {menu && <WatchMenu menu={menu} onClose={closeMenu} />}
        {dialogs}
        {undoToast}
      </div>
    );
  }

  return (
    <div className={`dsc wch${detailOpen && isSplit ? " dsc--detail-open" : ""}`}>
      {/* The bar: the library's toolbar, with what there is to narrow by. */}
      <div className="dsc-bar wch-bar">
        <div className="lib-toolbar lib-toolbar--discover wch-toolbar" role="search">
          <div className="lib-searchbar__input-wrap lib-searchbar__input-wrap--signature">
            <span className="lib-searchbar__icon"><IconSearch /></span>
            <input
              id={SEARCH_ID}
              className="lib-searchbar__input"
              type="search"
              placeholder={loc.view === "topics" ? "Search topics…" : loc.view === "authors" ? "Search authors…" : "Search title, author, venue…"}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => { if (e.key === "Escape" && query) { e.stopPropagation(); setQuery(""); } }}
              aria-label="Search (press / to focus)"
            />
            {query ? (
              <button className="lib-searchbar__clear" onClick={() => setQuery("")} title="Clear" aria-label="Clear search"><IconX /></button>
            ) : (
              <kbd className="lib-searchbar__kbd" aria-hidden="true">/</kbd>
            )}
          </div>

          {/* On a phone there is no sidebar beside the page: the three views
              are a menu in the bar instead. */}
          {isPhone && (
            <label className="wch-viewpick">
              <select value={loc.view} onChange={(e) => go({ view: e.target.value as WatchView })} aria-label="Show">
                {views.map((v) => <option key={v.id} value={v.id}>{v.label}</option>)}
              </select>
            </label>
          )}

          {loc.view === "new" && !nothingWatched && (
            <div className="lib-toolbar__facets" role="group" aria-label="Filters">
              <FilterMenu
                label="From"
                mode="single"
                options={sourceOptions}
                selected={sourceSelected}
                onToggle={pickSource}
                onClear={() => onFilters({ topic: null, author: null })}
                anyLabel="All topics and authors"
                emptyLabel="Nothing watched"
                searchPlaceholder="Find a topic or author"
              />
              {/* Only reached from a collection's discovery feed, so it shows
                  as what it is: a narrowing that can be taken off. */}
              {filters.collection !== null && (
                <button
                  type="button"
                  className="lib-scope-chip"
                  style={{ "--scope-col": getCollectionColor(filters.collection, ownPaths).solid } as CSSProperties}
                  onClick={() => onFilters({ collection: null })}
                  aria-label={`Show papers for every collection, not only ${collectionOwnLabel(filters.collection)}`}
                >
                  For {collectionOwnLabel(filters.collection)}<IconX />
                </button>
              )}
              {active && (
                <button type="button" className="lib-facets__reset" onClick={() => onFilters(NO_WATCH_FILTERS)} title="Clear every filter">
                  Clear
                </button>
              )}
            </div>
          )}

          <div className="lib-toolbar__end">
            <button type="button" className="lib-select-toggle wch-follow" onClick={() => setDialog({ kind: "author" })} title="Follow an author" aria-label="Follow an author">
              <IconPerson /><span className="wch-follow__label">Follow an author</span>
            </button>
            <button type="button" className="lib-upload-btn" onClick={() => setDialog({ kind: "topic", collection: loc.collection })} title="Watch a topic" aria-label="Watch a topic">
              <IconPlus /><span className="lib-upload-btn__label">Watch a topic</span>
            </button>
          </div>
        </div>

        {error && !loading && (
          <p className="discover-verdict-error" role="alert">
            {error}{" "}
            <button type="button" className="wch-inline-link" onClick={() => void loadWatchlist()}>Try again</button>
          </p>
        )}
        {notice && (
          <p className="discover-verdict-error" role="alert">
            {notice}{" "}
            <button type="button" className="wch-inline-link" onClick={() => { setLocalNotice(null); clearWatchlistNotice(); }}>Dismiss</button>
          </p>
        )}
      </div>

      <div className="dsc-body">
        <div className="dsc-list">
          {/* The scope line: where in Watching this is, pinned over the heads. */}
          <div className="dsc-scope wch-scope" style={scope.color ? ({ "--scope-col": scope.color } as CSSProperties) : undefined}>
            <nav className="dsc-scope__crumbs" aria-label="Watching">
              <button
                type="button"
                className="lib-scopebar__crumb dsc-scope__home"
                onClick={() => go({ view: "new", topic: null, author: null, collection: null, q: "" })}
                title="All papers from your topics and authors"
              >
                <WatchMark />
                Watching
              </button>
              <span className="lib-scopebar__crumb-wrap">
                <span className="lib-scopebar__sep" aria-hidden="true">/</span>
                <h1 className="lib-scopebar__here" title={scope.label}>
                  {scope.color ? <span className="lib-scopebar__dot" aria-hidden="true" /> : scope.icon ? <span className="wch-scope__icon" aria-hidden="true">{scope.icon}</span> : null}
                  <span className="dsc-scope__label">{scope.label}</span>
                </h1>
              </span>
            </nav>
            {!firstLoad && (
              <span className="lib-scopebar__meta" aria-live="polite">{scope.meta}</span>
            )}
            {scope.status && (
              <span className={`wch-status wch-status--${scope.status.key}${scope.status.warn ? " wch-status--warn" : ""}`} title={scope.status.note}>
                {scope.status.label}
              </span>
            )}
            {scope.menu && (
              <button
                type="button"
                className="wch-scope__more"
                data-watch-menu-trigger
                aria-haspopup="menu"
                aria-label={`Actions for ${scope.label}`}
                title="Actions"
                onClick={(e) => {
                  const r = e.currentTarget.getBoundingClientRect();
                  setMenu((m) => (m ? null : { title: scope.label, items: scope.menu!(), x: r.left, y: r.bottom + 4 }));
                }}
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="5" cy="12" r="1.8" /><circle cx="12" cy="12" r="1.8" /><circle cx="19" cy="12" r="1.8" /></svg>
              </button>
            )}
          </div>

          <div className="dsc-table wch-table" ref={tableRef}>
            {loc.view === "new" ? papersBody() : loc.view === "topics" ? topicsBody() : authorsBody()}
          </div>
        </div>

        {detailOpen && isSplit && (
          <div className="dsc-detail" aria-label="Paper detail">{renderDetail(true)}</div>
        )}
      </div>
      {detailOpen && !isSplit && renderDetail(false)}

      {menu && <WatchMenu menu={menu} onClose={closeMenu} />}

      {dialogs}
      {undoToast}
    </div>
  );
}
