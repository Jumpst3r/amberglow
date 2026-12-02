import type { CslItem } from "../lib/csl";
import type { Retraction } from "../types/library";

/** A preprint's published version, as the library's background pass found it in DBLP. */
export interface PublishedVersion {
  dblp_rec: string;
  venue: string;
  year: string;
}

/**
 * What the pane warns about when a paper is cited: an editorial notice
 * (retraction, withdrawal, expression of concern), or a published version of
 * a preprint. Found by the library's background passes; read-only here.
 */
export interface PaperNotice {
  retraction?: Retraction;
  published_version?: PublishedVersion;
}

/** Notices learned from one answer, by document id; null clears an old one. */
export type NoticeUpdate = Record<string, PaperNotice | null>;

function noticeOf(n: PaperNotice): PaperNotice | null {
  const out: PaperNotice = {};
  if (n.retraction?.status) out.retraction = n.retraction;
  if (n.published_version?.dblp_rec) out.published_version = n.published_version;
  return out.retraction || out.published_version ? out : null;
}

export interface SearchHit {
  id: string;
  description: string;
  authors: string;
  venue: string;
  pub_year: string;
  doi?: string;
  retraction?: Retraction;
  published_version?: PublishedVersion;
}

export interface CitationApi {
  search(query: string, limit?: number): Promise<SearchHit[]>;
  /** Every paper's bibliographic fields, newest first, for searching as one
   *  types. `truncated` when the library is larger than one answer carries. */
  index(): Promise<{ entries: SearchHit[]; truncated: boolean }>;
  /** The papers added to the library most recently, for an empty search box. */
  recent(limit?: number): Promise<SearchHit[]>;
  /** CSL-JSON by document id; ids the key cannot read come back in `missing`. */
  fetchCsl(ids: string[]): Promise<{ items: Record<string, CslItem>; missing: string[] }>;
  /** Revokes the key itself, so a disconnected pane leaves nothing usable behind. */
  revoke(): Promise<void>;
}

/** The key was refused: expired, revoked, or not an add-in key. */
export class AuthError extends Error {}

/** A request failed in a way the person can act on; the message says how. */
export class ApiError extends Error {}

// The server's cap on one CSL request.
const BATCH = 500;

/** What to tell the person about a failed request. */
export function describeFailure(status: number | "offline"): string {
  if (status === "offline") return "Can't reach Amberglow. Check your connection and try again.";
  if (status === 429) return "Too many requests. Wait a moment and try again.";
  if (status === 413) return "That's more than one request can carry. Try fewer papers at once.";
  if (status >= 500) return "Amberglow had a problem answering. Try again in a minute.";
  return `The request failed (HTTP ${status}).`;
}

/**
 * `onNotices` hears every retraction and published version the answers carry
 * (the library index and the CSL of cited papers), so the pane can warn
 * wherever a paper shows.
 */
export function createApi(token: string, base = "", onNotices?: (update: NoticeUpdate) => void): CitationApi {
  const call = async (path: string, init?: RequestInit) => {
    let res: Response;
    try {
      res = await fetch(base + path, {
        ...init,
        // The add-ins run framed inside Word and Google Docs, where the app's
        // session cookie is never sent; the key is the only credential.
        credentials: "omit",
        headers: { ...init?.headers, Authorization: `Bearer ${token}` },
      });
    } catch {
      throw new ApiError(describeFailure("offline"));
    }
    if (res.status === 401 || res.status === 403) throw new AuthError(`HTTP ${res.status}`);
    if (!res.ok) throw new ApiError(describeFailure(res.status));
    return res.status === 204 ? null : res.json();
  };

  return {
    async search(query, limit = 20) {
      const q = query.trim();
      if (!q) return [];
      const data = await call(`/api/user/search?limit=${limit}&q=${encodeURIComponent(q)}`);
      return (data.hits ?? []) as SearchHit[];
    },

    async index() {
      const data = await call("/api/user/citations/index");
      const entries = (data.entries ?? []) as SearchHit[];
      onNotices?.(Object.fromEntries(entries.map((e) => [e.id, noticeOf(e)])));
      return { entries, truncated: Boolean(data.truncated) };
    },

    async recent(limit = 10) {
      const data = await call(`/api/user/citations/recent?limit=${limit}`);
      return (data.hits ?? []) as SearchHit[];
    },

    async fetchCsl(ids) {
      const items: Record<string, CslItem> = {};
      const missing: string[] = [];
      for (let i = 0; i < ids.length; i += BATCH) {
        const data = await call("/api/user/citations/csl", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ ids: ids.slice(i, i + BATCH) }),
        });
        const update: NoticeUpdate = {};
        for (const entry of data.items as ({ doc_id: string; csl: CslItem } & PaperNotice)[]) {
          // The document id, not the cite key, is what a citation points at:
          // it survives the owner renaming a key.
          items[entry.doc_id] = { ...entry.csl, id: entry.doc_id };
          update[entry.doc_id] = noticeOf(entry);
        }
        onNotices?.(update);
        missing.push(...(data.missing as string[]));
      }
      return { items, missing };
    },

    async revoke() {
      await call("/api/user/addin-key", { method: "DELETE" });
    },
  };
}
