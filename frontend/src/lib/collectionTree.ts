import type { CollectionDetail } from "./sharing";

/** Separates the names on the way down to a nested collection. A collection's
 *  own name may not contain it — the API rejects that — so a path splits
 *  unambiguously. */
export const COLLECTION_SEPARATOR = "/";

/** The collection's own name, without its ancestors. */
export function collectionLabel(path: string): string {
  const at = path.lastIndexOf(COLLECTION_SEPARATOR);
  return at === -1 ? path : path.slice(at + 1);
}

/** The path of the collection one level up; "" for a top-level collection. */
export function parentCollectionPath(path: string): string {
  const at = path.lastIndexOf(COLLECTION_SEPARATOR);
  return at === -1 ? "" : path.slice(0, at);
}

/** How many levels a path spans; 1 for a top-level collection. */
export function collectionDepth(path: string): number {
  return path ? path.split(COLLECTION_SEPARATOR).length : 0;
}

/** Every path above this one, root first. */
export function ancestorPaths(path: string): string[] {
  const segments = path.split(COLLECTION_SEPARATOR);
  return segments.slice(0, -1).map((_, i) => segments.slice(0, i + 1).join(COLLECTION_SEPARATOR));
}

/** Whether a document filed in `docCollection` is inside `path` — in it, or in
 *  a collection nested under it. Opening a collection shows its subtree, so
 *  this is the one membership test the library filters on. */
export function isInCollection(docCollection: string | null | undefined, path: string): boolean {
  const filed = docCollection || "";
  return filed === path || filed.startsWith(path + COLLECTION_SEPARATOR);
}

/** Orders two collection paths so that a collection is immediately followed by
 *  the ones nested inside it.
 *
 *  Comparing the whole path as one string does not do that: "/" sorts after a
 *  space and before most punctuation, so "Thesis Notes" lands between "Thesis"
 *  and "Thesis/Ablations" and the indented strip draws the child under the
 *  wrong row. Comparing segment by segment keeps each level's siblings
 *  together and every child under its own parent. */
export function compareCollectionPaths(a: string, b: string): number {
  const left = a.split(COLLECTION_SEPARATOR);
  const right = b.split(COLLECTION_SEPARATOR);
  for (let i = 0; i < Math.min(left.length, right.length); i++) {
    const order = left[i].localeCompare(right[i]);
    if (order !== 0) return order;
  }
  // One is a prefix of the other, which makes it the ancestor: it comes first.
  return left.length - right.length;
}

export interface CollectionNode {
  /** The full path, which is how every API addresses this collection. */
  path: string;
  /** The collection's own name, for a tree that already draws the nesting. */
  label: string;
  /** 0 for a top-level collection. */
  depth: number;
  /** Documents in this collection and everything nested under it. */
  count: number;
  /** Documents filed directly in this collection. */
  ownCount: number;
  hasChildren: boolean;
  archived: boolean;
  detail?: CollectionDetail;
}

/** Builds the collection tree in reading order: every collection immediately
 *  followed by the ones nested inside it.
 *
 *  Counts are over the subtree, matching what opening the collection shows and
 *  what the API's own counts report. Intermediate levels that only exist as
 *  part of a longer path still get a node, so a tree can never have a gap. */
export function buildCollectionTree(
  collections: string[],
  documents: { collection?: string | null; collections?: string[] }[],
  details: CollectionDetail[] = [],
): CollectionNode[] {
  const paths = new Set<string>();
  for (const path of collections) {
    if (!path) continue;
    paths.add(path);
    for (const ancestor of ancestorPaths(path)) paths.add(ancestor);
  }
  if (paths.size === 0) return [];

  const own = new Map<string, Set<number>>();
  documents.forEach((doc, index) => {
    const filed = doc.collections?.length ? doc.collections : (doc.collection ? [doc.collection] : []);
    for (const path of filed) {
      if (!path) continue;
      if (!own.has(path)) own.set(path, new Set());
      own.get(path)!.add(index);
    }
  });
  const countIn = (path: string): number => {
    const ids = new Set<number>();
    for (const [filed, docIDs] of own) {
      if (isInCollection(filed, path)) for (const id of docIDs) ids.add(id);
    }
    return ids.size;
  }

  const byPath = new Map(details.map((d) => [d.name, d]));
  const orderByPath = new Map(details.map((detail) => [detail.name, detail.sort_order ?? 0]));
  const ordered = [...paths].sort((a, b) => {
    const left = a.split(COLLECTION_SEPARATOR);
    const right = b.split(COLLECTION_SEPARATOR);
    for (let i = 0; i < Math.min(left.length, right.length); i++) {
      if (left[i] !== right[i]) {
        const leftPath = left.slice(0, i + 1).join(COLLECTION_SEPARATOR);
        const rightPath = right.slice(0, i + 1).join(COLLECTION_SEPARATOR);
        const order = (orderByPath.get(leftPath) ?? 0) - (orderByPath.get(rightPath) ?? 0);
        return order || left[i].localeCompare(right[i]);
      }
    }
    return left.length - right.length;
  });

  return ordered.map((path) => {
    const count = countIn(path);
    return {
      path,
      label: collectionLabel(path),
      depth: collectionDepth(path) - 1,
      count,
      ownCount: own.get(path)?.size ?? 0,
      hasChildren: ordered.some((other) => parentCollectionPath(other) === path),
      archived: byPath.get(path)?.archived ?? false,
      detail: byPath.get(path),
    };
  });
}

