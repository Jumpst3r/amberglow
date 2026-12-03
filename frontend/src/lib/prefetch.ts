import { authFetch } from "./authFetch";
import { fetchDocMetadata } from "./docMetadataCache";

/**
 * Hover-intent prefetch for the paper pane. Opening a paper reads nine small
 * endpoints; started while the pointer rests on its card, they are usually
 * answered by the time the click lands.
 *
 * Each prefetched response is handed to exactly one reader (the pane that
 * opens), then dropped, so nothing here can serve stale data beyond TTL_MS.
 */
const TTL_MS = 15_000;
const MAX_ENTRIES = 60;

const store = new Map<string, { at: number; res: Promise<Response> }>();

function prefetchGet(url: string): void {
  const hit = store.get(url);
  if (hit && Date.now() - hit.at < TTL_MS) return;
  const res = authFetch(url, { credentials: "include" });
  res.catch(() => store.delete(url));
  store.set(url, { at: Date.now(), res });
  while (store.size > MAX_ENTRIES) {
    const oldest = store.keys().next().value;
    if (oldest === undefined) break;
    store.delete(oldest);
  }
}

/** A GET that takes a prefetched response when one is fresh, else fetches. */
export function getPrefetchable(url: string): Promise<Response> {
  const hit = store.get(url);
  store.delete(url);
  if (hit && Date.now() - hit.at < TTL_MS) {
    return hit.res.catch(() => authFetch(url, { credentials: "include" }));
  }
  return authFetch(url, { credentials: "include" });
}

/** The pane's own reads, relative to /api/user/documents/{id}/. */
const PANE_PATHS = ["bib", "tags", "summary", "citations", "cited-by", "citation-trends", "autofile"];

export function docPaneUrls(docId: string): string[] {
  return [
    ...PANE_PATHS.map((p) => `/api/user/documents/${docId}/${p}`),
    `/api/user/highlights?document_id=${encodeURIComponent(docId)}`,
  ];
}

/** Warm everything the paper pane reads when it opens on `docId`. */
export function prefetchDocPane(docId: string): void {
  if (!docId) return;
  void fetchDocMetadata(docId).catch(() => {});
  for (const url of docPaneUrls(docId)) prefetchGet(url);
}
