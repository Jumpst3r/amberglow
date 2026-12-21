/**
 * The citation map: types and the pure arithmetic behind how it is drawn.
 *
 * The map stands behind the collection picker and shows the reader's library
 * and where outside papers touch it. A collection's row and its papers share
 * an accent colour, so pointing at a row finds its papers among the dots.
 *
 * Everything here is pure so the parts that are easy to get subtly wrong (a
 * node's size, how many citers went undrawn, what a hover dims) are
 * unit-tested.
 */

/** One paper on the map, as the server sends it. */
export interface PaperGraphNode {
  id: string;
  title: string;
  /** The user's own paper (coloured by collection) or an outside citer (grey). */
  in_library: boolean;
  /** The collection it is filed under; "" is the unfiled bucket, a real one. */
  collection: string;
  /** Every collection a library paper is filed under (`collection` is the
   *  first, which colours it). Absent on outside papers and older payloads. */
  collections?: string[];
  year?: string;
  authors?: string;
  doi?: string;
  /**
   * How many papers are known to cite this one. For a library paper this is
   * the uncapped total, which is why it can exceed the edges actually drawn.
   */
  cited_by: number;
  /**
   * For an outside paper: how many library papers it cites, before the cap
   * trimmed its edges. Absent on library papers and on older payloads, where
   * the drawn edges are the best count there is.
   */
  reach?: number;
  /**
   * The assistant singled this paper out in the feed it came from. Only a
   * collection's own map knows this; the library-wide one has no ranking.
   */
  pick?: boolean;
  venue?: string;
  /**
   * Peer-reviewed venue, or preprint server. Absent when neither is known,
   * which is most outside papers until they have been looked up. "Unknown"
   * is a third answer here, never a default for either of the other two.
   */
  status?: PaperStatus;
  /**
   * The paper's own global citation count (for a library paper, the count its
   * library pane shows). Absent when it has never been looked up; a looked-up
   * zero is sent as 0.
   */
  citations?: number;
}

export type PaperStatus = "published" | "preprint";

/** One citation. `source` cites `target`. */
export interface PaperGraphLink {
  source: string;
  target: string;
}

export interface PaperGraphResponse {
  nodes: PaperGraphNode[];
  links: PaperGraphLink[];
  /** The per-paper citer limit the response was built under. */
  citer_cap: number;
  /** On the on-demand routes: how many papers answered before the cut. */
  total?: number;
}

export const emptyPaperGraph: PaperGraphResponse = { nodes: [], links: [], citer_cap: 0 };

/**
 * A node with the numbers the drawing and its hover need on top of what the
 * server sent.
 */
export interface GraphNode extends PaperGraphNode {
  /** Citations into this node that the map actually drew. */
  drawn: number;
  /**
   * Citations out of this node: how many papers on this map it cites. For an
   * outside paper this is its reach into the library, which is the only thing
   * the map knows about it.
   */
  cites: number;
  /** Citations counted but not drawn, because of the per-paper cap. */
  hidden: number;
  /** Which of the three things a dot can be. See `nodeKind`. */
  kind: NodeKind;
  /** How many library papers this outside paper cites, cap or no cap. */
  reach: number;
}

/**
 * The three kinds of paper on the map.
 *
 *   library    — the reader's own, coloured by collection;
 *   citer      — outside, citing the library: what discovery recommends;
 *   foundation — outside, cited BY the library: something several of the
 *                reader's papers build on that they do not hold.
 *
 * The last two are both "not in your library" and mean opposite things: one
 * is where the field went after the reader's papers, the other is where those
 * papers came from. The map has to be able to tell them apart.
 */
type NodeKind = "library" | "citer" | "foundation";

export interface GraphView {
  nodes: GraphNode[];
  links: PaperGraphLink[];
  citerCap: number;
}

