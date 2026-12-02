import {
  useCallback, useEffect, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState,
  type PointerEvent as ReactPointerEvent, type Ref,
} from "react";
import ForceGraph2D, { type ForceGraphMethods, type NodeObject } from "react-force-graph-2d";
import { getCollectionColor } from "../../lib/collectionColors";
import { collectionLabel } from "../../lib/discovery";
import { createDriftForce } from "../../lib/graphDrift";
import { hitRadii, type HitPoint } from "../../lib/graphHitArea";
import {
  collectionCentres,
  createTargetForce,
  yearAxis,
  yearTicks,
  type MapLayout,
} from "../../lib/graphLayout";
import {
  TIER_RADIUS_PX,
  buildAdjacency,
  isLit,
  linkKey,
  neighbourhood,
  nodeDetail,
  nodeTier,
  structureKey,
  yearOf,
  type GraphNode,
  type GraphView,
  type PaperGraphLink,
  type SizeBy,
} from "../../lib/paperGraph";

/**
 * The citation map beside the collection picker.
 *
 * The ledger on the left is a list of questions the reader can ask. This is
 * the one answer that cannot be a list: which of their papers the field is
 * actually building on, which collections overlap, and how much outside work
 * is pressing on each of them. Those are relationships, and a relationship
 * drawn as a table is a table of numbers nobody reads.
 *
 * What each mark means, and nothing on the canvas means anything else:
 *
 *   colour   — the collection, in the same accent its ledger row wears, so the
 *              two halves of the screen are one thing;
 *   grey     — outside the library, and citing it: what discovery recommends;
 *   hollow   — outside the library, and cited BY it: a reference several of
 *              the reader's papers lean on that they do not hold;
 *   size     — for an outside paper, how much of the library it touches, in
 *              three steps (see nodeTier). The reader's own papers are all one
 *              size: they are found by colour;
 *   ring     — the assistant's pick in the feed this map belongs to;
 *   position — nothing, by default. Papers that cite each other end up near
 *              each other and that is the only spatial claim made. The reader
 *              can ask for position to mean something (lib/graphLayout.ts):
 *              publication year along x, or a seat per collection.
 *
 * Size once encoded raw citation count, which photographed well and used
 * badly: it turned ordinary papers into specks, and a speck is a thing you
 * cannot point at. Three steps with a floor is what is left of that idea.
 *
 * A paper can be *selected*, which is the map's one piece of state worth the
 * name. Selecting lights the paper and everything one citation from it, draws
 * those citations with their direction, and greys the rest — the answer to
 * "what is this connected to", which a hairball cannot otherwise give. The
 * selection is owned by whoever renders the map, so a row in a table or a
 * result in a search box can make it too.
 *
 * Several papers can be selected at once — shift-click adds one, shift-drag
 * on empty canvas sweeps up everything in a rectangle. The map then stops
 * answering "what is this connected to" and leaves the question to whoever
 * holds the selection: it rings every selected paper, lights the set it is
 * handed, and draws as the subject whichever citations it is told matter
 * (the ones two papers share, the chain between them).
 *
 * The panel has no frame, no heading and no caption. It is not a widget parked
 * on the picker; it is the other half of the picker, and a card border down the
 * middle of the screen would be the page arguing with itself. What the colours
 * mean is answered by the ledger sitting beside it wearing the same ones, and
 * what any single dot is is answered by pointing at it — neither needs a legend
 * taking up room under the drawing.
 *
 * The layout is a live simulation rather than a precomputed picture: nodes can
 * be dragged and the rest of the graph follows, which is how a reader pulls a
 * cluster out of a hairball to see what is in it.
 *
 * It never fully stops, either. A settled force graph is indistinguishable from
 * a PNG, and nobody thinks to grab a PNG — so at rest the papers keep breathing
 * around the positions the physics gave them (see lib/graphDrift.ts). The
 * breathing holds still while the pointer is over the map, because by then it
 * has made its point and a moving dot is only harder to click; and it never
 * starts for a reader who has asked for reduced motion. The map
 * runs in two modes and swaps between them by swapping out the forces:
 *
 *   idle    — charge, links and centring are removed and a drift force put in
 *             their place. Nothing is left re-deriving an equilibrium that has
 *             already been reached, so a tick is one cheap pass over the nodes.
 *   grabbed — the moment the reader drags a paper the real forces come back, so
 *             its neighbours follow it the way they should. When that settles,
 *             the map re-anchors where it now stands and goes back to
 *             breathing, rather than snapping to its arrangement on load.
 */

/** What a surface holding the map can ask it to do. */
export interface PaperGraphHandle {
  /** Frame everything that is drawn. */
  fit: () => void;
  /** Bring one paper into view if it is not already. Pans, never zooms. */
  centerOn: (id: string) => void;
  /** Where a paper currently is on the canvas, in CSS pixels, if it is drawn. */
  screenOf: (id: string) => { x: number; y: number } | null;
  /** Put keyboard focus on the map. */
  focus: () => void;
}

