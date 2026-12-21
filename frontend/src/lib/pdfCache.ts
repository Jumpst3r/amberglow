import { authFetch } from "./authFetch";

/**
 * Shared PDF blob-URL cache. Citation clicks open a PdfViewer for a doc that
 * was usually already cited on screen, so the conversation view preloads those
 * PDFs in the background and the viewer resolves instantly from here.
 *
 * The cache owns the object URLs: entries are LRU-evicted (and revoked) once
 * the cap is exceeded. Callers must not revoke URLs they get from here.
 */
const MAX_CACHED = 8;

/** A PDF request the server answered with an error status. */
export class PdfFetchError extends Error {
  readonly status: number;
  constructor(status: number) {
    super(`PDF fetch failed: ${status}`);
    this.name = "PdfFetchError";
    this.status = status;
  }
}

/** The server holds no file for the paper (a 404 from its view URL), as
 *  opposed to a request that failed on the way and is worth retrying. */
export function isPdfMissing(err: unknown): boolean {
  return err instanceof PdfFetchError && err.status === 404;
}

// docId -> object-URL promise. Map iteration order doubles as LRU order.
const cache = new Map<string, Promise<string>>();

function evictIfNeeded() {
  while (cache.size > MAX_CACHED) {
    const oldest = cache.entries().next().value;
    if (!oldest) return;
    const [docId, urlPromise] = oldest;
    cache.delete(docId);
    urlPromise.then((url) => URL.revokeObjectURL(url)).catch(() => {});
  }
}

/** Resolve a blob object URL for the document, fetching it once per docId. */
export function getPdfObjectUrl(docId: string): Promise<string> {
  const existing = cache.get(docId);
  if (existing) {
    // Refresh LRU position.
    cache.delete(docId);
    cache.set(docId, existing);
    return existing;
  }
  const p = authFetch(`/api/documents/${docId}/view`, { credentials: "include" })
    .then((res) => {
      if (!res.ok) throw new PdfFetchError(res.status);
      return res.blob();
    })
    .then((blob) => URL.createObjectURL(blob));
  cache.set(docId, p);
  evictIfNeeded();
  // Drop failed fetches so a later open retries instead of caching the error.
  p.catch(() => {
    if (cache.get(docId) === p) cache.delete(docId);
  });
  return p;
}

/** Resolve a PDF through a public conversation-share token. This deliberately
 * uses a separate cache key so a public viewer never reuses an authenticated
 * document URL (or vice versa). */
export function getPublicPdfObjectUrl(token: string, docId: string): Promise<string> {
  const cacheKey = `public:${token}:${docId}`;
  const existing = cache.get(cacheKey);
  if (existing) {
    cache.delete(cacheKey);
    cache.set(cacheKey, existing);
    return existing;
  }
  // The header tells the server this is the share page's viewer rather than
  // the URL opened in a tab, which would show the browser's Download button.
  const p = fetch(`/api/share/conversation/${encodeURIComponent(token)}/pdf/${encodeURIComponent(docId)}`, {
    headers: { "X-Share-Viewer": "1" },
  })
    .then((res) => {
      if (!res.ok) throw new PdfFetchError(res.status);
      return res.blob();
    })
    .then((blob) => URL.createObjectURL(blob));
  cache.set(cacheKey, p);
  evictIfNeeded();
  p.catch(() => {
    if (cache.get(cacheKey) === p) cache.delete(cacheKey);
  });
  return p;
}

// One source object per document: react-pdf reloads (cancelling the request
// in flight and starting over) whenever `file` changes identity, so the same
// paper must always be handed the same object.
const streamSources = new Map<string, { url: string }>();

/** What pdf.js opens to stream a document by Range from the server. */
export function pdfStreamSource(docId: string): { url: string } {
  let src = streamSources.get(docId);
  if (!src) {
    src = { url: `/api/documents/${encodeURIComponent(docId)}/view` };
    streamSources.set(docId, src);
  }
  return src;
}

/** The cached object URL for a document, if one is held or on its way. */
export function peekPdfObjectUrl(docId: string): Promise<string> | undefined {
  return cache.get(docId);
}

/**
 * Keep the bytes of a PDF that was streamed rather than fetched whole (the
 * viewer's cold open), so the reading overlay and the next open reuse them
 * instead of downloading the file again.
 */
export function putPdfBytes(docId: string, bytes: Uint8Array): Promise<string> {
  const existing = cache.get(docId);
  if (existing) return existing;
  const url = URL.createObjectURL(new Blob([bytes as BlobPart], { type: "application/pdf" }));
  const p = Promise.resolve(url);
  cache.set(docId, p);
  evictIfNeeded();
  return p;
}

/** Fire-and-forget background fetch so the PDF is instant when opened. */
export function preloadPdf(docId: string): void {
  if (!docId) return;
  getPdfObjectUrl(docId).catch(() => {});
}