/**
 * Turn a server payload into what the canvas draws.
 *
 * The one piece of real work is `hidden`: the difference between the citations
 * a paper has and the ones the map drew. The cap that creates that difference
 * exists because a single much-cited paper otherwise buries the library under
 * its own citation cloud. But a cap nobody is told about is just a wrong
 * number on screen, so the gap is carried to the tooltip rather than smoothed
 * over.
 *
 * Links whose ends are not both present are dropped. The server already
 * guarantees this; the layout throws unattached nodes off the canvas if it is
 * ever wrong, and one pass over the links is cheaper than that bug.
 */
export function buildGraphView(resp: PaperGraphResponse): GraphView {
  const byId = new Map<string, PaperGraphNode>();
  for (const n of resp.nodes) byId.set(n.id, n);

  const into = new Map<string, number>();
  const outOf = new Map<string, number>();
  const links: PaperGraphLink[] = [];
  for (const l of resp.links) {
    if (!byId.has(l.source) || !byId.has(l.target)) continue;
    links.push(l);
    into.set(l.target, (into.get(l.target) ?? 0) + 1);
    outOf.set(l.source, (outOf.get(l.source) ?? 0) + 1);
  }

  const nodes = resp.nodes.map((n): GraphNode => {
    const drawn = into.get(n.id) ?? 0;
    const cites = outOf.get(n.id) ?? 0;
    return {
      ...n,
      drawn,
      cites,
      hidden: n.in_library ? Math.max(0, (n.cited_by || 0) - drawn) : 0,
      // An outside paper the library cites more than it cites the library is
      // a foundation; the rare paper that is both leans whichever way it has
      // more edges, and a tie goes to "citer", which is what the page is for.
      kind: n.in_library ? "library" : drawn > cites ? "foundation" : "citer",
      reach: n.in_library ? 0 : Math.max(n.reach ?? 0, cites),
    };
  });

  return { nodes, links, citerCap: resp.citer_cap };
}

/**
 * Whether a node stays lit while the reader points at one collection.
 *
 * Pointing at a collection asks "which of these are yours?", so its own papers
 * stay lit and everything else (other collections, and the whole outside
 * cloud) goes to grey. `null` is the resting state, where everything is lit.
 *
 * An outside citer is never lit by a collection, because it is in none. The
 * temptation is to light the citers of the collection being pointed at, but
 * that turns a "which are mine" question into a "what touches mine" one and
 * lights up most of the canvas, which is the thing the greying is for.
 */
export function isLit(node: Pick<PaperGraphNode, "in_library" | "collection" | "collections">, highlight: string | null): boolean {
  if (highlight === null) return true;
  // A paper filed in two collections lights for either.
  return node.in_library && (node.collection === highlight || !!node.collections?.includes(highlight));
}

/**
 * The second line of a node's hover, under its title.
 *
 * It says three things at most, and only the ones it actually knows: which
 * collection the paper is in (or that it is outside the library), when it was
 * published, and how often it is cited, including the citations the cap kept
 * off the canvas, because a node visibly carrying six edges while claiming 400
 * citations is otherwise the map contradicting itself.
 */
export function nodeDetail(node: GraphNode, collectionName: (name: string) => string): string {
  const parts: string[] = [];
  parts.push(node.in_library ? collectionName(node.collection) : "Not in your library");
  if (node.year) parts.push(node.year);
  if (node.status) parts.push(node.status === "preprint" ? "preprint" : "peer-reviewed");

  if (node.in_library) {
    if (node.citations != null) {
      // The paper's own citation count, the one its library pane shows, so
      // one paper does not carry two totals. What the map drew is a part of
      // it, said as such rather than as a remainder of a different number.
      const total = Math.max(node.citations, node.cited_by || 0);
      const label = total === 1 ? "cited by 1 paper" : `cited by ${total.toLocaleString()} papers`;
      parts.push(node.drawn < total ? `${label} · ${node.drawn.toLocaleString()} on the map` : label);
    } else {
      const cited = Math.max(0, node.cited_by || 0);
      const label = cited === 1 ? "cited by 1 paper" : `cited by ${cited.toLocaleString()} papers`;
      parts.push(node.hidden > 0 ? `${label} · ${node.hidden.toLocaleString()} not drawn` : label);
    }
  } else if (node.kind === "foundation") {
    parts.push(
      node.drawn === 1
        ? "cited by 1 paper of yours"
        : `cited by ${node.drawn.toLocaleString()} papers of yours`
    );
  } else if (node.reach > 0) {
    // An outside paper's own citation count is unknown here, so what it says
    // instead is the only thing this map knows about it: its reach into the
    // library. A citer with no drawn reach says nothing rather than "0".
    parts.push(
      node.reach === 1
        ? "cites 1 paper of yours"
        : `cites ${node.reach.toLocaleString()} papers of yours`
    );
  }
  if (!node.in_library && node.citations != null) {
    parts.push(node.citations === 1 ? "cited once" : `cited ${node.citations.toLocaleString()} times`);
  }

  return parts.join(" · ");
}

