import {
  Suspense, lazy, useCallback, useEffect, useId, useMemo, useRef, useState,
  type KeyboardEvent, type ReactNode,
} from "react";
import { Link } from "react-router-dom";
import { getCollectionColor } from "../../lib/collectionColors";
import { collectionLabel } from "../../lib/discovery";
import { LAYOUT_LABELS, type MapLayout } from "../../lib/graphLayout";
import {
  filterBounds,
  isHiddenKind,
  isNarrowing,
  passesFilters,
  restingMapState,
  type MapFilters,
  type MapState,
} from "../../lib/mapFilters";
import {
  bridgePairs,
  buildAdjacency,
  commonNeighbours,
  findFindings,
  linkKey,
  nodeAuthors,
  nodeDetail,
  nodesByAuthor,
  pathLinkKeys,
  searchNodes,
  shortestPath,
  type Finding,
  type GraphNode,
  type GraphView,
  type PaperGraphResponse,
  type SizeBy,
} from "../../lib/paperGraph";
import CitationMapFilters from "./CitationMapFilters";
import { NodeDot, PaperList } from "./citationMapParts";
import { IconSearch, IconX } from "./icons";
import type { PaperGraphHandle } from "./PaperGraphCanvas";

// The force-directed graph (and its canvas physics library) is fetched when a
// surface first draws it.
const PaperGraphCanvas = lazy(() => import("./PaperGraphCanvas"));

/**
 * The citation map as a tool: the canvas, and everything a reader needs to ask
 * it a question.
 *
 * The canvas alone is a picture. It shows that the library has a shape and
 * leaves the reader to squint at it, and what they can do with a dot is hover
 * it. This is the layer that turns the picture into something to work with,
 * and each control exists for one question the picture could not answer:
 *
 *   search      — "where is this paper?" Typing finds it, lights its matches,
 *                 and choosing one brings it to the middle.
 *   findings    — "what should I be noticing?" The patterns worth seeing —
 *                 papers bridging collections, the reader's most built-on
 *                 work, references they lean on without holding, papers with
 *                 no links at all — computed, counted, and lit on request.
 *   arrangement — "when?" and "where do my collections overlap?", by giving
 *                 position a meaning it does not have by default.
 *   the card    — "what is this, and what is it connected to?" A selected
 *                 paper's neighbours as a list, each one a way to walk on,
 *                 and whatever the surface lets the reader *do* with it.
 *   filters     — "which of these?" Peer-reviewed or preprint, a span of
 *                 years, papers tied to several of the reader's, papers the
 *                 field has taken up. They grey what does not match and move
 *                 nothing (see lib/mapFilters.ts).
 *   several     — "what do these have in common?" Shift-click a second paper,
 *                 or shift-drag across a cluster, and the card becomes the
 *                 selection's: the papers citing all of them, the references
 *                 all of them share, the chain of citations between two, and
 *                 what the surface can do with the lot at once.
 *   an author   — "what else of theirs is here?" Every name on a card lights
 *                 that author's papers across the map.
 *
 * The card's actions are the surface's to supply, because they differ: the
 * picker can open a feed or send an outside paper to the library, the feed can
 * do neither and has a detail pane of its own. The panel owns looking; the
 * surface owns acting.
 *
 * The canvas is a pointer-only thing and cannot be made otherwise — there is
 * no sensible tab order over three thousand dots. Search, the finding lists
 * and the card are therefore also the keyboard's way in: every paper on the
 * map can be reached, selected and acted on without touching the canvas.
 * With the canvas focused the arrow keys walk the selection along citations,
 * in whichever direction the next paper lies on screen.
 */

interface Props {
  view: GraphView;
  loading: boolean;
  error: boolean;
  onRetry: () => void;
  /** Every collection name, so accents match the rest of the page. */
  collectionNames: string[];
  /** The collection being pointed at elsewhere on the page, or null. */
  highlight?: string | null;
  title?: string;
  /** The selection is the surface's: a table row can make it as well as a click. */
  selectedId: string | null;
  onSelect: (id: string | null) => void;
  /** Papers the surface wants lit — the rows its filters left, say. */
  emphasis?: ReadonlySet<string> | null;
  /** Papers that have left the surface and should leave the map with them. */
  concealed?: ReadonlySet<string> | null;
  /** A paper pointed at from outside the map. */
  pointedId?: string | null;
  /** What the reader can do with the selected paper. */
  renderActions?: (node: GraphNode) => ReactNode;
  /** More about the selected paper (its abstract, say), shown at the top of
   *  the card's scrolling body when the surface has something to show. */
  renderDetails?: (node: GraphNode) => ReactNode;
  /** Whether a selected paper gets the card. A surface with a detail pane of
   *  its own for some papers says no for those. */
  cardFor?: (node: GraphNode) => boolean;
  /** The arrangements on offer. One, or none, hides the control. */
  layouts?: MapLayout[];
  /** The line along the bottom when nothing more specific is being said. */
  hint?: string;
  /**
   * Bring the rest of a library paper's citers onto the map. Offered on a
   * paper the cap cut short, where the surface can fetch them.
   */
  onExpand?: (node: GraphNode) => void;
  /** The paper whose citers are on their way, and those already fetched. */
  expandingId?: string | null;
  expandedIds?: ReadonlySet<string>;
  /**
   * Ask the server what a selection of library papers shares. The drawn map
   * answers from the citers it kept; this answers from all of them.
   */
  fetchCommon?: (ids: string[]) => Promise<PaperGraphResponse>;
  /** Lay papers that came back from `fetchCommon` over the map. */
  onAdd?: (extra: Pick<PaperGraphResponse, "nodes" | "links">) => void;
  /** What the reader can do with several selected papers at once. */
  renderBulkActions?: (nodes: GraphNode[], clear: () => void) => ReactNode;
  /** Where an author's own page is, when the surface has one. */
  authorHref?: (name: string) => string;
  /** The state to open with — from a link, say. Read once. */
  initialState?: MapState;
  /** The arrangement, filters or selection of several changed. */
  onStateChange?: (state: MapState) => void;
}