interface Props {
  view: GraphView;
  loading: boolean;
  error: boolean;
  /** Every collection name, so accents match the ledger's and the library's. */
  collectionNames: string[];
  /**
   * The collection the reader is pointing at in the ledger, or null. Its
   * papers stay lit and everything else greys out.
   */
  highlight: string | null;
  onRetry: () => void;
  /**
   * Whether the wheel and a drag on empty canvas zoom and pan the map. The
   * public home page turns this off: there the wheel has to scroll the page.
   * Dragging a paper works either way.
   */
  panZoom?: boolean;
  /**
   * A paper on the map was clicked. Kept for surfaces with no selection of
   * their own; `onSelect` is the richer way to listen.
   */
  onNodeClick?: (node: GraphNode) => void;
  /** The selected paper's id, or null. Owned by the surface, not the map. */
  selectedId?: string | null;
  /**
   * Every selected paper, when there may be more than one. Takes the place of
   * `selectedId`. With exactly one it behaves as `selectedId` does; with more,
   * each is ringed and what is lit is left to `emphasis`.
   */
  selectedIds?: readonly string[];
  /**
   * A paper was clicked (select it) or the empty canvas was (clear it).
   * `additive` is true when shift was held: add this paper to the selection
   * rather than replace it.
   */
  onSelect?: (node: GraphNode | null, additive?: boolean) => void;
  /** Shift-drag on empty canvas ended with these papers inside the rectangle. */
  onLasso?: (ids: string[]) => void;
  /**
   * Citations to draw as the subject, by `linkKey`. For a selection of several
   * papers, where "the edges of the selected paper" no longer says which.
   */
  strongLinks?: ReadonlySet<string> | null;
  /** What a paper's size encodes. See `nodeTier`. */
  sizeBy?: SizeBy;
  /**
   * A set of papers to light, greying the rest — a search's matches, a
   * finding, the rows a filter left in a table. Null lights everything. A
   * selection takes precedence: its neighbourhood is the more specific ask.
   */
  emphasis?: ReadonlySet<string> | null;
  /**
   * Papers to leave undrawn without taking them out of the layout. Removing a
   * node restarts the physics and the whole map jumps; a paper the reader has
   * just hidden should vanish, not rearrange everything around the hole.
   */
  concealed?: ReadonlySet<string> | null;
  /** A paper being pointed at from outside the map — a hovered table row. */
  pointedId?: string | null;
  layout?: MapLayout;
  handleRef?: Ref<PaperGraphHandle>;
}

/**
 * How much wider than the node its pointer target is, in screen pixels.
 *
 * A small circle is an honest drawing and a poor target. The hit area is
 * painted separately from the node, so it can be generous without the map
 * looking it — where there is room: between close papers it shrinks so that
 * it never covers a neighbour (see lib/graphHitArea.ts). It also absorbs the
 * fact that the renderer rebuilds its hit map on an 800ms throttle: while the
 * graph is settling, a node can be a couple of pixels from where the map last
 * recorded it.
 */
const POINTER_PAD_PX = 5;
/** How long target sizes worked out for one hit-map pass stay good. A pass
 *  is synchronous and the passes are 800ms apart, so anything in between. */
const HIT_PASS_MS = 100;

/** The zoom at which the larger papers get their titles, and at which all do. */
const LABEL_ZOOM_SOME = 2.4;
const LABEL_ZOOM_ALL = 4.2;
/** Titles drawn at once on a small canvas. Past this they stop being labels
 *  and become texture; a bigger canvas has room for more (see labelBudget). */
const MAX_LABELS = 48;
/** Canvas area, in CSS pixels, each label beyond the minimum needs. */
const PX_PER_LABEL = 14_000;
const MAX_LABELS_CEILING = 140;

function labelBudget(width: number, height: number): number {
  return Math.min(MAX_LABELS_CEILING, Math.max(MAX_LABELS, Math.round((width * height) / PX_PER_LABEL)));
}
/** A lit set this small is labelled at any zoom: it is what was asked about. */
const LABEL_SET_LIMIT = 14;

/** A node this map draws, once the layout has given it coordinates. */
type MapNode = NodeObject<GraphNode>;
type MapLink = { source?: string | number | MapNode; target?: string | number | MapNode };

function endId(end: MapLink["source"]): string {
  return typeof end === "object" && end !== null ? String(end.id) : String(end ?? "");
}

function shortTitle(title: string, max = 34): string {
  const t = title.trim() || "Untitled paper";
  return t.length > max ? `${t.slice(0, max - 1).trimEnd()}…` : t;
}

const TRANSPARENT = "rgba(0,0,0,0)";
const PARKED_FORCES = ["charge", "link", "center", "layout", "layoutY"];