// ── Size ────────────────────────────────────────────────────────────

/**
 * How large a node is drawn, as one of three steps.
 *
 * Sizing by raw citation count turns ordinary papers into specks nobody can
 * point at. Three steps with a floor avoid that: the smallest dot is still a
 * target, and the steps differ enough to see without a legend.
 *
 * What it encodes is the one number that says "look here" for each kind:
 *
 *   an outside paper — how much of the library it touches. One that cites four
 *     of the reader's papers is very probably theirs to read; one that cites a
 *     single paper is context.
 *   a library paper  — always the middle step. The reader's own papers are the
 *     subject of the map and are found by colour, not by size.
 */
type NodeTier = 0 | 1 | 2;

/**
 * What size is asked to mean.
 *
 *   reach     — the default, described above: how much of the library an
 *               outside paper touches.
 *   citations — how much the field at large has taken a paper up. This is the
 *               reading that answers "which of these should I have heard of",
 *               and it applies to the reader's own papers as well, since for
 *               once the question is the same for both kinds.
 */
export type SizeBy = "reach" | "citations";

/** The citation counts at which a paper steps up a size. */
const CITATION_STEPS = [20, 200] as const;

export function nodeTier(
  node: Pick<GraphNode, "kind" | "reach" | "drawn"> & Partial<Pick<GraphNode, "citations" | "cited_by">>,
  sizeBy: SizeBy = "reach",
): NodeTier {
  if (sizeBy === "citations") {
    // A paper nobody has looked up is drawn small rather than guessed at.
    const n = node.kind === "library" ? node.citations ?? node.cited_by ?? 0 : node.citations ?? 0;
    if (n >= CITATION_STEPS[1]) return 2;
    if (n >= CITATION_STEPS[0]) return 1;
    return 0;
  }
  if (node.kind === "library") return 1;
  const n = node.kind === "foundation" ? node.drawn : node.reach;
  if (n >= 4) return 2;
  if (n >= 2) return 1;
  return 0;
}

/** The radius each step is drawn at, in screen pixels. */
export const TIER_RADIUS_PX: Record<NodeTier, number> = { 0: 3, 1: 4.5, 2: 6.5 };

// ── Neighbourhoods ──────────────────────────────────────────────────

/** Who a paper cites and who cites it, among the papers on the map. */
interface Neighbours {
  cites: string[];
  citedBy: string[];
}

type Adjacency = Map<string, Neighbours>;

/**
 * Index the links by paper, in both directions.
 *
 * Built once per view. Everything that answers "what is this connected to"
 * (the focus ring around a selected paper, the lists on its card, the bridges
 * between collections) reads from it rather than walking the link list again.
 */
export function buildAdjacency(view: Pick<GraphView, "nodes" | "links">): Adjacency {
  const adj: Adjacency = new Map();
  for (const n of view.nodes) adj.set(n.id, { cites: [], citedBy: [] });
  for (const l of view.links) {
    adj.get(l.source)?.cites.push(l.target);
    adj.get(l.target)?.citedBy.push(l.source);
  }
  return adj;
}

