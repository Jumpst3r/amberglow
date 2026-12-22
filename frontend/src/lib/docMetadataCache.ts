import { authFetch } from "./authFetch";

/**
 * One read of `/api/documents/{id}/metadata` shared by everything that opens a
 * paper at once (the detail pane, the PDF viewer inside it, the source pane),
 * so opening a paper sends the request once.
 *
 * A result is reused for a short while only. Edits call
 * `invalidateDocMetadata`, and a caller that is polling for a change passes
 * `fresh` to skip the cache.
 */
const TTL_MS = 30_000;
const MAX_ENTRIES = 32;

interface Entry { at: number; promise: Promise<unknown | null> }
const cache = new Map<string, Entry>();

export function fetchDocMetadata<T = Record<string, unknown>>(
  docId: string,
  opts: { fresh?: boolean } = {},
): Promise<T | null> {
  const hit = cache.get(docId);
  if (!opts.fresh && hit && Date.now() - hit.at < TTL_MS) return hit.promise as Promise<T | null>;

  const promise = authFetch(`/api/documents/${docId}/metadata`, { credentials: "include" })
    .then((res) => {
      if (res.ok) return res.json() as Promise<T>;
      // Null says there is no such paper; any other refusal says nothing.
      if (res.status === 404) return null;
      throw new Error(`metadata: ${res.status}`);
    });
  const entry: Entry = { at: Date.now(), promise };
  cache.delete(docId);
  cache.set(docId, entry);
  while (cache.size > MAX_ENTRIES) {
    const oldest = cache.keys().next().value;
    if (oldest === undefined) break;
    cache.delete(oldest);
  }
  // A failed or refused read is not kept: the next caller asks again.
  promise.then(
    (data) => { if (data === null && cache.get(docId) === entry) cache.delete(docId); },
    () => { if (cache.get(docId) === entry) cache.delete(docId); },
  );
  return promise;
}

/** Drop a document's cached metadata after it was edited. */
export function invalidateDocMetadata(docId: string): void {
  cache.delete(docId);
}