/** What is being pointed out on the map, when it is not a selection. */
type Spotlight =
  | { kind: "finding"; key: Finding["key"]; pair?: string }
  | { kind: "author"; name: string };

/** The most library papers a "what do these share" question is asked about. */
const MAX_COMMON = 8;
/** The most common citers the server sends back; past it, it sends the best. */
const COMMON_SENT = 200;

/** What the server said a selection shares, for the selection it was asked about. */
type CommonAnswer =
  | { key: string; status: "done"; data: PaperGraphResponse }
  | { key: string; status: "error" };

const ALL_LAYOUTS: MapLayout[] = ["organic", "timeline", "collections"];
/** Neighbours listed on the card before "show all". */
const NEIGHBOUR_PREVIEW = 6;
/** Papers a finding lists. The canvas lights all of them; this is the short list. */
const FINDING_PREVIEW = 12;
/** Author names a card spells out before "and N more". */
const AUTHOR_PREVIEW = 6;
/** Selected papers a selection's card lists before "show all". */
const GROUP_PREVIEW = 4;

export default function CitationMapPanel({
  view, loading, error, onRetry, collectionNames, highlight = null, title = "Citation map",
  selectedId, onSelect, emphasis = null, concealed = null, pointedId = null,
  renderActions, renderDetails, cardFor, layouts = ALL_LAYOUTS, hint,
  onExpand, expandingId = null, expandedIds, fetchCommon, onAdd, renderBulkActions, authorHref,
  initialState = restingMapState, onStateChange,
}: Props) {
  const handle = useRef<PaperGraphHandle | null>(null);
  const panelRef = useRef<HTMLElement | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);

  const [layout, setLayout] = useState<MapLayout>(
    () => (layouts.includes(initialState.layout) ? initialState.layout : "organic")
  );
  const [sizeBy, setSizeBy] = useState<SizeBy>(initialState.sizeBy);
  const [filters, setFilters] = useState<MapFilters>(initialState.filters);
  const [filtersOpen, setFiltersOpen] = useState(false);
  /** Several papers selected together. One paper is the surface's `selectedId`. */
  const [group, setGroup] = useState<string[]>(initialState.group);
  const [query, setQuery] = useState("");
  const [searchOpen, setSearchOpen] = useState(false);
  const [cursor, setCursor] = useState(0);
  const [spot, setSpot] = useState<Spotlight | null>(null);

  const ready = !loading && !error && view.nodes.length > 0;

  // Tell the surface when something a link should keep has changed. Not on
  // mount: the state it opened with is the state it was given.
  const mapState = useMemo<MapState>(() => ({ layout, sizeBy, filters, group }), [layout, sizeBy, filters, group]);
  const notify = useRef(onStateChange);
  notify.current = onStateChange;
  const told = useRef(false);
  useEffect(() => {
    if (!told.current) { told.current = true; return; }
    notify.current?.(mapState);
  }, [mapState]);

  /** Everything not being drawn: what the surface took away, and whichever
   *  kind of outside paper the reader has switched off. */
  const hiddenIds = useMemo(() => {
    if (!filters.hideCiters && !filters.hideFoundations) return concealed;
    const out = new Set<string>(concealed ?? []);
    for (const n of view.nodes) if (isHiddenKind(n, filters)) out.add(n.id);
    return out;
  }, [concealed, filters, view.nodes]);
  const showOutside = !(filters.hideCiters && filters.hideFoundations);

  const visibleNodes = useMemo(
    () => (hiddenIds ? view.nodes.filter((n) => !hiddenIds.has(n.id)) : view.nodes),
    [view.nodes, hiddenIds]
  );
  const byId = useMemo(() => new Map(view.nodes.map((n) => [n.id, n])), [view.nodes]);
  const adjacency = useMemo(() => buildAdjacency(view), [view]);

  // ── Filters ──────────────────────────────────────────────────────
  // The controls are drawn from everything the surface has not taken away,
  // including a kind the reader switched off: its switch still needs a count.
  const bounds = useMemo(
    () => filterBounds(concealed ? view.nodes.filter((n) => !concealed.has(n.id)) : view.nodes),
    [view.nodes, concealed]
  );
  const narrowing = isNarrowing(filters);
  /** The papers a list may name: on the canvas, and lit under the filters. */
  const keep = useCallback((ids: readonly string[]): string[] => ids.filter((id) => {
    const n = byId.get(id);
    return !!n && !hiddenIds?.has(id) && (!narrowing || passesFilters(n, filters));
  }), [byId, hiddenIds, narrowing, filters]);
  const matching = useMemo(() => {
    if (!narrowing) return null;
    const outside = visibleNodes.filter((n) => !n.in_library);
    return { lit: outside.filter((n) => passesFilters(n, filters)).length, of: outside.length };
  }, [narrowing, visibleNodes, filters]);

  // ── Findings, and an author's papers ─────────────────────────────
  const findings = useMemo(() => {
    return findFindings(view, adjacency)
      .map((f) => ({ ...f, ids: keep(f.ids) }))
      .filter((f) => f.ids.length > 0);
  }, [view, adjacency, keep]);
  const finding = spot?.kind === "finding" ? findings.find((f) => f.key === spot.key) ?? null : null;

  /** The bridges, split by the pair of collections each one joins. */
  const pairs = useMemo(() => {
    if (finding?.key !== "bridges") return [];
    return bridgePairs(view, adjacency)
      .map((p) => ({ ...p, key: `${p.a}\u0000${p.b}`, ids: keep(p.ids) }))
      .filter((p) => p.ids.length > 0);
  }, [finding, view, adjacency, keep]);
  const pair = spot?.kind === "finding" && spot.pair ? pairs.find((p) => p.key === spot.pair) ?? null : null;

  const lensIds = useMemo(
    () => (spot?.kind === "author" ? keep(nodesByAuthor(view.nodes, spot.name).map((n) => n.id)) : []),
    [spot, view.nodes, keep]
  );
  /** The papers the spotlight names, or null when there is none. */
  const spotIds = spot?.kind === "author" ? lensIds : pair ? pair.ids : finding ? finding.ids : null;

  // ── Several papers at once ───────────────────────────────────────
  // A selection of one is the surface's business. A selection made
  // somewhere else — a table row — replaces whatever was gathered here.
  useEffect(() => { if (selectedId) setGroup([]); }, [selectedId]);

  const groupIds = useMemo(
    () => group.filter((id) => byId.has(id) && !hiddenIds?.has(id)),
    [group, byId, hiddenIds]
  );
  const multi = groupIds.length >= 2;
  const groupNodes = useMemo(() => groupIds.map((id) => byId.get(id)!), [groupIds, byId]);

  const common = useMemo(() => {
    if (!multi) return { citers: [], references: [] };
    const c = commonNeighbours(adjacency, groupIds);
    const order = (ids: string[]) => keep(ids).sort((a, b) => {
      const x = byId.get(a)!;
      const y = byId.get(b)!;
      return Number(y.in_library) - Number(x.in_library) || y.reach - x.reach || (y.citations ?? 0) - (x.citations ?? 0);
    });
    return { citers: order(c.citers), references: order(c.references) };
  }, [multi, adjacency, groupIds, keep, byId]);

  /** The chain of citations between two selected papers. */
  const path = useMemo(
    () => (groupIds.length === 2 ? shortestPath(adjacency, groupIds[0], groupIds[1], hiddenIds) : null),
    [groupIds, adjacency, hiddenIds]
  );

  // What the server knows the selection shares, beyond the citers drawn.
  const commonKey = multi && fetchCommon && groupIds.length <= MAX_COMMON && groupNodes.every((n) => n.in_library)
    ? [...groupIds].sort().join(",")
    : null;
  const [answer, setAnswer] = useState<CommonAnswer | null>(null);
  const ask = useRef(fetchCommon);
  ask.current = fetchCommon;
  useEffect(() => {
    if (!commonKey || !ask.current) return;
    let stale = false;
    ask.current(commonKey.split(","))
      .then((data) => { if (!stale) setAnswer({ key: commonKey, status: "done", data }); })
      .catch(() => { if (!stale) setAnswer({ key: commonKey, status: "error" }); });
    return () => { stale = true; };
  }, [commonKey]);
  const commonAnswer = answer && answer.key === commonKey ? answer : null;
  /** Papers the server found that are not on the map yet. */
  const offMap = useMemo(
    () => (commonAnswer?.status === "done" ? commonAnswer.data.nodes.filter((n) => !byId.has(n.id)) : []),
    [commonAnswer, byId]
  );

  const multiLit = useMemo(() => {
    if (!multi) return null;
    return new Set([...groupIds, ...common.citers, ...common.references, ...(path ?? [])]);
  }, [multi, groupIds, common, path]);
  /** The citations the selection is about: what it shares, and its chain. */
  const strongLinks = useMemo(() => {
    if (!multi) return null;
    const out = new Set<string>(path ? pathLinkKeys(path) : []);
    for (const g of groupIds) {
      for (const c of common.citers) out.add(linkKey(c, g));
      for (const r of common.references) out.add(linkKey(g, r));
    }
    return out;
  }, [multi, groupIds, common, path]);

  const matches = useMemo(
    () => searchNodes(narrowing ? visibleNodes.filter((n) => passesFilters(n, filters)) : visibleNodes, query, Infinity),
    [visibleNodes, narrowing, filters, query]
  );
  const results = matches.slice(0, 8);

  const libraryCount = useMemo(() => visibleNodes.filter((n) => n.in_library).length, [visibleNodes]);
  const outsideCount = useMemo(
    () => view.nodes.filter((n) => !n.in_library && !concealed?.has(n.id)).length,
    [view.nodes, concealed]
  );
  const hasPicks = useMemo(() => visibleNodes.some((n) => n.pick), [visibleNodes]);
  const hasFoundations = useMemo(() => visibleNodes.some((n) => n.kind === "foundation"), [visibleNodes]);
  const libraryCollections = useMemo(
    () => [...new Set(view.nodes.filter((n) => n.in_library).map((n) => n.collection))],
    [view.nodes]
  );

  // What is lit, most specific question first: a typed query, then a
  // selection of several, then whatever is being pointed out, then whatever
  // the surface asked for — the last narrowed by the filters, which every
  // list above has already been through.
  const lit = useMemo<ReadonlySet<string> | null>(() => {
    if (query.trim()) return new Set(matches.map((n) => n.id));
    if (multiLit) return multiLit;
    if (spotIds) return new Set(spotIds);
    if (!narrowing) return emphasis;
    const out = new Set<string>();
    for (const n of visibleNodes) {
      if ((!emphasis || emphasis.has(n.id)) && passesFilters(n, filters)) out.add(n.id);
    }
    return out;
  }, [query, matches, multiLit, spotIds, narrowing, emphasis, visibleNodes, filters]);

  const selected = !multi && selectedId && !hiddenIds?.has(selectedId) ? byId.get(selectedId) ?? null : null;
  const selectedIds = useMemo(
    () => (multi ? groupIds : selected ? [selected.id] : []),
    [multi, groupIds, selected]
  );

  /**
   * Bring a paper into view when it was chosen somewhere other than on the
   * canvas. A paper the reader has just clicked is, by definition, already
   * where they are looking; one chosen from a list may be anywhere.
   */
  const pickedOnCanvas = useRef<string | null>(null);
  useEffect(() => {
    if (!selectedId) { pickedOnCanvas.current = null; return; }
    if (pickedOnCanvas.current === selectedId) return;
    const frame = requestAnimationFrame(() => handle.current?.centerOn(selectedId));
    return () => cancelAnimationFrame(frame);
  }, [selectedId]);

  const clearGroup = useCallback(() => setGroup([]), []);

  /**
   * A click on the canvas. Plain, it selects the paper (or, on empty canvas,
   * clears). With shift it adds the paper to what is selected, or takes it
   * back out — and a selection that falls back to one paper is handed back to
   * the surface as an ordinary selection.
   */
  const selectOnCanvas = useCallback((node: GraphNode | null, additive?: boolean) => {
    if (!node || !additive) {
      pickedOnCanvas.current = node?.id ?? null;
      setGroup([]);
      onSelect(node?.id ?? null);
      return;
    }
    const current = multi ? groupIds : selected ? [selected.id] : [];
    const next = current.includes(node.id) ? current.filter((id) => id !== node.id) : [...current, node.id];
    if (next.length >= 2) {
      setGroup(next);
      onSelect(null);
    } else {
      pickedOnCanvas.current = next[0] ?? null;
      setGroup([]);
      onSelect(next[0] ?? null);
    }
  }, [onSelect, multi, groupIds, selected]);

  const selectMany = useCallback((ids: string[]) => {
    if (ids.length === 0) return;
    if (ids.length === 1) {
      pickedOnCanvas.current = ids[0];
      setGroup([]);
      onSelect(ids[0]);
      return;
    }
    setGroup(ids);
    onSelect(null);
  }, [onSelect]);

  const choose = useCallback((id: string) => {
    pickedOnCanvas.current = null;
    setGroup([]);
    onSelect(id);
  }, [onSelect]);

  const chooseResult = (node: GraphNode) => {
    setQuery("");
    setSearchOpen(false);
    choose(node.id);
    // So the arrow keys carry on from the paper just found.
    handle.current?.focus();
  };

  /**
   * Move the selection one citation along, towards whichever neighbour lies
   * in the direction of the arrow on screen.
   *
   * A graph has no rows or columns to step through, but the reader is looking
   * at a picture, and "the one up and to the right" is how they would say
   * which neighbour they mean. So the neighbours are scored by how far off the
   * arrow's direction they lie and how far away they are, and anything more
   * than about seventy degrees off is not "that way" at all.
   */
  const walk = useCallback((dx: number, dy: number): boolean => {
    if (!selected) return false;
    const from = handle.current?.screenOf(selected.id);
    const nb = adjacency.get(selected.id);
    if (!from || !nb) return false;
    let best: string | null = null;
    let bestScore = Infinity;
    for (const id of new Set([...nb.cites, ...nb.citedBy])) {
      if (hiddenIds?.has(id)) continue;
      const at = handle.current?.screenOf(id);
      if (!at) continue;
      const vx = at.x - from.x;
      const vy = at.y - from.y;
      const dist = Math.hypot(vx, vy);
      if (dist < 0.5) continue;
      const along = (vx * dx + vy * dy) / dist;
      if (along < 0.35) continue;
      const score = dist / along;
      if (score < bestScore) { bestScore = score; best = id; }
    }
    if (!best) return false;
    choose(best);
    return true;
  }, [selected, adjacency, hiddenIds, choose]);

  const onSearchKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      if (results.length === 0) return;
      e.preventDefault();
      setSearchOpen(true);
      setCursor((c) => (c + (e.key === "ArrowDown" ? 1 : results.length - 1)) % results.length);
    } else if (e.key === "Enter") {
      const hit = results[cursor] ?? results[0];
      if (hit) { e.preventDefault(); chooseResult(hit); }
    } else if (e.key === "Escape" && (query || searchOpen)) {
      e.preventDefault();
      e.stopPropagation();
      setQuery("");
      setSearchOpen(false);
    }
  };

  const ARROWS: Record<string, [number, number]> = {
    ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1],
  };

  const onPanelKey = (e: KeyboardEvent<HTMLElement>) => {
    // Escape backs out one step at a time: the filter sheet, the selection,
    // then whatever is being pointed out.
    if (e.key === "Escape") {
      if (filtersOpen) { e.preventDefault(); setFiltersOpen(false); }
      else if (multi) { e.preventDefault(); setGroup([]); }
      else if (selectedId) { e.preventDefault(); onSelect(null); }
      else if (spot) { e.preventDefault(); setSpot(null); }
      return;
    }
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const target = e.target as HTMLElement;
    if (target.closest("input, textarea, select")) return;

    if (e.key === "/") {
      e.preventDefault();
      searchRef.current?.focus();
      return;
    }
    // The rest belong to the canvas: an arrow pressed in a list is scrolling.
    if (!target.classList.contains("paper-map__canvas")) return;
    const arrow = ARROWS[e.key];
    if (arrow) {
      if (selected) e.preventDefault();
      walk(arrow[0], arrow[1]);
    } else if (e.key === "f") {
      handle.current?.fit();
    } else if (e.key === "Enter" && (selected || multi)) {
      // Into the card, where what can be done with the paper is.
      const first = panelRef.current?.querySelector<HTMLElement>(
        ".dsc-mapcard__actions button:not(:disabled), .dsc-mapcard__actions a, .dsc-mapcard__paper"
      );
      if (first) { e.preventDefault(); first.focus(); }
    }
  };

  const showCard = !!selected && (cardFor ? cardFor(selected) : true);
  const listId = useId();
  const layoutChoices = layouts.filter((l) => l !== "collections" || libraryCollections.length > 1);

  const footer = finding ? (pair ? `Papers outside your library citing both ${collectionLabel(pair.a)} and ${collectionLabel(pair.b)}` : finding.hint)
    : spot?.kind === "author" ? `Papers on the map with ${spot.name} among their authors`
    : matching ? `${matching.lit.toLocaleString()} of ${matching.of.toLocaleString()} outside papers match your filters`
    : hint;
  const spotTitle = spot?.kind === "author" ? spot.name : finding?.label ?? "";

  return (
    <section className="dsc-map" aria-label={title} ref={panelRef} onKeyDown={onPanelKey}>
      <div className="dsc-map__head">
        <div className="dsc-map__row">
          <h2 className="dsc-map__title">{title}</h2>

          {ready && (
            <ul className="dsc-map__legend">
              <li>
                <span className="dsc-map__swatches" aria-hidden="true">
                  {libraryCollections.slice(0, 3).map((name) => (
                    <span key={name} className="dsc-map__swatch" style={{ background: getCollectionColor(name, collectionNames).solid }} />
                  ))}
                </span>
                {libraryCount.toLocaleString()} in your library
              </li>
              {outsideCount > 0 && (
                <li>
                  {/* The legend entry is the switch: the thing it names is the
                      thing it turns off. */}
                  <button
                    type="button"
                    className="dsc-map__toggle"
                    aria-pressed={showOutside}
                    onClick={() => setFilters((f) => ({ ...f, hideCiters: showOutside, hideFoundations: showOutside }))}
                    title={showOutside ? "Hide papers outside your library" : "Show papers outside your library"}
                  >
                    <span className="dsc-map__swatch dsc-map__swatch--outside" aria-hidden="true" />
                    {outsideCount.toLocaleString()} outside it
                  </button>
                </li>
              )}
            </ul>
          )}

          {ready && (
            <div className="dsc-map__tools">
              <div className="dsc-map__search">
                <span className="dsc-map__search-icon" aria-hidden="true"><IconSearch /></span>
                <input
                  type="search"
                  ref={searchRef}
                  className="dsc-map__search-input"
                  placeholder="Find a paper on the map"
                  aria-label="Find a paper on the map"
                  role="combobox"
                  aria-expanded={searchOpen && results.length > 0}
                  aria-controls={listId}
                  aria-autocomplete="list"
                  value={query}
                  onChange={(e) => { setQuery(e.target.value); setSearchOpen(true); setCursor(0); }}
                  onFocus={() => setSearchOpen(true)}
                  onBlur={() => setSearchOpen(false)}
                  onKeyDown={onSearchKey}
                />
                {searchOpen && query.trim() && (
                  <ul className="dsc-map__results" id={listId} role="listbox" aria-label="Matching papers">
                    {results.length === 0 ? (
                      <li className="dsc-map__results-empty" role="presentation">No paper on the map matches.</li>
                    ) : (
                      results.map((node, i) => (
                        <li key={node.id} role="option" aria-selected={i === cursor}>
                          <button
                            type="button"
                            className={`dsc-map__result${i === cursor ? " is-cursor" : ""}`}
                            tabIndex={-1}
                            // mousedown, not click: the input's blur closes the
                            // list before a click on it would land.
                            onMouseDown={(e) => { e.preventDefault(); chooseResult(node); }}
                          >
                            <NodeDot node={node} collectionNames={collectionNames} />
                            <span className="dsc-map__result-title">{node.title || "Untitled paper"}</span>
                            {node.year && <span className="dsc-map__result-year">{node.year}</span>}
                          </button>
                        </li>
                      ))
                    )}
                    {matches.length > results.length && (
                      <li className="dsc-map__results-empty" role="presentation">
                        {(matches.length - results.length).toLocaleString()} more lit on the map
                      </li>
                    )}
                  </ul>
                )}
              </div>

              <CitationMapFilters
                open={filtersOpen}
                onOpen={setFiltersOpen}
                filters={filters}
                onFilters={setFilters}
                sizeBy={sizeBy}
                onSizeBy={setSizeBy}
                bounds={bounds}
                matching={matching}
              />

              {layoutChoices.length > 1 && (
                <div className="dsc-map__seg" role="group" aria-label="Arrange the map">
                  {layoutChoices.map((l) => (
                    <button
                      key={l}
                      type="button"
                      className="dsc-map__seg-btn"
                      aria-pressed={layout === l}
                      onClick={() => setLayout(l)}
                    >
                      {LAYOUT_LABELS[l]}
                    </button>
                  ))}
                </div>
              )}

              <button
                type="button"
                className="dsc-map__icon-btn"
                onClick={() => handle.current?.fit()}
                title="Fit the whole map"
                aria-label="Fit the whole map"
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5" />
                </svg>
              </button>
            </div>
          )}
        </div>

        {ready && findings.length > 0 && (
          <div className="dsc-map__chips" role="group" aria-label="Highlight on the map">
            {findings.map((f) => (
              <button
                key={f.key}
                type="button"
                className="dsc-map__chip"
                aria-pressed={finding?.key === f.key}
                title={f.hint}
                onClick={() => {
                  setSpot((s) => (s?.kind === "finding" && s.key === f.key ? null : { kind: "finding", key: f.key }));
                  setGroup([]);
                  onSelect(null);
                }}
              >
                {f.label}
                <span className="dsc-map__chip-n">{f.ids.length.toLocaleString()}</span>
              </button>
            ))}
          </div>
        )}
      </div>

      <Suspense fallback={null}>
        <PaperGraphCanvas
          view={view}
          loading={loading}
          error={error}
          collectionNames={collectionNames}
          highlight={highlight}
          onRetry={onRetry}
          selectedIds={selectedIds}
          onSelect={selectOnCanvas}
          onLasso={selectMany}
          strongLinks={strongLinks}
          sizeBy={sizeBy}
          emphasis={lit}
          concealed={hiddenIds}
          pointedId={pointedId}
          layout={layout}
          handleRef={handle}
        />
      </Suspense>

      {ready && multi && (
        <SelectionCard
          nodes={groupNodes}
          byId={byId}
          collectionNames={collectionNames}
          common={common}
          path={path}
          answer={commonKey ? commonAnswer?.status ?? "loading" : null}
          total={commonAnswer?.status === "done" ? commonAnswer.data.total ?? 0 : 0}
          offMap={offMap.length}
          onShowOffMap={onAdd && commonAnswer?.status === "done" ? () => onAdd(commonAnswer.data) : undefined}
          onChoose={choose}
          onRemove={(id) => selectMany(groupIds.filter((x) => x !== id))}
          onClose={clearGroup}
          actions={renderBulkActions?.(groupNodes, clearGroup)}
        />
      )}

      {ready && showCard && selected && (
        <NodeCard
          node={selected}
          byId={byId}
          cites={adjacency.get(selected.id)?.cites ?? []}
          citedBy={adjacency.get(selected.id)?.citedBy ?? []}
          hiddenIds={hiddenIds}
          collectionNames={collectionNames}
          onChoose={choose}
          onClose={() => onSelect(null)}
          actions={renderActions?.(selected)}
          details={renderDetails?.(selected)}
          onAuthor={(name) => { setSpot({ kind: "author", name }); onSelect(null); }}
          onExpand={onExpand && selected.in_library && selected.hidden > 0 && !expandedIds?.has(selected.id)
            ? () => onExpand(selected)
            : undefined}
          expanding={expandingId === selected.id}
          expanded={!!expandedIds?.has(selected.id)}
        />
      )}

      {ready && !multi && !showCard && spot && spotIds && (
        <aside className="dsc-mapcard" aria-label={spotTitle}>
          <header className="dsc-mapcard__head">
            <span className="dsc-mapcard__kind">{spot.kind === "author" ? "Author" : spotTitle}</span>
            <button type="button" className="dsc-mapcard__close" onClick={() => setSpot(null)} aria-label="Clear highlight" title="Clear highlight">
              <IconX />
            </button>
          </header>
          {spot.kind === "author" ? (
            <>
              <h3 className="dsc-mapcard__title">{spot.name}</h3>
              <p className="dsc-mapcard__meta">
                {spotIds.length === 0
                  ? "None of their papers are lit under the current filters."
                  : spotIds.length === 1 ? "1 paper on the map" : `${spotIds.length.toLocaleString()} papers on the map`}
              </p>
              {authorHref && (
                <div className="dsc-mapcard__actions">
                  <Link className="dsc-mapcard__btn" to={authorHref(spot.name)}>Everything by this author</Link>
                </div>
              )}
            </>
          ) : (
            <p className="dsc-mapcard__meta">{finding?.hint}.</p>
          )}
          {/* Which two collections. "Bridges" as one set says that reading
              lists overlap; the pair says which, and that is the question. */}
          {finding?.key === "bridges" && pairs.length > 1 && (
            <div className="dsc-mapcard__pairs" role="group" aria-label="Between which collections">
              {pairs.map((p) => (
                <button
                  key={p.key}
                  type="button"
                  className="dsc-map__chip"
                  aria-pressed={pair?.key === p.key}
                  onClick={() => setSpot({ kind: "finding", key: "bridges", pair: pair?.key === p.key ? undefined : p.key })}
                >
                  <span className="dsc-map__swatch" style={{ background: getCollectionColor(p.a, collectionNames).solid }} aria-hidden="true" />
                  <span className="dsc-map__swatch" style={{ background: getCollectionColor(p.b, collectionNames).solid }} aria-hidden="true" />
                  {collectionLabel(p.a)} × {collectionLabel(p.b)}
                  <span className="dsc-map__chip-n">{p.ids.length.toLocaleString()}</span>
                </button>
              ))}
            </div>
          )}
          <PaperList
            key={`${spot.kind}-${spot.kind === "author" ? spot.name : `${spot.key}-${spot.pair ?? ""}`}`}
            ids={spotIds}
            byId={byId}
            collectionNames={collectionNames}
            preview={FINDING_PREVIEW}
            onChoose={choose}
          />
        </aside>
      )}

      {ready && (
        <p className="dsc-map__hint">
          {footer && <span>{footer}</span>}
          {!selected && !multi && !spot && (
            <span className="dsc-map__keys">Shift-click or shift-drag to select several · arrow keys walk from a selected paper</span>
          )}
          {(hasFoundations || hasPicks) && (
            <span className="dsc-map__key" aria-hidden="true">
              <span><i className="dsc-map__key-dot dsc-map__key-dot--big" />cites more of yours</span>
              {hasFoundations && <span><i className="dsc-map__key-dot dsc-map__key-dot--hollow" />cited by yours</span>}
              {hasPicks && <span><i className="dsc-map__key-dot dsc-map__key-dot--pick" />top pick</span>}
            </span>
          )}
        </p>
      )}
    </section>
  );
}