/** A paper and everything one citation away from it. */
export function neighbourhood(adj: Adjacency, id: string): Set<string> {
  const out = new Set<string>([id]);
  const n = adj.get(id);
  if (n) {
    for (const x of n.cites) out.add(x);
    for (const x of n.citedBy) out.add(x);
  }
  return out;
}

// ── Findings ────────────────────────────────────────────────────────

/**
 * Something the map can point out, as a set of papers to light.
 *
 * A force layout shows structure and leaves the reader to notice it. These are
 * the things worth noticing, computed rather than hoped for, so each can be a
 * control that says how many there are and lights them when pressed.
 */
export interface Finding {
  key: "bridges" | "built-on" | "foundations" | "isolated";
  label: string;
  /** What the set is, in a sentence, for the control's tooltip. */
  hint: string;
  /** Best first, where "best" has a meaning for the set. */
  ids: string[];
}

/** How many of the reader's most-cited papers "most built on" names. */
const BUILT_ON_LIMIT = 10;

export function findFindings(view: GraphView, adj: Adjacency = buildAdjacency(view)): Finding[] {
  const byId = new Map(view.nodes.map((n) => [n.id, n]));
  const out: Finding[] = [];

  // Outside papers citing two or more collections: where reading lists meet.
  const bridges = view.nodes
    .filter((n) => n.kind === "citer")
    .map((n) => {
      const collections = new Set<string>();
      for (const id of adj.get(n.id)?.cites ?? []) {
        const target = byId.get(id);
        if (target?.in_library) collections.add(target.collection);
      }
      return { n, span: collections.size };
    })
    .filter((x) => x.span >= 2)
    .sort((a, b) => b.span - a.span || b.n.reach - a.n.reach);
  if (bridges.length > 0) {
    out.push({
      key: "bridges",
      label: "Bridges",
      hint: "Papers outside your library that cite two or more of your collections",
      ids: bridges.map((x) => x.n.id),
    });
  }

  const builtOn = view.nodes
    .filter((n) => n.in_library && n.cited_by > 0)
    .sort((a, b) => b.cited_by - a.cited_by)
    .slice(0, BUILT_ON_LIMIT);
  if (builtOn.length > 0) {
    out.push({
      key: "built-on",
      label: "Most built on",
      hint: "Your papers with the most papers citing them",
      ids: builtOn.map((n) => n.id),
    });
  }

  const foundations = view.nodes
    .filter((n) => n.kind === "foundation")
    .sort((a, b) => b.drawn - a.drawn);
  if (foundations.length > 0) {
    out.push({
      key: "foundations",
      label: "Missing foundations",
      hint: "Papers several of yours cite that are not in your library",
      ids: foundations.map((n) => n.id),
    });
  }

  // Not an alarm, a to-do: a paper with no edges either has no citation data
  // yet or genuinely stands alone, and both are worth knowing.
  const isolated = view.nodes.filter((n) => {
    if (!n.in_library) return false;
    const nb = adj.get(n.id);
    return !nb || (nb.cites.length === 0 && nb.citedBy.length === 0);
  });
  if (isolated.length > 0 && isolated.length < view.nodes.filter((n) => n.in_library).length) {
    out.push({
      key: "isolated",
      label: "Unconnected",
      hint: "Your papers with no citation links on the map yet",
      ids: isolated.map((n) => n.id),
    });
  }

  return out;
}

// ── Search ──────────────────────────────────────────────────────────

/**
 * The papers a typed query finds, best first.
 *
 * Every word has to appear somewhere in the title, authors, year or DOI, so
 * "attention 2017" narrows rather than widens. The reader's own papers sort
 * ahead of outside ones: on a map of a library, "where is my paper" is the
 * commoner question.
 */
export function searchNodes(nodes: GraphNode[], query: string, limit = 8): GraphNode[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return [];
  const hits = nodes.filter((n) => {
    const hay = `${n.title} ${n.authors ?? ""} ${n.year ?? ""} ${n.doi ?? ""}`.toLowerCase();
    return words.every((w) => hay.includes(w));
  });
  hits.sort((a, b) =>
    Number(b.in_library) - Number(a.in_library)
    || (b.in_library ? b.cited_by - a.cited_by : b.reach - a.reach)
  );
  return hits.slice(0, limit);
}

