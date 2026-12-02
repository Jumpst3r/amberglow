import { useCallback, useEffect, useState } from "react";
import { authFetch } from "../lib/authFetch";

/** A topic the reader watches for one collection. */
export interface TopicWatch {
  id: number;
  /** The collection its matches are offered in; "" is the unfiled bucket. */
  collection: string;
  query: string;
  created_at: string;
  checked_at?: string;
  paused: boolean;
  last_error?: string;
  /** Current matches that can reach the feed. */
  matches: number;
}

interface Payload {
  watches: TopicWatch[];
}

/** The limits the server enforces, mirrored for the form. */
export const WATCH_QUERY_MIN = 3;
export const WATCH_QUERY_MAX = 200;
export const MAX_TOPIC_WATCHES = 20;

/** Cleans a typed topic the way the server does, "" when out of bounds. */
export function cleanWatchQuery(q: string): string {
  const t = q.replace(/\s+/g, " ").trim().replace(/^["'“”‘’]+|["'“”‘’]+$/g, "").trim();
  const n = [...t].length;
  return n < WATCH_QUERY_MIN || n > WATCH_QUERY_MAX ? "" : t;
}

async function errorOf(r: Response, fallback: string): Promise<Error> {
  const body = (await r.json().catch(() => ({}))) as { error?: string };
  return new Error(body.error || fallback);
}

/**
 * The reader's topic watches. Every write returns the whole list, so there
 * is nothing to reconcile; a watch is looked up as it is made, so its matches
 * are in the feed when the write comes back.
 */
export function useTopicWatches() {
  const [watches, setWatches] = useState<TopicWatch[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const take = (p: Payload) => setWatches(p.watches ?? []);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const r = await authFetch("/api/user/discovery-watches", { credentials: "include" });
      if (!r.ok) throw new Error(String(r.status));
      take((await r.json()) as Payload);
      setError(null);
    } catch {
      setError("Couldn't load your topic watches.");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const create = useCallback(async (collection: string, query: string) => {
    const r = await authFetch("/api/user/discovery-watches", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ collection, query }),
    });
    if (!r.ok) throw await errorOf(r, "Couldn't watch that topic.");
    take((await r.json()) as Payload);
  }, []);

  const update = useCallback(async (id: number, patch: { query?: string; paused?: boolean }) => {
    const r = await authFetch(`/api/user/discovery-watches/${id}`, {
      method: "PATCH",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(patch),
    });
    if (!r.ok) throw await errorOf(r, "Couldn't update that watch.");
    take((await r.json()) as Payload);
  }, []);

  const remove = useCallback(async (id: number) => {
    const r = await authFetch(`/api/user/discovery-watches/${id}`, { method: "DELETE", credentials: "include" });
    if (!r.ok) throw await errorOf(r, "Couldn't stop watching.");
    take((await r.json()) as Payload);
  }, []);

  return { watches, loading, error, create, update, remove, reload: load };
}

/** Suggested queries for one collection, fetched when asked for. */
export async function fetchWatchSuggestions(collection: string): Promise<string[]> {
  const r = await authFetch(`/api/user/discovery-watch-suggestions?collection=${encodeURIComponent(collection)}`, {
    credentials: "include",
  });
  if (!r.ok) return [];
  const body = (await r.json().catch(() => ({}))) as { queries?: string[] };
  return Array.isArray(body.queries) ? body.queries : [];
}
