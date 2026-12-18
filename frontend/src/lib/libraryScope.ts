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

/** Every collection a paper is filed in. `collections` is the full set; the
 *  legacy single `collection` is the primary path for older clients and can be
 *  empty while the paper sits in collections, so it is read only when the
 *  paper carries no set at all (an older payload, or a path that never
 *  resolved to a collection). */
export function filingsOf(doc: { collection?: string | null; collections?: string[] | null }): string[] {
  if (doc.collections?.length) return doc.collections;
  return doc.collection ? [doc.collection] : [];
}

/** Whether a paper is in no collection at all: the Unfiled shelf. */
export function isUnfiled(doc: { collection?: string | null; collections?: string[] | null }): boolean {
  return filingsOf(doc).length === 0;
}

/** The virtual shelves as they are spelled in the address: `?shelf=unfiled`. */
const SHELF_PARAM: Record<string, string> = {
  unfiled: SCOPE_UNCATEGORIZED,
  "read-later": SCOPE_READ_LATER,
  archive: SCOPE_ARCHIVE,
  trash: SCOPE_TRASH,
};
const PARAM_FOR_SHELF: Record<string, string> = Object.fromEntries(
  Object.entries(SHELF_PARAM).map(([param, scope]) => [scope, param]),
);

/** Whether a path is one of the library's list routes, the ones whose address
 *  carries the shelf: the list itself and the list with a paper open. */
export function isLibraryListPath(pathname: string): boolean {
  return /^\/library\/?$/.test(pathname) || /^\/library\/doc\/[^/]+\/?$/.test(pathname);
}

/** The scope an address names, or null when it names none. A virtual shelf is
 *  `?shelf=unfiled|read-later|archive|trash`; a collection is
 *  `?collection=<path>`, or `?collection=shared:<id>` for one shared with the
 *  reader (the form notification links already use). */
export function scopeFromSearch(search: string): string | null {
  const params = new URLSearchParams(search);
  const shelf = params.get("shelf");
  if (shelf && SHELF_PARAM[shelf]) return SHELF_PARAM[shelf];
  const collection = params.get("collection");
  if (collection && !collection.startsWith("__")) return collection;
  return null;
}

/** A query string with the scope written in (or taken out, for the whole
 *  library), every other parameter kept as it was. "" or "?…". */
export function searchWithScope(search: string, scope: string): string {
  const params = new URLSearchParams(search);
  params.delete("shelf");
  params.delete("collection");
  if (scope && PARAM_FOR_SHELF[scope]) params.set("shelf", PARAM_FOR_SHELF[scope]);
  else if (scope && !scope.startsWith("__")) params.set("collection", scope);
  const text = params.toString();
  return text ? `?${text}` : "";
}

/** The library's address for a scope. */
export function libraryScopeUrl(scope: string): string {
  return `/library${searchWithScope("", scope)}`;
}