// ── A collection's own map ──────────────────────────────────────────

/** The id an outside paper goes by on the map: its DOI, case-folded. */
export function outsideNodeId(doi: string): string {
  return `doi:${doi.toLowerCase()}`;
}

/** What `buildFeedGraph` needs of a recommendation; DiscoveryItem satisfies it. */
interface FeedGraphItem {
  doi: string;
  title: string;
  authors: string;
  pub_year: string;
  venue: string;
  seeds: { doc_id: string; title: string }[];
  /** The discovery lane that found it. Only "cites" and "foundation" are
   *  citation edges; the other lanes tie a paper to its seeds some other way,
   *  so the map draws the seeds but no link it could not vouch for. */
  lane?: string;
  overlap: number;
  reason?: string;
  /** The paper's own citation count, -1 when unknown. */
  cited_by?: number;
  peer_reviewed?: boolean;
  preprint?: boolean;
}

/**
 * The map of one collection's feed: its recommendations and the papers of the
 * reader's that each one cites.
 *
 * It is built from the feed itself rather than fetched, which is the point of
 * it. The library-wide map draws a capped sample of the citing cloud; this one
 * draws exactly the rows of the table beside it, so a dot and a row are the
 * same paper and anything done to one can be shown on the other.
 */
export function buildFeedGraph(items: FeedGraphItem[], collection: string): PaperGraphResponse {
  const seeds = new Map<string, PaperGraphNode>();
  const nodes: PaperGraphNode[] = [];
  const links: PaperGraphLink[] = [];

  for (const item of items) {
    const id = outsideNodeId(item.doi);
    nodes.push({
      id,
      title: item.title?.trim() || item.authors || item.doi,
      in_library: false,
      collection: "",
      year: item.pub_year || undefined,
      authors: item.authors || undefined,
      venue: item.venue || undefined,
      doi: item.doi,
      cited_by: 0,
      reach: Math.max(item.overlap, item.seeds.length),
      pick: !!item.reason?.trim(),
      status: item.preprint ? "preprint" : item.peer_reviewed ? "published" : undefined,
      citations: item.cited_by != null && item.cited_by >= 0 ? item.cited_by : undefined,
    });
    for (const seed of item.seeds) {
      let node = seeds.get(seed.doc_id);
      if (!node) {
        node = { id: seed.doc_id, title: seed.title, in_library: true, collection, cited_by: 0 };
        seeds.set(seed.doc_id, node);
      }
      const lane = item.lane ?? "cites";
      if (lane === "cites") {
        node.cited_by++;
        links.push({ source: id, target: seed.doc_id });
      } else if (lane === "foundation") {
        // The collection's paper cites the foundation, not the other way.
        links.push({ source: seed.doc_id, target: id });
      }
    }
  }

  return { nodes: [...seeds.values(), ...nodes], links, citer_cap: 0 };
}

/**
 * A string that changes exactly when the map's shape does.
 *
 * The layout restarts whenever it is handed new data, so the canvas must be
 * able to tell "a paper was added" from "a paper's label changed". Papers and
 * links make the shape; everything else about a node is paint.
 */
export function structureKey(view: Pick<GraphView, "nodes" | "links">): string {
  return `${view.nodes.map((n) => n.id).join("|")}#${view.links.map((l) => `${l.source}>${l.target}`).join("|")}`;
}

/** A paper's year as a number, or null when it has none worth plotting. */
export function yearOf(node: Pick<PaperGraphNode, "year">): number | null {
  const y = parseInt(node.year ?? "", 10);
  return Number.isFinite(y) && y > 1800 && y < 2200 ? y : null;
}

// ── Adding to a map ─────────────────────────────────────────────────

/**
 * Lay more papers over a map the reader already has: the rest of one paper's
 * citers, or what a selection turned out to share.
 *
 * Only what is new is added, and an edge is kept only if both its ends are on
 * the map afterwards: the server sends every edge an added paper has, and
 * some of those run to library papers this map was never given. When nothing
 * is new the map that came in is the map that goes out, the same object, so
 * that nothing downstream mistakes a no-op for a change of shape.
 */