/**
 * The selected paper: what it is, what it is connected to, what can be done.
 *
 * The two lists are the point. On the canvas a paper's neighbours are lines
 * running off into a crowd; here they are titles, and each is a button that
 * moves the selection to it — which is how a reader walks a citation trail
 * instead of staring at one.
 */
function NodeCard({
  node, byId, cites, citedBy, hiddenIds, collectionNames, onChoose, onClose, actions, details,
  onAuthor, onExpand, expanding, expanded,
}: {
  node: GraphNode;
  byId: Map<string, GraphNode>;
  cites: string[];
  citedBy: string[];
  hiddenIds: ReadonlySet<string> | null;
  collectionNames: string[];
  onChoose: (id: string) => void;
  onClose: () => void;
  actions?: ReactNode;
  details?: ReactNode;
  /** Light everything on the map by one of this paper's authors. */
  onAuthor: (name: string) => void;
  /** Fetch the citers the cap left off the map; absent when there are none to fetch. */
  onExpand?: () => void;
  expanding: boolean;
  expanded: boolean;
}) {
  // The reader's own papers first: on either list they are the ones that say
  // why this paper matters to this library.
  const order = (ids: string[]) =>
    ids
      .filter((id) => byId.has(id) && !hiddenIds?.has(id))
      .sort((a, b) => Number(byId.get(b)!.in_library) - Number(byId.get(a)!.in_library));
  const out = order(cites);
  const into = order(citedBy);

  const kind = node.in_library
    ? collectionLabel(node.collection)
    : node.kind === "foundation" ? "Cited by your library" : "Cites your library";
  const authors = nodeAuthors(node);

  return (
    <aside className="dsc-mapcard" aria-label="Selected paper">
      <header className="dsc-mapcard__head">
        <span className="dsc-mapcard__kind">
          <NodeDot node={node} collectionNames={collectionNames} />
          {kind}
        </span>
        <button type="button" className="dsc-mapcard__close" onClick={onClose} aria-label="Clear selection" title="Clear selection">
          <IconX />
        </button>
      </header>

      <h3 className="dsc-mapcard__title">{node.title || "Untitled paper"}</h3>
      {(authors.length > 0 || node.venue) && (
        <p className="dsc-mapcard__byline">
          {/* Each name is a way to ask "what else of theirs is on this map". */}
          {authors.slice(0, AUTHOR_PREVIEW).map((name, i) => (
            <span key={`${name}-${i}`}>
              {i > 0 && ", "}
              <button type="button" className="dsc-mapcard__author" onClick={() => onAuthor(name)} title={`Light ${name}'s papers on the map`}>
                {name}
              </button>
            </span>
          ))}
          {authors.length > AUTHOR_PREVIEW && ` and ${authors.length - AUTHOR_PREVIEW} more`}
          {authors.length > 0 && node.venue && " · "}
          {node.venue}
        </p>
      )}
      <p className="dsc-mapcard__meta">
        {nodeDetail(node, collectionLabel).split(" · ").slice(1).join(" · ") || "No citation links on the map"}
      </p>

      {actions && <div className="dsc-mapcard__actions">{actions}</div>}

      <div className="dsc-mapcard__body">
        {details}
        {out.length > 0 && (
          <section>
            <h4 className="dsc-mapcard__h">
              {node.in_library ? "Cites" : "Builds on"} <span>{out.length.toLocaleString()}</span>
              {/* The cap trims an outside paper's edges too; say so rather
                  than let "cites 4 of yours" sit over a list of two. */}
              {!node.in_library && node.reach > out.length && (
                <em>{(node.reach - out.length).toLocaleString()} more not drawn</em>
              )}
            </h4>
            <PaperList key={`${node.id}-out`} ids={out} byId={byId} collectionNames={collectionNames} preview={NEIGHBOUR_PREVIEW} onChoose={onChoose} />
          </section>
        )}
        {into.length > 0 && (
          <section>
            <h4 className="dsc-mapcard__h">
              Cited by <span>{into.length.toLocaleString()}</span>
              {node.hidden > 0 && (
                <em title={expanded ? "Papers you hid, papers already in your library, or more than the map can take" : undefined}>
                  {node.hidden.toLocaleString()} more not drawn
                </em>
              )}
            </h4>
            <PaperList key={`${node.id}-in`} ids={into} byId={byId} collectionNames={collectionNames} preview={NEIGHBOUR_PREVIEW} onChoose={onChoose} />
          </section>
        )}
        {/* The cap exists so one much-cited paper cannot bury the library;
            lifting it for the one paper being asked about buries nothing. */}
        {(onExpand || expanding) && (
          <button type="button" className="dsc-mapcard__btn dsc-mapcard__expand" onClick={onExpand} disabled={expanding}>
            {expanding && <span className="spinner" style={{ width: 11, height: 11, borderWidth: 2 }} aria-hidden="true" />}
            {expanding ? "Fetching citing papers…" : "Show all citing papers on the map"}
          </button>
        )}
        {out.length === 0 && into.length === 0 && (
          <p className="dsc-mapcard__meta">
            {node.in_library
              ? "No citation links on the map yet. They arrive a few minutes after a paper is added."
              : "Its links are to papers not currently shown."}
          </p>
        )}
      </div>
    </aside>
  );
}

