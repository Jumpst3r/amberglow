import { useCallback, useEffect, useState } from "react";
import { authFetch } from "../lib/authFetch";
import { announceWatchlistChange } from "../lib/watchlistStore";

/** An author the reader follows, as OpenAlex identifies them. */
export interface FollowedAuthor {
  author_id: string;
  name: string;
  affiliation?: string;
  /** The collection the follow was made from; null when unscoped. */
  collection: string | null;
  created_at: string;
  checked_at?: string;
}

/** A recent work by a followed author that is not in the library. */
export interface FollowedAuthorWork {
  author_id: string;
  author_name: string;
  doi: string;
  title: string;
  authors: string;
  pub_year: string;
  pub_date: string;
  venue: string;
  cited_by: number;
  first_seen_at: string;
}

interface Payload {
  authors: FollowedAuthor[];
  works: FollowedAuthorWork[];
}

/**
 * The reader's followed authors and their recent works, for the surfaces
 * that offer a follow button (the author page, the library's search). Each
 * write returns the whole list, so there is nothing to reconcile, and tells
 * the watching page's copy (lib/watchlistStore) that it moved.
 */
export function useFollowedAuthors() {
  const [authors, setAuthors] = useState<FollowedAuthor[]>([]);
  const [works, setWorks] = useState<FollowedAuthorWork[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const take = (p: Payload) => {
    setAuthors(p.authors ?? []);
    setWorks(p.works ?? []);
  };

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const r = await authFetch("/api/user/discovery-authors", { credentials: "include" });
      if (!r.ok) throw new Error(String(r.status));
      take((await r.json()) as Payload);
      setError(null);
    } catch {
      setError("Couldn't load the authors you follow.");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const follow = useCallback(async (a: { author_id: string; name: string; affiliation?: string; collection?: string | null }) => {
    const r = await authFetch("/api/user/discovery-authors", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(a),
    });
    if (!r.ok) {
      const body = (await r.json().catch(() => ({}))) as { error?: string };
      throw new Error(body.error || "Couldn't follow this author.");
    }
    take((await r.json()) as Payload);
    announceWatchlistChange();
  }, []);

  const unfollow = useCallback(async (authorId: string) => {
    const r = await authFetch(`/api/user/discovery-authors/${encodeURIComponent(authorId)}`, {
      method: "DELETE",
      credentials: "include",
    });
    if (!r.ok) throw new Error("Couldn't unfollow this author.");
    take((await r.json()) as Payload);
    announceWatchlistChange();
  }, []);

  return { authors, works, loading, error, follow, unfollow, reload: load };
}
