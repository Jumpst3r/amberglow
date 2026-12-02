import { authFetch } from "./authFetch";

/**
 * A secret link serving one collection's BibTeX (or the whole library's) to
 * tools that can only fetch a plain URL — Overleaf's "From external URL".
 * `scope` is a collection id, "tag:<id>" for the papers carrying one tag,
 * or "__all" for the library.
 */
export interface BibFeed {
  id: string;
  collection_id: string;
  tag_id?: string;
  /** Server-relative path, e.g. /api/bib/<secret>.bib */
  path: string;
  created_at: string;
  last_used_at?: string | null;
}

const endpoint = (scope: string) => `/api/user/bib-feeds/${encodeURIComponent(scope)}`;

async function readFeed(res: Response): Promise<BibFeed> {
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return (await res.json()) as BibFeed;
}

/** The scope's current link, or null when none has been made. */
export async function getBibFeed(scope: string): Promise<BibFeed | null> {
  const res = await authFetch(endpoint(scope), { credentials: "include" });
  if (res.status === 404) return null;
  return readFeed(res);
}

/** Makes a link, replacing (and so killing) any existing one. */
export async function createBibFeed(scope: string): Promise<BibFeed> {
  return readFeed(await authFetch(endpoint(scope), { method: "POST", credentials: "include" }));
}

export async function deleteBibFeed(scope: string): Promise<void> {
  const res = await authFetch(endpoint(scope), { method: "DELETE", credentials: "include" });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
}

/**
 * The absolute URL to paste into Overleaf. The API is served from the app's
 * own origin, so the link is built against it.
 */
export function bibFeedUrl(feed: Pick<BibFeed, "path">, origin: string = window.location.origin): string {
  return new URL(feed.path, origin).toString();
}