/**
 * Several papers selected at once: what they share, and what can be done with
 * them together.
 *
 * One paper's card is about that paper's own citations. This one is about the
 * papers *between* the selected ones, which is what a reader holding two
 * papers side by side is asking after — what cites both (the work that put
 * them together), what both cite (where they both came from), and, for two,
 * the shortest chain of citations from one to the other.
 *
 * The lists come from the drawn map at once, and the map draws only each
 * paper's best few citers, so for the reader's own papers the server is asked
 * as well. What it finds beyond the map is offered rather than added: a
 * selection is a question, and answering it by redrawing the map under the
 * reader's pointer would be an answer nobody asked for.
 */
function SelectionCard({
  nodes, byId, collectionNames, common, path, answer, total, offMap, onShowOffMap,
  onChoose, onRemove, onClose, actions,
}: {
  nodes: GraphNode[];
  byId: Map<string, GraphNode>;
  collectionNames: string[];
  common: { citers: string[]; references: string[] };
  path: string[] | null;
  /** Where the server's fuller answer stands; null when it was not asked. */
  answer: "loading" | "done" | "error" | null;
  /** How many outside papers cite all of the selection, by the server's count. */
  total: number;
  /** Papers the server found that the map does not draw. */
  offMap: number;
  onShowOffMap?: () => void;
  onChoose: (id: string) => void;
  onRemove: (id: string) => void;
  onClose: () => void;
  actions?: ReactNode;
}) {
  const n = nodes.length;
  const all = n === 2 ? "both" : `all ${n.toLocaleString()}`;
  const nothing = common.citers.length === 0 && common.references.length === 0 && offMap === 0;
  // The chain between two papers, without its ends: those are the selection.
  const between = path ? path.slice(1, -1) : [];

  return (
    <aside className="dsc-mapcard" aria-label="Selected papers">
      <header className="dsc-mapcard__head">
        <span className="dsc-mapcard__kind">{n.toLocaleString()} papers selected</span>
        <button type="button" className="dsc-mapcard__close" onClick={onClose} aria-label="Clear selection" title="Clear selection">
          <IconX />
        </button>
      </header>

      {actions && <div className="dsc-mapcard__actions">{actions}</div>}

      <div className="dsc-mapcard__body">
        <section>
          <ul className="dsc-mapcard__list">
            {nodes.slice(0, n <= GROUP_PREVIEW + 1 ? n : GROUP_PREVIEW).map((node) => (
              <li key={node.id} className="dsc-mapcard__picked">
                <button type="button" className="dsc-mapcard__paper" onClick={() => onChoose(node.id)} title={node.title}>
                  <NodeDot node={node} collectionNames={collectionNames} />
                  <span className="dsc-mapcard__paper-title">{node.title || "Untitled paper"}</span>
                  {node.year && <span className="dsc-mapcard__paper-year">{node.year}</span>}
                </button>
                <button
                  type="button"
                  className="dsc-mapcard__close"
                  onClick={() => onRemove(node.id)}
                  aria-label={`Remove ${node.title || "this paper"} from the selection`}
                  title="Remove from the selection"
                >
                  <IconX />
                </button>
              </li>
            ))}
          </ul>
          {n > GROUP_PREVIEW + 1 && (
            <p className="dsc-mapcard__meta">and {(n - GROUP_PREVIEW).toLocaleString()} more</p>
          )}
        </section>

        {n === 2 && (
          <section>
            <h4 className="dsc-mapcard__h">
              Citation path
              {path && <span>{path.length - 1 === 1 ? "direct" : `${path.length - 1} steps`}</span>}
            </h4>
            {!path ? (
              <p className="dsc-mapcard__meta">No chain of citations joins these two on the map.</p>
            ) : between.length === 0 ? (
              <p className="dsc-mapcard__meta">One of these cites the other.</p>
            ) : (
              <PaperList key={path.join()} ids={between} byId={byId} collectionNames={collectionNames} preview={NEIGHBOUR_PREVIEW} onChoose={onChoose} />
            )}
          </section>
        )}

        {common.citers.length > 0 && (
          <section>
            <h4 className="dsc-mapcard__h">
              Cite {all} <span>{common.citers.length.toLocaleString()}</span>
            </h4>
            <PaperList key={`c-${n}`} ids={common.citers} byId={byId} collectionNames={collectionNames} preview={NEIGHBOUR_PREVIEW} onChoose={onChoose} />
          </section>
        )}

        {common.references.length > 0 && (
          <section>
            <h4 className="dsc-mapcard__h">
              Cited by {all} <span>{common.references.length.toLocaleString()}</span>
            </h4>
            <PaperList key={`r-${n}`} ids={common.references} byId={byId} collectionNames={collectionNames} preview={NEIGHBOUR_PREVIEW} onChoose={onChoose} />
          </section>
        )}

        {answer === "loading" && (
          <p className="dsc-mapcard__meta" role="status">
            <span className="spinner" style={{ width: 10, height: 10, borderWidth: 2 }} aria-hidden="true" />{" "}
            Checking the citing papers the map does not draw…
          </p>
        )}
        {answer === "error" && (
          <p className="dsc-mapcard__meta">
            Couldn't check beyond the map; there may be more.
          </p>
        )}
        {answer === "done" && offMap > 0 && (
          <section>
            <p className="dsc-mapcard__meta">
              {offMap === 1 ? "1 more paper shares" : `${offMap.toLocaleString()} more papers share`} citations
              with {all} but {offMap === 1 ? "is" : "are"} not drawn.
            </p>
            {onShowOffMap && (
              <button type="button" className="dsc-mapcard__btn dsc-mapcard__expand" onClick={onShowOffMap}>
                Show {offMap === 1 ? "it" : "them"} on the map
              </button>
            )}
          </section>
        )}
        {answer === "done" && total > COMMON_SENT && (
          <p className="dsc-mapcard__meta">
            {total.toLocaleString()} papers cite {all} in total; these are the most connected.
          </p>
        )}
        {nothing && answer !== "loading" && answer !== "error" && n <= MAX_COMMON && (
          <p className="dsc-mapcard__meta">
            Nothing {answer === "done" ? "known" : "on the map"} cites {all} of these, and they share no reference
            {answer === null ? " on the map" : ""}.
          </p>
        )}
      </div>
    </aside>
  );
}