export function mergeGraph(
  base: PaperGraphResponse,
  extra: Pick<PaperGraphResponse, "nodes" | "links">,
): PaperGraphResponse {
  const ids = new Set(base.nodes.map((n) => n.id));
  const nodes: PaperGraphNode[] = [];
  for (const n of extra.nodes) {
    if (ids.has(n.id)) continue;
    ids.add(n.id);
    nodes.push(n);
  }
  const have = new Set(base.links.map((l) => `${l.source}>${l.target}`));
  const links: PaperGraphLink[] = [];
  for (const l of extra.links) {
    const key = `${l.source}>${l.target}`;
    if (have.has(key) || !ids.has(l.source) || !ids.has(l.target)) continue;
    have.add(key);
    links.push(l);
  }
  if (nodes.length === 0 && links.length === 0) return base;
  return { ...base, nodes: [...base.nodes, ...nodes], links: [...base.links, ...links] };
}

// ── Several papers at once ──────────────────────────────────────────

/** The key a citation goes by wherever one has to be named: "source>target". */
export function linkKey(source: string, target: string): string {
  return `${source}>${target}`;
}

/** What a set of papers shares, among the papers on the map. */
interface Common {
  /** Papers citing every one of them. */
  citers: string[];
  /** Papers every one of them cites. */
  references: string[];
}

/**
 * The papers that cite all of `ids`, and the papers all of `ids` cite.
 *
 * This is co-citation and bibliographic coupling, the two ways the literature
 * has of saying two papers belong together without either mentioning the
 * other. It reads only the drawn map, so for the reader's own papers (whose
 * outside citers are capped) it is a floor, and the surface asks the server
 * for the rest.
 */
export function commonNeighbours(adj: Adjacency, ids: readonly string[]): Common {
  if (ids.length < 2) return { citers: [], references: [] };
  const chosen = new Set(ids);
  const shared = (pick: (n: Neighbours) => string[]): string[] => {
    let acc: Set<string> | null = null;
    for (const id of ids) {
      const mine = new Set(pick(adj.get(id) ?? { cites: [], citedBy: [] }));
      if (acc === null) {
        acc = mine;
      } else {
        const next = new Set<string>();
        acc.forEach((x) => { if (mine.has(x)) next.add(x); });
        acc = next;
      }
      if (acc.size === 0) break;
    }
    return [...(acc ?? [])].filter((x) => !chosen.has(x));
  };
  return { citers: shared((n) => n.citedBy), references: shared((n) => n.cites) };
}

/**
 * The shortest chain of citations joining two papers, ends included, or null
 * when the map has none.
 *
 * Direction is ignored: "A cites X, and so does B" is as much a connection as
 * "A cites X cites B", and the reader asking how two papers are related wants
 * either. `blocked` is the papers not currently drawn, which a path must not
 * be routed through: a chain the reader cannot see is not an answer.
 */
export function shortestPath(
  adj: Adjacency,
  from: string,
  to: string,
  blocked?: ReadonlySet<string> | null,
): string[] | null {
  if (!adj.has(from) || !adj.has(to)) return null;
  if (from === to) return [from];
  const prev = new Map<string, string>([[from, from]]);
  let frontier = [from];
  while (frontier.length > 0) {
    const next: string[] = [];
    for (const id of frontier) {
      const n = adj.get(id);
      if (!n) continue;
      for (const list of [n.cites, n.citedBy]) {
        for (const x of list) {
          if (prev.has(x) || blocked?.has(x)) continue;
          prev.set(x, id);
          if (x === to) {
            const path = [to];
            for (let at = to; at !== from; ) {
              at = prev.get(at)!;
              path.push(at);
            }
            return path.reverse();
          }
          next.push(x);
        }
      }
    }
    frontier = next;
  }
  return null;
}