/** Drops the collections hidden inside a folded-up ancestor. The folded
 *  collection itself stays: it is the handle for unfolding it again. */
export function visibleCollectionNodes(
  nodes: CollectionNode[],
  collapsed: Iterable<string>,
): CollectionNode[] {
  const folded = new Set(collapsed);
  if (folded.size === 0) return nodes;
  return nodes.filter((node) => !ancestorPaths(node.path).some((a) => folded.has(a)));
}

/** The collections a given one may be moved into: anything but itself and its
 *  own descendants, which would make a cycle the API rejects anyway. */
export function validMoveTargets(nodes: CollectionNode[], path: string): CollectionNode[] {
  return nodes.filter((node) => node.path !== path && !isInCollection(node.path, path));
}

/** A collection with the ones nested inside it hanging off it, for a tree that
 *  draws its own nesting rather than relying on an indent. */
export interface CollectionForestNode extends CollectionNode {
  children: CollectionForestNode[];
}

/** Re-shapes the flat reading-order list into a forest. The input is already
 *  ordered parent-then-children, so this only has to hang each node off the
 *  last node one level up. */
export function buildCollectionForest(nodes: CollectionNode[]): CollectionForestNode[] {
  const roots: CollectionForestNode[] = [];
  const byPath = new Map<string, CollectionForestNode>();
  for (const node of nodes) {
    const entry: CollectionForestNode = { ...node, children: [] };
    byPath.set(node.path, entry);
    const parent = byPath.get(parentCollectionPath(node.path));
    if (parent) parent.children.push(entry);
    else roots.push(entry);
  }
  return roots;
}

/** Whether `path` may be moved under `target` — `target` being null for the top
 *  level. A move into the collection's own subtree is a cycle, and a move into
 *  the parent it already sits in is a no-op; the API rejects the first and
 *  would accept the second as a pointless write, so neither is offered. */
export function canMoveCollection(path: string, target: string | null): boolean {
  if (target === null) return collectionDepth(path) > 1;
  if (target === path) return false;
  if (isInCollection(target, path)) return false;
  return parentCollectionPath(path) !== target;
}

/** The path a collection lands on when moved under `target` (null: top level).
 *  Only its last level survives a move — a move never renames anything. */
export function movedCollectionPath(path: string, target: string | null): string {
  const label = collectionLabel(path);
  return target ? `${target}${COLLECTION_SEPARATOR}${label}` : label;
}

/** Re-points a scope that is aimed at `oldPath`, or at something nested inside
 *  it, after that collection is renamed or moved to `newPath`. Returns the
 *  scope unchanged when it was looking elsewhere. */
export function rescope(scope: string, oldPath: string, newPath: string): string {
  if (scope !== oldPath && !isInCollection(scope, oldPath)) return scope;
  return newPath + scope.slice(oldPath.length);
}

/** The collections whose own name matches `query`, together with every ancestor
 *  on the way down to one — a tree with a parent missing is a tree that draws
 *  its children at the wrong depth, so the ancestors come along even when they
 *  do not match themselves.
 *
 *  Matching is on the collection's own name rather than its path: the reader is
 *  typing the name they remember, and a path match would keep every collection
 *  under "Thesis" on screen for the query "the". */
export function filterCollectionNodes(
  nodes: CollectionNode[],
  query: string,
): CollectionNode[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return nodes;
  const keep = new Set<string>();
  for (const node of nodes) {
    if (!node.label.toLowerCase().includes(needle)) continue;
    keep.add(node.path);
    for (const ancestor of ancestorPaths(node.path)) keep.add(ancestor);
  }
  return nodes.filter((node) => keep.has(node.path));
}

/** Whether a node survived a filter on its own account, as opposed to being
 *  kept only because something under it matched. Drives the dimming that tells
 *  those two apart. */
export function collectionMatches(node: CollectionNode, query: string): boolean {
  const needle = query.trim().toLowerCase();
  return !needle || node.label.toLowerCase().includes(needle);
}
