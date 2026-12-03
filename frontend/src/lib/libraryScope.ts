/** The vocabulary of the library's scope: which shelf the list is showing, and
 *  what a drag carries between the list and the collection tree.
 *
 *  Plain values, away from the React state that holds them (see
 *  hooks/LibraryScopeContext), so the list, the tree and the toolbar can all
 *  name the same shelf without importing a provider. */

/** A scope is "" for the whole library, a collection's path, or one of the
 *  virtual shelves below. A collection shared with the reader is "shared:<id>". */
export const SCOPE_ALL = "";
export const SCOPE_READ_LATER = "__readlater";
export const SCOPE_TRASH = "__trash";
export const SCOPE_ARCHIVE = "__archive";
export const SCOPE_UNCATEGORIZED = "__uncategorized";

/** Whether a scope names a collection of the reader's own, as opposed to the
 *  whole library, a virtual shelf or someone else's shared collection. */
export function isOwnCollectionScope(scope: string): boolean {
  return !!scope && !scope.startsWith("__") && !scope.startsWith("shared:");
}

// The "technorag" in these drag types is a legacy name; keep it.

/** The MIME type a dragged library row carries. The payload is the dragged
 *  document ids, newline-separated — `getData` is unreadable during a dragover,
 *  so a drop target reads the type here and the ids from the scope context. */
export const PAPER_DRAG_TYPE = "application/x-technorag-papers";

/** The MIME type a dragged collection row carries: its path. */
export const COLLECTION_DRAG_TYPE = "application/x-technorag-collection";