/** The citations along a path, keyed both ways round: direction is the map's. */
export function pathLinkKeys(path: readonly string[]): string[] {
  const out: string[] = [];
  for (let i = 1; i < path.length; i++) {
    out.push(linkKey(path[i - 1], path[i]), linkKey(path[i], path[i - 1]));
  }
  return out;
}

// ── Where two collections meet ──────────────────────────────────────

/** The outside papers citing both of two collections. */
interface BridgePair {
  a: string;
  b: string;
  ids: string[];
}

/**
 * "Bridges" as one number says that reading lists overlap; it does not say
 * which. This splits the bridges by the pair of collections each one joins,
 * busiest pair first, so the reader can ask about the one overlap they care
 * about. A paper citing three collections belongs to all three pairs.
 */
export function bridgePairs(view: GraphView, adj: Adjacency = buildAdjacency(view)): BridgePair[] {
  const byId = new Map(view.nodes.map((n) => [n.id, n]));
  const pairs = new Map<string, BridgePair>();
  for (const n of view.nodes) {
    if (n.kind !== "citer") continue;
    const collections = new Set<string>();
    for (const id of adj.get(n.id)?.cites ?? []) {
      const target = byId.get(id);
      if (target?.in_library) collections.add(target.collection);
    }
    if (collections.size < 2) continue;
    const names = [...collections].sort();
    for (let i = 0; i < names.length; i++) {
      for (let j = i + 1; j < names.length; j++) {
        const key = `${names[i]}\u0000${names[j]}`;
        let pair = pairs.get(key);
        if (!pair) {
          pair = { a: names[i], b: names[j], ids: [] };
          pairs.set(key, pair);
        }
        pair.ids.push(n.id);
      }
    }
  }
  return [...pairs.values()].sort((x, y) => y.ids.length - x.ids.length || x.a.localeCompare(y.a));
}

// ── One author's papers ─────────────────────────────────────────────

const STROKED: Record<string, string> = { "ł": "l", "ø": "o", "đ": "d", "ß": "ss", "æ": "ae" };

/**
 * A name reduced to what two spellings of it share: the family name and the
 * first initial, lower-cased and without accents. "Ashish Vaswani",
 * "A. Vaswani" and "Vaswani, A." are one person to this; so are "Wei Zhang"
 * and "Wen Zhang". On a map of one library that is the right error to make: a
 * paper lit by mistake costs a glance, while one missed is not found at all.
 */
export function authorKey(name: string): string {
  const flat = name
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    // Letters that are not a base letter plus an accent, and so survive that.
    .replace(/[łøđßæ]/g, (c) => STROKED[c] ?? c);
  const words = flat.replace(/[^a-z\s'-]/g, " ").split(/\s+/).filter(Boolean);
  if (words.length === 0) return "";
  if (words.length === 1) return words[0];
  // The family name is the last word, unless the last word is initials
  // ("vaswani a"), in which case it is the first.
  const last = words[words.length - 1];
  const family = last.length <= 2 && words[0].length > 2 ? words[0] : last;
  const given = family === last ? words[0] : last;
  return `${family} ${given[0]}`;
}

/** A paper's authors, one name each. */
export function nodeAuthors(node: Pick<PaperGraphNode, "authors">): string[] {
  const raw = (node.authors ?? "").trim();
  if (!raw) return [];
  // "Family, Given; Family, Given" keeps its commas inside a name; every other
  // list in this data separates names with them.
  const parts = raw.includes(";") ? raw.split(";") : raw.split(/,|\s+and\s+/i);
  return parts.map((s) => s.trim()).filter(Boolean);
}

/** The papers on the map with `name` among their authors, the reader's first. */
export function nodesByAuthor(nodes: GraphNode[], name: string): GraphNode[] {
  const key = authorKey(name);
  if (!key) return [];
  return nodes
    .filter((n) => nodeAuthors(n).some((a) => authorKey(a) === key))
    .sort((a, b) =>
      Number(b.in_library) - Number(a.in_library)
      || (yearOf(b) ?? 0) - (yearOf(a) ?? 0)
    );
}