export default function PaperGraphCanvas({
  view, loading, error, collectionNames, highlight, onRetry, panZoom = true, onNodeClick,
  selectedId = null, selectedIds, onSelect, onLasso, strongLinks = null, sizeBy = "reach",
  emphasis = null, concealed = null, pointedId = null,
  layout = "organic", handleRef,
}: Props) {
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const graphRef = useRef<ForceGraphMethods<MapNode, PaperGraphLink> | undefined>(undefined);

  const [size, setSize] = useState({ width: 0, height: 0 });
  const [hovered, setHovered] = useState<MapNode | null>(null);
  const [pointer, setPointer] = useState({ x: 0, y: 0 });

  // The palette is read from the stylesheet, so it has to be re-read when the
  // theme flips — a canvas keeps whatever colours it was last painted with.
  const [isDark, setIsDark] = useState(
    () => document.documentElement.classList.contains("theme-dark")
  );
  useEffect(() => {
    const observer = new MutationObserver(() => {
      setIsDark(document.documentElement.classList.contains("theme-dark"));
    });
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
    return () => observer.disconnect();
  }, []);

  // The canvas needs pixel dimensions; the column that holds it is fluid.
  useEffect(() => {
    const el = wrapRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const measure = () => setSize({ width: el.clientWidth, height: el.clientHeight });
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  /**
   * Stop animating when the map is not on screen.
   *
   * The idle drift below runs forever by design, and on the stacked layout the
   * map sits under the ledger where a reader on a phone may never scroll to it.
   * Breathing quietly through someone's battery, off-screen, is not charm.
   */
  useEffect(() => {
    const el = wrapRef.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver(([entry]) => {
      const g = graphRef.current;
      if (!g) return;
      if (entry.isIntersecting) g.resumeAnimation();
      else g.pauseAnimation();
    }, { threshold: 0 });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  /**
   * Whether the idle drift is held still: the pointer is over the map, or the
   * reader has asked the system for less motion. Read by the drift force every
   * tick, so it is a ref — nothing needs to re-render when it flips.
   */
  const still = useRef(false);
  const reducedMotion = useRef(false);
  const overMap = useRef(false);
  useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const query = window.matchMedia("(prefers-reduced-motion: reduce)");
    const apply = () => {
      reducedMotion.current = query.matches;
      still.current = reducedMotion.current || overMap.current;
    };
    apply();
    query.addEventListener("change", apply);
    return () => query.removeEventListener("change", apply);
  }, []);
  const setOverMap = useCallback((over: boolean) => {
    overMap.current = over;
    still.current = reducedMotion.current || over;
  }, []);

  /**
   * One colour per collection, plus the greys.
   *
   * Resolved once per theme rather than per node per frame: `getCollectionColor`
   * reads computed styles off the document for the unfiled bucket, and doing
   * that sixty times a second for every node on screen is how a canvas starts
   * dropping frames. The ground, the ink and the pick accent are read off the
   * map's own element, because discovery re-scopes those tokens for itself.
   */
  const measured = size.width > 0;
  const palette = useMemo(() => {
    const byCollection = new Map<string, string>();
    for (const name of collectionNames) {
      byCollection.set(name, getCollectionColor(name, collectionNames).solid);
    }
    const css = wrapRef.current ? getComputedStyle(wrapRef.current) : null;
    const token = (name: string, fallback: string) => css?.getPropertyValue(name).trim() || fallback;
    return {
      byCollection,
      // The outside cloud, and anything greyed out by a hover. Alpha rather
      // than a flat grey so density still reads: where the cloud is thick it
      // looks thick.
      outside: isDark ? "rgba(148,163,184,0.62)" : "rgba(100,116,139,0.60)",
      dimmed: isDark ? "rgba(148,163,184,0.16)" : "rgba(100,116,139,0.15)",
      // Edges are the ground the papers sit on, not the subject. They have to
      // be readable as structure and never compete with a node for attention.
      link: isDark ? "rgba(148,163,184,0.15)" : "rgba(100,116,139,0.16)",
      linkDimmed: isDark ? "rgba(148,163,184,0.05)" : "rgba(100,116,139,0.05)",
      // The edges of the paper being asked about: the one place a line is the
      // subject.
      linkStrong: isDark ? "rgba(226,232,240,0.62)" : "rgba(30,41,59,0.55)",
      ring: isDark ? "#f8fafc" : "#0f172a",
      bg: token("--bg", isDark ? "#1a1817" : "#ffffff"),
      text: token("--text", isDark ? "#f8fafc" : "#0f172a"),
      textDim: token("--text-tertiary", isDark ? "#a89f96" : "#6b6560"),
      pick: token("--accent", "#f59e0b"),
      font: token("--font-body", "system-ui, sans-serif"),
    };
    // `measured` stands in for "the element exists": the tokens cannot be
    // read before the first measure, and that is the render that sets it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [collectionNames, isDark, measured]);

  const colorOf = useCallback((node: GraphNode): string => {
    if (!node.in_library) return palette.outside;
    return palette.byCollection.get(node.collection)
      ?? getCollectionColor(node.collection, collectionNames).solid;
  }, [palette, collectionNames]);

  /**
   * The data the simulation owns.
   *
   * It is cloned, because the renderer mutates what it is given — it writes
   * positions and velocities onto the nodes and swaps each link's endpoint ids
   * for the node objects themselves — and handing it the hook's own arrays
   * would corrupt them.
   *
   * And it is memoised on the map's *shape*, not on the view: handing the
   * renderer a new array restarts the layout from scratch, and a view is
   * rebuilt for reasons that change no shape at all — a ranking arriving and
   * marking some papers as picks, say. What a node currently looks like is
   * read from `live` at paint time instead, so paint can change freely while
   * the physics is left alone.
   */
  const shape = useMemo(() => structureKey(view), [view]);
  /**
   * The data last handed to the renderer, and whether the current one took
   * its positions from it.
   *
   * A map that gains papers — one paper's remaining citers, a feed's next
   * page — is the same map with more on it, and it has to look that way. So
   * every paper that was already placed keeps its place, and each newcomer
   * starts beside something it is linked to rather than in the default spiral
   * at the origin, from where it would be flung across the whole drawing.
   */
  const lastData = useRef<{ nodes: MapNode[] } | null>(null);
  const carried = useRef(false);
  const graphData = useMemo(() => {
    const before = new Map<string, { x: number; y: number }>();
    for (const n of lastData.current?.nodes ?? []) {
      if (n.x != null && n.y != null) before.set(String(n.id), { x: n.x, y: n.y });
    }
    const nodes: MapNode[] = view.nodes.map((n) => {
      const at = before.get(n.id);
      return at ? { ...n, x: at.x, y: at.y } : { ...n };
    });
    if (before.size > 0) {
      const beside = new Map<string, { x: number; y: number }>();
      for (const l of view.links) {
        const s = before.get(l.source);
        const t = before.get(l.target);
        if (s && !t) beside.set(l.target, s);
        if (t && !s) beside.set(l.source, t);
      }
      nodes.forEach((n, i) => {
        const at = n.x == null ? beside.get(String(n.id)) : undefined;
        if (!at) return;
        // The golden angle: successive newcomers round the same paper fan out
        // instead of stacking on one spot.
        const a = i * 2.39996;
        n.x = at.x + Math.cos(a) * 28;
        n.y = at.y + Math.sin(a) * 28;
      });
    }
    carried.current = nodes.some((n) => before.has(String(n.id)));
    const data = { nodes, links: view.links.map((l) => ({ ...l })) };
    lastData.current = data;
    return data;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shape]);
  const live = useMemo(() => new Map(view.nodes.map((n) => [n.id, n])), [view]);
  const adjacency = useMemo(() => buildAdjacency(view), [view]);

  /** Every selected paper. One is the ordinary case; several is a selection. */
  const selection = useMemo(
    () => new Set(selectedIds ?? (selectedId ? [selectedId] : [])),
    [selectedIds, selectedId]
  );
  /** The selected paper, when there is exactly one. */
  const single = selection.size === 1 ? [...selection][0] : null;

  /** The one selected paper and its neighbours, or null. */
  const focus = useMemo(
    () => (single && live.has(single) ? neighbourhood(adjacency, single) : null),
    [single, live, adjacency]
  );

  /** Whether the canvas exists yet: the forces cannot be reached before it does. */
  const drawn = !loading && !error && view.nodes.length > 0 && size.width > 0;

  /**
   * The organic arrangement's one layout force: a gentle pull to the middle
   * for papers with no citation drawn to or from them. Nothing else holds
   * those — the charge only pushes — so they were driven to the edges, and
   * framing the map around them left the connected papers, the part worth
   * reading, as a speck in the middle of an empty canvas.
   */
  /** The arrangement whose force is currently laid over the physics. */
  const appliedLayout = useRef<MapLayout>("organic");
  const isolatedPull = useCallback(() => {
    const linked = new Set<string>();
    const idOf = (end: unknown) => String(typeof end === "object" && end !== null ? (end as { id: unknown }).id : end);
    for (const l of graphData.links) {
      linked.add(idOf(l.source));
      linked.add(idOf(l.target));
    }
    return createTargetForce<MapNode>((n) => (linked.has(String(n.id)) ? null : { x: 0, y: 0 }), 0.08);
  }, [graphData]);

  // Spread the graph out. The defaults are tuned for small graphs and leave a
  // library of a few hundred papers as one unreadable knot.
  useEffect(() => {
    const g = graphRef.current;
    if (!g) return;
    const charge = g.d3Force("charge");
    if (charge) charge.strength(-38);
    const link = g.d3Force("link");
    if (link && typeof link.distance === "function") link.distance(26);
    if (appliedLayout.current === "organic") g.d3Force("layout", isolatedPull() as never);
  }, [graphData, drawn, isolatedPull]);

  const litOf = useCallback((node: GraphNode): boolean => {
    if (focus) return focus.has(node.id);
    if (emphasis) return emphasis.has(node.id);
    return isLit(node, highlight);
  }, [focus, emphasis, highlight]);

  const hoveredId = hovered ? String(hovered.id) : null;

  /**
   * Paint one node.
   *
   * This closure's *identity* is what tells the renderer to repaint, so it
   * deliberately depends on the hover state rather than reading it from a ref.
   * The alternative — a stable painter reading refs, with the renderer told
   * never to pause — repainted several thousand nodes sixty times a second
   * forever, for a picture that changes when the reader moves and at no other
   * time. Hover state changes at most once per node the pointer crosses, so
   * this costs a repaint exactly when there is something new to see.
   */
  const paintNode = useCallback((sim: MapNode, ctx: CanvasRenderingContext2D, scale: number) => {
    const node = live.get(String(sim.id)) ?? sim;
    if (concealed?.has(node.id)) return;
    const lit = litOf(node);
    const x = sim.x ?? 0;
    const y = sim.y ?? 0;
    const r = TIER_RADIUS_PX[nodeTier(node, sizeBy)] / scale;
    const color = lit ? colorOf(node) : palette.dimmed;

    ctx.beginPath();
    ctx.arc(x, y, r, 0, 2 * Math.PI);
    if (node.kind === "foundation") {
      // Hollow: the ground shows through, with the outline in the grey a
      // citer is filled with. Same family, visibly not the same thing.
      ctx.fillStyle = palette.bg;
      ctx.fill();
      ctx.strokeStyle = color;
      ctx.lineWidth = 1.6 / scale;
      ctx.stroke();
    } else {
      ctx.fillStyle = color;
      ctx.fill();
    }

    // The assistant's pick: a ring standing off the dot, in the accent the
    // table's "Top pick" badge wears.
    if (node.pick && lit) {
      ctx.beginPath();
      ctx.arc(x, y, r + 2.5 / scale, 0, 2 * Math.PI);
      ctx.strokeStyle = palette.pick;
      ctx.lineWidth = 1.5 / scale;
      ctx.stroke();
    }

    // Selected, pointed at here, or pointed at from the table: a ring rather
    // than a colour change, so the one thing colour means — which collection
    // this is — stays true while the paper is being inspected.
    const selected = selection.has(node.id);
    if (selected || node.id === hoveredId || node.id === pointedId) {
      ctx.beginPath();
      ctx.arc(x, y, r + (selected ? 4.5 : 2) / scale, 0, 2 * Math.PI);
      ctx.strokeStyle = palette.ring;
      ctx.lineWidth = (selected ? 2 : 1.5) / scale;
      ctx.stroke();
    }
  }, [live, concealed, litOf, colorOf, palette, selection, hoveredId, pointedId, sizeBy]);

  /**
   * Paint one paper's pointer target into the renderer's hit map.
   *
   * The targets are sized together (see lib/graphHitArea.ts), so that one
   * paper's padding never covers a neighbouring dot. The renderer repaints
   * the hit map in one synchronous pass over every node, so the sizes are
   * worked out on the first node of a pass and reused for the rest of it.
   */
  const paintPointerArea = useMemo(() => {
    let radii = new Map<string, number>();
    let at = -Infinity;
    let atScale = 0;
    return (sim: MapNode, color: string, ctx: CanvasRenderingContext2D, scale: number) => {
      const node = live.get(String(sim.id)) ?? sim;
      if (concealed?.has(node.id)) return;
      const now = performance.now();
      if (now - at > HIT_PASS_MS || scale !== atScale) {
        const points: HitPoint[] = [];
        for (const n of graphData.nodes as MapNode[]) {
          const id = String(n.id);
          if (concealed?.has(id) || n.x == null || n.y == null) continue;
          points.push({ id, x: n.x, y: n.y, r: TIER_RADIUS_PX[nodeTier(live.get(id) ?? n, sizeBy)] });
        }
        radii = hitRadii(points, POINTER_PAD_PX, scale);
        at = now;
        atScale = scale;
      }
      const r = radii.get(node.id) ?? (TIER_RADIUS_PX[nodeTier(node, sizeBy)] + POINTER_PAD_PX) / scale;
      ctx.fillStyle = color;
      ctx.beginPath();
      ctx.arc(sim.x ?? 0, sim.y ?? 0, r, 0, 2 * Math.PI);
      ctx.fill();
    };
  }, [live, concealed, sizeBy, graphData]);

  /**
   * Keep the links out of the hit map entirely.
   *
   * This is not an optimisation, it is the fix for a real bug: the renderer
   * paints every link into its pointer map at `linkWidth + linkHoverPrecision`
   * — several times the width of the visible line — and a pointer landing on
   * one of those invisible bands resolves to the link, which reports *no* node
   * under the cursor. On a graph where thousands of edges converge on the
   * papers worth pointing at, that made the best-connected nodes the hardest
   * to hover: the map looked like it was ignoring clicks on exactly the papers
   * the reader wanted. Painting nothing here leaves the hit map to the nodes.
   */
  const paintLinkPointerArea = useCallback(() => {}, []);

  /**
   * Whose citations are drawn as the subject rather than as ground.
   *
   * The selection if there is one; otherwise whatever is being pointed at,
   * here or from the table. A hover only strengthens its own edges — it does
   * not grey the others, or sweeping the pointer across the map would make
   * the whole picture flash.
   */
  const edgeFocus = single ?? hoveredId ?? pointedId;
  const quiet = focus !== null || emphasis !== null || highlight !== null;

  const isFocusEdge = useCallback((link: MapLink): boolean => {
    const source = endId(link.source);
    const target = endId(link.target);
    if (strongLinks?.has(linkKey(source, target))) return true;
    if (!edgeFocus) return false;
    return source === edgeFocus || target === edgeFocus;
  }, [edgeFocus, strongLinks]);

  const linkColor = useCallback((link: MapLink) => {
    if (concealed && (concealed.has(endId(link.source)) || concealed.has(endId(link.target)))) return TRANSPARENT;
    if (isFocusEdge(link)) return palette.linkStrong;
    return quiet ? palette.linkDimmed : palette.link;
  }, [concealed, isFocusEdge, quiet, palette]);

  // The renderer divides a link's width by the zoom itself, so these are
  // screen pixels: an edge is the same hairline at every zoom, and the edges
  // of the paper being asked about are visibly, but not loudly, heavier.
  const [scale, setScale] = useState(1);
  const scaleRef = useRef(1);
  const linkWidth = useCallback(
    (link: MapLink) => (isFocusEdge(link) ? 1.6 : 1),
    [isFocusEdge]
  );

  // Direction is drawn only for the selected paper's own citations. An arrow
  // on every edge is several thousand arrowheads saying nothing; on a dozen
  // it is the difference between "builds on" and "is built on".
  const arrowLength = useCallback((link: MapLink) => {
    const source = endId(link.source);
    const target = endId(link.target);
    const subject = strongLinks?.has(linkKey(source, target))
      || (single !== null && (source === single || target === single));
    if (!subject) return 0;
    if (concealed && (concealed.has(source) || concealed.has(target))) return 0;
    return 6 / scale;
  }, [single, strongLinks, concealed, scale]);

  // ── Position that means something ────────────────────────────────

  const axis = useMemo(() => {
    if (layout !== "timeline") return null;
    const years: number[] = [];
    for (const n of view.nodes) {
      const y = yearOf(n);
      if (y !== null) years.push(y);
    }
    return yearAxis(years);
    // The years are part of the shape for this purpose: a node's year does
    // not change without the payload changing.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [layout, shape]);

  /** Whether the view has been framed yet, and whether the map is breathing. */
  const framed = useRef(false);
  const drifting = useRef(false);
  /** The real layout forces, parked while the map is idle. */
  const physics = useRef<Record<string, unknown> | null>(null);

  /** Park the layout forces and let the drift take over. */
  const startDrifting = useCallback(() => {
    const g = graphRef.current;
    if (!g || drifting.current) return;
    if (!physics.current) {
      const parked: Record<string, unknown> = {};
      for (const name of PARKED_FORCES) parked[name] = g.d3Force(name);
      physics.current = parked;
    }
    for (const name of PARKED_FORCES) g.d3Force(name, null);
    g.d3Force("drift", createDriftForce({ paused: () => still.current }));
    drifting.current = true;
  }, []);

  /** Give the real physics back, so a dragged paper takes its neighbours. */
  const stopDrifting = useCallback(() => {
    const g = graphRef.current;
    if (!g || !drifting.current) return;
    g.d3Force("drift", null);
    for (const [name, force] of Object.entries(physics.current ?? {})) {
      if (force) g.d3Force(name, force as never);
    }
    drifting.current = false;
  }, []);

  /**
   * New data is about to reach the renderer: give it the real physics first.
   *
   * The renderer binds a new set of links to whatever link force the
   * simulation holds at that moment. While the map is idling that is none —
   * the forces are parked — so data arriving then used to be laid out by
   * nothing at all, its links never resolved to the papers they join. A layout
   * effect runs before the renderer's own (deferred) update, which makes this
   * the one place the forces can be put back in time.
   *
   * The framing survives if the papers kept their places; a map drawn from
   * scratch is framed again.
   */
  useLayoutEffect(() => {
    stopDrifting();
    physics.current = null;
    if (!carried.current) framed.current = false;
  }, [graphData, stopDrifting]);

  /**
   * Lay the arrangement's force over the physics, or take it away.
   *
   * Changing arrangement is the one time after load the map is allowed to
   * re-frame itself: every paper is about to move, so the old framing is of
   * a picture that no longer exists.
   */
  useEffect(() => {
    const g = graphRef.current;
    if (!g || !drawn) return;
    if (layout === "organic" && appliedLayout.current === "organic") return;
    const rearranged = appliedLayout.current !== layout;
    appliedLayout.current = layout;

    stopDrifting();
    physics.current = null;

    let force: ReturnType<typeof createTargetForce<MapNode>> | null = null;
    let forceY: ReturnType<typeof createTargetForce<MapNode>> | null = null;
    if (layout === "timeline" && axis) {
      force = createTargetForce<MapNode>((n) => {
        const y = yearOf(n);
        return y === null ? null : { x: axis.x(y) };
      }, 0.7);
      // Left alone, the charge spreads a timeline as tall as it is long.
      forceY = createTargetForce<MapNode>(() => ({ y: 0 }), 0.045);
    } else if (layout === "collections") {
      const counts = new Map<string, number>();
      for (const n of graphData.nodes) {
        if (n.in_library) counts.set(n.collection, (counts.get(n.collection) ?? 0) + 1);
      }
      const names = [...new Set([...collectionNames, ...counts.keys()])];
      const centres = collectionCentres(names, counts);
      force = createTargetForce<MapNode>((n) => (n.in_library ? centres.get(n.collection) ?? null : null), 0.32);
    } else {
      force = isolatedPull();
    }
    g.d3Force("layout", force as never);
    g.d3Force("layoutY", forceY as never);
    // Re-running because papers were added is not a new arrangement, and the
    // reader's framing of the old one still holds.
    if (rearranged || !carried.current) framed.current = false;
    g.d3ReheatSimulation();
  }, [layout, axis, drawn, graphData, collectionNames, stopDrifting, isolatedPull]);

  /**
   * The layout has run down.
   *
   * Three things happen here and only the first happens once per arrangement.
   * The view is framed on the first settle — never again, because a second fit
   * in the middle of a drag would snatch the view out from under the gesture
   * it was being used for. The map then enters (or re-enters) its idle drift,
   * taking the arrangement it has now as the thing to breathe around. And the
   * engine is re-heated, because a stopped engine is a stopped canvas: this is
   * what keeps the drift running, one cooldown's worth at a time.
   */
  const fit = useCallback((ms = 400) => {
    graphRef.current?.zoomToFit(ms, Math.min(48, size.height * 0.1), (n) => !concealed?.has(String(n.id)));
  }, [concealed, size.height]);

  const onEngineStop = useCallback(() => {
    const g = graphRef.current;
    if (!g) return;
    if (!framed.current) {
      framed.current = true;
      fit();
    }
    startDrifting();
    g.d3ReheatSimulation();
  }, [startDrifting, fit]);

  // A drag is the reader asking for the real thing, so they get it: the layout
  // forces come back before the first frame of the gesture is drawn.
  const onNodeDrag = useCallback(() => { stopDrifting(); }, [stopDrifting]);

  useImperativeHandle(handleRef, () => ({
    fit: () => fit(),
    centerOn: (id: string) => {
      const g = graphRef.current;
      const node = (graphData.nodes as MapNode[]).find((n) => n.id === id);
      if (!g || !node || node.x == null || node.y == null) return;
      // A paper already in plain view is left where it is: it has just been
      // ringed and labelled, and moving the whole map to put it dead centre
      // would cost the reader their bearings to tell them nothing. The right
      // margin is where the selected paper's card sits. The zoom is never
      // touched — it is the reader's, and the ring finds the paper at any.
      const at = g.graph2ScreenCoords(node.x, node.y);
      const inView = at.x > 32 && at.x < size.width - Math.min(340, size.width * 0.45)
        && at.y > 24 && at.y < size.height - 24;
      if (!inView) g.centerAt(node.x, node.y, 500);
    },
    screenOf: (id: string) => {
      const g = graphRef.current;
      const node = (graphData.nodes as MapNode[]).find((n) => n.id === id);
      if (!g || !node || node.x == null || node.y == null) return null;
      return g.graph2ScreenCoords(node.x, node.y);
    },
    focus: () => wrapRef.current?.focus({ preventScroll: true }),
  }), [fit, graphData, size.width, size.height]);

  // ── Drawn under and over the papers ──────────────────────────────

  /** The timeline's gridlines, drawn first so the papers sit on them. */
  const paintUnder = useCallback((ctx: CanvasRenderingContext2D, k: number) => {
    const g = graphRef.current;
    if (!axis || !g) return;
    const top = g.screen2GraphCoords(0, 0).y;
    const bottom = g.screen2GraphCoords(0, size.height).y;
    ctx.save();
    ctx.strokeStyle = palette.link;
    ctx.lineWidth = 1 / k;
    ctx.fillStyle = palette.textDim;
    ctx.font = `${10.5 / k}px ${palette.font}`;
    ctx.textAlign = "center";
    ctx.textBaseline = "top";
    for (const year of yearTicks(axis)) {
      const x = axis.x(year);
      ctx.beginPath();
      ctx.moveTo(x, top);
      ctx.lineTo(x, bottom);
      ctx.stroke();
      // Along the top: the bottom edge is where the pane's hint line sits.
      ctx.fillText(String(year), x, top + 6 / k);
    }
    ctx.restore();
  }, [axis, palette, size.height]);

  /**
   * Titles, drawn last so no dot covers one.
   *
   * A label is earned, not default: the selected paper and its neighbours,
   * a lit set small enough to be a question's answer, and — once the reader
   * has zoomed in far enough that there is room — the larger papers, then all
   * of them. Labels are placed greedily in priority order and one that would
   * land on another is dropped, because two overlapping titles are zero
   * readable titles.
   */
  const paintOver = useCallback((ctx: CanvasRenderingContext2D, k: number) => {
    const g = graphRef.current;
    if (!g) return;
    const litSet = focus ?? emphasis;
    const setIsSmall = !!litSet && litSet.size <= LABEL_SET_LIMIT;
    if (!setIsSmall && selection.size === 0 && !pointedId && k < LABEL_ZOOM_SOME) return;

    const min = g.screen2GraphCoords(0, 0);
    const max = g.screen2GraphCoords(size.width, size.height);
    const wanted: { sim: MapNode; node: GraphNode; rank: number }[] = [];
    for (const sim of graphData.nodes as MapNode[]) {
      const x = sim.x ?? 0;
      const y = sim.y ?? 0;
      if (x < min.x || x > max.x || y < min.y || y > max.y) continue;
      const node = live.get(String(sim.id)) ?? sim;
      if (concealed?.has(node.id)) continue;
      const tier = nodeTier(node, sizeBy);
      let rank = -1;
      if (selection.has(node.id)) rank = 100;
      else if (node.id === pointedId) rank = 90;
      else if (setIsSmall && litSet!.has(node.id)) rank = 50 + tier;
      else if (!litOf(node)) rank = -1;
      else if (k >= LABEL_ZOOM_ALL) rank = 10 + tier;
      else if (k >= LABEL_ZOOM_SOME && (tier === 2 || node.in_library || node.pick)) rank = 10 + tier;
      if (rank >= 0) wanted.push({ sim, node, rank });
    }
    if (wanted.length === 0) return;
    wanted.sort((a, b) => b.rank - a.rank);

    ctx.save();
    const px = 11 / k;
    ctx.font = `500 ${px}px ${palette.font}`;
    ctx.textBaseline = "middle";
    ctx.textAlign = "left";
    ctx.lineJoin = "round";
    ctx.lineWidth = 3 / k;
    ctx.strokeStyle = palette.bg;
    const placed: { x: number; y: number; w: number }[] = [];
    const budget = labelBudget(size.width, size.height);
    for (const { sim, node, rank } of wanted) {
      if (placed.length >= budget) break;
      const text = shortTitle(node.title);
      const w = ctx.measureText(text).width;
      // Clear of the dot, and of the selection ring when it has one.
      const x = (sim.x ?? 0) + (TIER_RADIUS_PX[nodeTier(node, sizeBy)] + (selection.has(node.id) ? 9 : 5)) / k;
      const y = sim.y ?? 0;
      if (placed.some((p) => Math.abs(p.y - y) < px * 1.25 && x < p.x + p.w && p.x < x + w)) continue;
      placed.push({ x, y, w });
      ctx.strokeText(text, x, y);
      ctx.fillStyle = rank >= 90 || node.in_library ? palette.text : palette.textDim;
      ctx.fillText(text, x, y);
    }
    ctx.restore();
  }, [focus, emphasis, selection, pointedId, graphData, live, concealed, litOf, palette, size.width, size.height, sizeBy]);

  const clickNode = useCallback((sim: MapNode, event?: MouseEvent) => {
    const node = live.get(String(sim.id)) ?? sim;
    onSelect?.(node, !!event?.shiftKey);
    onNodeClick?.(node);
  }, [live, onSelect, onNodeClick]);

  // ── Sweeping up several papers ───────────────────────────────────

  /**
   * The rectangle being dragged out, in CSS pixels from the canvas corner.
   *
   * Shift-drag on empty canvas is taken from the renderer before it sees the
   * press: left alone it would pan the map, which is what a drag on empty
   * canvas means everywhere else. Shift over a *paper* is let through — that
   * is a shift-click, and the renderer is the one that knows which paper.
   */
  const [lasso, setLasso] = useState<{ x0: number; y0: number; x1: number; y1: number } | null>(null);
  const lassoing = useRef(false);
  const hoveredRef = useRef<MapNode | null>(null);
  hoveredRef.current = hovered;

  const startLasso = (e: ReactPointerEvent<HTMLDivElement>) => {
    wrapRef.current?.focus({ preventScroll: true });
    if (!onLasso || !drawn || !e.shiftKey || e.button !== 0 || hoveredRef.current) return;
    const box = wrapRef.current?.getBoundingClientRect();
    if (!box) return;
    e.stopPropagation();
    lassoing.current = true;
    const x0 = e.clientX - box.left;
    const y0 = e.clientY - box.top;
    setLasso({ x0, y0, x1: x0, y1: y0 });

    const move = (ev: PointerEvent) => {
      setLasso({ x0, y0, x1: ev.clientX - box.left, y1: ev.clientY - box.top });
    };
    const up = (ev: PointerEvent) => {
      window.removeEventListener("pointermove", move, true);
      window.removeEventListener("pointerup", up, true);
      window.removeEventListener("pointercancel", up, true);
      lassoing.current = false;
      setLasso(null);
      const x1 = ev.clientX - box.left;
      const y1 = ev.clientY - box.top;
      // A press that went nowhere is not a rectangle.
      if (ev.type !== "pointerup" || (Math.abs(x1 - x0) < 4 && Math.abs(y1 - y0) < 4)) return;
      const g = graphRef.current;
      if (!g) return;
      const [left, right] = x0 < x1 ? [x0, x1] : [x1, x0];
      const [top, bottom] = y0 < y1 ? [y0, y1] : [y1, y0];
      const ids: string[] = [];
      for (const n of graphData.nodes as MapNode[]) {
        if (n.x == null || n.y == null || concealed?.has(String(n.id))) continue;
        const at = g.graph2ScreenCoords(n.x, n.y);
        if (at.x >= left && at.x <= right && at.y >= top && at.y <= bottom) ids.push(String(n.id));
      }
      onLasso(ids);
    };
    window.addEventListener("pointermove", move, true);
    window.addEventListener("pointerup", up, true);
    window.addEventListener("pointercancel", up, true);
  };

  const empty = !loading && !error && view.nodes.length === 0;
  // The card beside the map already says what the selected paper is.
  const tip = hovered && hoveredId !== single && !lasso ? live.get(String(hovered.id)) ?? hovered : null;

  return (
    <section className="paper-map" aria-label="Citation map">
      <div className="paper-map__canvas" ref={wrapRef}
        // Focusable so the keys that walk the map have somewhere to land; the
        // surface holding the map is what listens for them.
        tabIndex={onSelect ? 0 : undefined}
        aria-label={onSelect ? "Citation map canvas" : undefined}
        onPointerDownCapture={startLasso}
        // The renderer pans on mousedown, which follows the pointerdown
        // already taken above.
        onMouseDownCapture={(e) => { if (lassoing.current) e.stopPropagation(); }}
        onMouseMove={(e) => {
          const box = wrapRef.current?.getBoundingClientRect();
          if (box) setPointer({ x: e.clientX - box.left, y: e.clientY - box.top });
        }}
        onMouseEnter={() => setOverMap(true)}
        onMouseLeave={() => setOverMap(false)}
      >
        {loading && (
          <p className="paper-map__note" role="status">
            <span className="spinner" style={{ width: 11, height: 11, borderWidth: 2 }} aria-hidden="true" />
            Drawing your citation map…
          </p>
        )}

        {error && (
          <p className="paper-map__note">
            Couldn't draw the citation map.{" "}
            <button type="button" className="discover-import-retry" onClick={onRetry}>Try again</button>
          </p>
        )}

        {empty && (
          <p className="paper-map__note">
            Nothing to draw yet. The map fills in as your papers gain citation data.
          </p>
        )}

        {drawn && (
          <ForceGraph2D<GraphNode, PaperGraphLink>
            ref={graphRef}
            graphData={graphData}
            width={size.width}
            height={size.height}
            backgroundColor={TRANSPARENT}
            nodeRelSize={TIER_RADIUS_PX[1]}
            // The title is shown in the panel's own tooltip, which is themed
            // with the rest of the app; the renderer's built-in one would be a
            // second, differently-styled tooltip saying the same thing.
            nodeLabel={() => ""}
            nodeCanvasObject={paintNode}
            nodePointerAreaPaint={paintPointerArea}
            linkPointerAreaPaint={paintLinkPointerArea}
            linkColor={linkColor}
            linkWidth={linkWidth}
            linkDirectionalArrowLength={arrowLength}
            linkDirectionalArrowRelPos={0.55}
            onRenderFramePre={paintUnder}
            onRenderFramePost={paintOver}
            onNodeHover={setHovered}
            onNodeClick={clickNode}
            onBackgroundClick={onSelect ? () => onSelect(null, false) : undefined}
            onNodeDrag={onNodeDrag}
            // Deferred: the renderer reports a zoom from inside its own render
            // when the pane is resized, and state set there is state set
            // during another component's render.
            onZoom={(t) => { scaleRef.current = t.k; queueMicrotask(() => setScale(t.k)); }}
            cooldownTicks={220}
            onEngineStop={onEngineStop}
            minZoom={0.05}
            maxZoom={12}
            enableZoomInteraction={panZoom}
            enablePanInteraction={panZoom}
          />
        )}

        {lasso && (
          <div
            className="paper-map__lasso"
            aria-hidden="true"
            style={{
              left: Math.min(lasso.x0, lasso.x1),
              top: Math.min(lasso.y0, lasso.y1),
              width: Math.abs(lasso.x1 - lasso.x0),
              height: Math.abs(lasso.y1 - lasso.y0),
            }}
          />
        )}

        {tip && (
          <div
            className="paper-map__tip"
            style={{ left: pointer.x, top: pointer.y }}
            role="tooltip"
          >
            <span className="paper-map__tip-title">{tip.title || "Untitled paper"}</span>
            <span className="paper-map__tip-meta">{nodeDetail(tip, collectionLabel)}</span>
          </div>
        )}
      </div>
    </section>
  );
}
