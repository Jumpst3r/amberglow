import { useCallback, useMemo } from "react";
import {
  createCollection, deleteCollection, fileDocuments, moveCollection, renameCollection,
  reorderCollections, setCollectionArchived,
} from "../../lib/sharing";
import {
  COLLECTION_SEPARATOR, collectionLabel, isInCollection, movedCollectionPath,
  parentCollectionPath, rescope,
} from "../../lib/collectionTree";
import { useLibraryScope } from "../../hooks/LibraryScopeContext";

/**
 * Every write the collection tree can make, in one place.
 *
 * Each one is the whole operation, not just its request: it validates the name
 * the way the server does (so a bad name is answered instantly rather than after
 * a round trip), re-points the library's scope when the collection the reader is
 * looking at is the one that moved, and re-reads what the change invalidated.
 * The tree in the sidebar, the breadcrumb above the list and the row menus all
 * go through it, so a rename does the same four things wherever it was asked
 * for.
 *
 * Each returns null on success and a message to show the reader on failure.
 */

export type OpResult = Promise<string | null>;

/** Names the server will not take, checked here so the reader hears about it
 *  without a round trip and without the composer closing under them. */
function nameProblem(name: string, what: "create" | "rename"): string | null {
  if (!name) return "Give it a name.";
  if (name.startsWith("__")) return "That name is reserved. Pick another.";
  if (name.includes(COLLECTION_SEPARATOR)) {
    return what === "create"
      ? "A name can't contain “/”. Create it inside another collection instead."
      : "A name can't contain “/”. Move the collection instead.";
  }
  return null;
}

export interface CollectionOps {
  /** Creates a collection under `parentPath` ("" for the top level) and opens
   *  it, so the reader lands in the thing they just made. */
  create: (name: string, parentPath: string) => OpResult;
  /** Renames in place: only the collection's own last level changes. */
  rename: (path: string, newName: string) => OpResult;
  /** Re-parents a collection. `targetPath` is "" for the top level. */
  move: (path: string, targetPath: string) => OpResult;
  reorder: (ids: string[]) => OpResult;
  archive: (path: string, archived: boolean) => OpResult;
  /** Deletes a collection and the papers filed directly in it. What was nested
   *  inside it survives and moves up a level. */
  remove: (path: string) => OpResult;
  /** Files papers into a collection by path; "" empties them out of whatever
   *  they were in. Returns how many moved, or a message. */
  file: (docIds: string[], targetPath: string) => Promise<{ moved: number } | { error: string }>;
  /** The collection row behind a path, when the library has one. A path that
   *  only exists because a document names it has no row until the next sync. */
  idFor: (path: string) => string | undefined;
}

export function useCollectionOps(): CollectionOps {
  const {
    scope, setScope, collections, collectionDetails, sharedCollections,
    refreshCollections, refreshDocuments,
  } = useLibraryScope();

  const idByPath = useMemo(
    () => new Map(collectionDetails.map((d) => [d.name, d.id])),
    [collectionDetails],
  );

  const idFor = useCallback((path: string) => idByPath.get(path), [idByPath]);

  /** A name is taken if a sibling already has it. At the top level a collection
   *  shared with the reader counts as a sibling: both are drawn in the same
   *  tree, and two rows with one name is a tree you cannot read. */
  const taken = useCallback((parentPath: string, name: string) => {
    const path = parentPath ? `${parentPath}${COLLECTION_SEPARATOR}${name}` : name;
    if (collections.includes(path)) return true;
    return !parentPath && sharedCollections.some((sc) => sc.name === name);
  }, [collections, sharedCollections]);

  const create = useCallback(async (rawName: string, parentPath: string): OpResult => {
    const name = rawName.trim();
    const problem = nameProblem(name, "create");
    if (problem) return problem;
    const path = parentPath ? `${parentPath}${COLLECTION_SEPARATOR}${name}` : name;
    // Already there: open it rather than refusing. Asking for a collection that
    // exists and being shown it is the answer the reader wanted either way.
    if (taken(parentPath, name)) {
      setScope(path);
      return null;
    }
    const result = await createCollection(name, idFor(parentPath) ?? null);
    if (!result.ok) return result.error;
    refreshCollections();
    setScope(path);
    return null;
  }, [taken, idFor, refreshCollections, setScope]);

  const rename = useCallback(async (path: string, rawName: string): OpResult => {
    const name = rawName.trim();
    const problem = nameProblem(name, "rename");
    if (problem) return problem;
    if (name === collectionLabel(path)) return null;
    const parent = parentCollectionPath(path);
    if (taken(parent, name)) return "A collection with that name already exists.";
    const result = await renameCollection(idFor(path) ?? path, name);
    if (!result.ok) return result.error;
    const newPath = parent ? `${parent}${COLLECTION_SEPARATOR}${name}` : name;
    setScope(rescope(scope, path, newPath));
    refreshCollections();
    // The API rewrites documents.collection synchronously. Re-read the list
    // before rendering the new scope, otherwise cached rows still carry the
    // old path and the freshly renamed collection looks empty.
    refreshDocuments();
    return null;
  }, [taken, idFor, scope, setScope, refreshCollections, refreshDocuments]);

  const move = useCallback(async (path: string, targetPath: string): OpResult => {
    const id = idFor(path);
    if (!id) return "That collection can't be moved yet. Reload and try again.";
    const label = collectionLabel(path);
    if (taken(targetPath, label)) {
      return targetPath
        ? `“${collectionLabel(targetPath)}” already has a collection called “${label}”.`
        : `There is already a top-level collection called “${label}”.`;
    }
    const result = await moveCollection(id, targetPath ? (idFor(targetPath) ?? null) : null);
    if (!result.ok) return result.error;
    setScope(rescope(scope, path, movedCollectionPath(path, targetPath || null)));
    refreshCollections();
    // A move rewrites the paths stored on the papers in the subtree, so the
    // list is stale in the same breath as the tree.
    refreshDocuments();
    return null;
  }, [idFor, taken, scope, setScope, refreshCollections, refreshDocuments]);

  const remove = useCallback(async (path: string): OpResult => {
    const ok = await deleteCollection(idFor(path) ?? path);
    if (!ok) return "Couldn't delete that collection.";
    // Its children survive and move up a level, so a scope pointed at the
    // collection or anything under it is no longer a path that exists.
    if (isInCollection(scope, path)) setScope("");
    refreshCollections();
    refreshDocuments();
    return null;
  }, [idFor, scope, setScope, refreshCollections, refreshDocuments]);

  const reorder = useCallback(async (ids: string[]): OpResult => {
    const result = await reorderCollections(ids);
    if (!result.ok) return result.error;
    refreshCollections();
    return null;
  }, [refreshCollections]);

  const archive = useCallback(async (path: string, archived: boolean): OpResult => {
    const result = await setCollectionArchived(idFor(path) ?? path, archived);
    if (!result.ok) return result.error;
    if (archived && isInCollection(scope, path)) setScope("");
    refreshCollections();
    return null;
  }, [idFor, refreshCollections, scope, setScope]);

  const file = useCallback(async (docIds: string[], targetPath: string) => {
    const result = await fileDocuments(docIds, targetPath);
    if (!result.ok) return { error: result.error };
    refreshDocuments();
    // Filing into a path that did not exist creates it, so the tree may have
    // grown a row.
    refreshCollections();
    return { moved: result.moved };
  }, [refreshDocuments, refreshCollections]);

  return useMemo(
    () => ({ create, rename, move, reorder, archive, remove, file, idFor }),
    [create, rename, move, reorder, archive, remove, file, idFor],
  );
}
