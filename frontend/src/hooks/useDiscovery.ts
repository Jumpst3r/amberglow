import { useCallback, useEffect, useRef, useState } from "react";
import { authFetch } from "../lib/authFetch";
import {
  emptyDiscovery,
  restorePaper,
  withoutPaper,
  type DiscoveryCollection,
  type DiscoveryHandledItem,
  type DiscoveryItem,
  type DiscoveryResponse,
  type DiscoveryVerdict,
} from "../lib/discovery";

/**
 * Loads the collections discovery can be run over — the first step of the
 * surface, before any feed exists.
 *
 * It is deliberately cheap: counts only, no upstream calls and no model, so the
 * picker paints immediately and the expensive work happens once the reader has
 * chosen a collection to spend it on.
 */
export function useDiscoveryCollections() {
  const [collections, setCollections] = useState<DiscoveryCollection[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const generation = useRef(0);

  const load = useCallback(async () => {
    const gen = ++generation.current;
    setLoading(true);
    setError(null);
    try {
      const r = await authFetch("/api/user/discovery-collections", { credentials: "include" });
      if (!r.ok) throw new Error(`Collections failed (${r.status})`);
      const data = (await r.json()) as { collections?: DiscoveryCollection[] };
      if (gen !== generation.current) return;
      setCollections(data.collections ?? []);
    } catch {
      if (gen !== generation.current) return;
      setCollections([]);
      setError("Couldn't load your collections.");
    } finally {
      if (gen === generation.current) setLoading(false);
    }
  }, []);

  // Guarded so React's development double-mount does not fire the fetch twice.
  // An explicit reload() is unaffected: the guard is on the mount effect, not
  // on the loader.
  const started = useRef(false);
  useEffect(() => {
    if (started.current) return;
    started.current = true;
    void load();
  }, [load]);

  return { collections, loading, error, reload: load };
}

/** How often the page asks whether a queued ranking pass has landed. */
const RANK_POLL_MS = 4000;

/**
 * How long to keep asking before giving up on a queued pass.
 *
 * A pass that has not landed by now is one the worker is retrying on its own
 * backoff, or one nothing is draining. Either way it will be there on the next
 * visit, and the reader is better served by the deterministic feed and a note
 * than by a spinner that runs all afternoon.
 */
const RANK_POLL_LIMIT_MS = 4 * 60 * 1000;

/**
 * Loads one collection's discovery feed, in the two stages the backend serves
 * it in.
 *
 * The first request returns the deterministic ranking immediately — it makes no
 * upstream calls, so the page is useful the moment it paints. The second picks
 * up the LLM pass, which rewrites the ordering and attaches the one-line case
 * for each recommendation.
 *
 * Neither request waits for the model. Ranking runs as a scheduled background
 * job on the server, so most visits find it already done and the second stage
 * is one more cheap read. When there is no ranking yet the server queues one
 * and says so, and this hook checks back every few seconds until it lands —
 * which keeps the cost of a cold collection off the request the reader is
 * sitting in front of.
 *
 * The second stage is strictly additive. If it fails, is slow, or the model is
 * unavailable, the first stage's feed is what the user keeps.
 *
 * It is also never allowed to reorder the page underneath someone. The feed a
 * reader is looking at is a list they are half way through reading, and a
 * silent reshuffle 30 seconds in loses their place. So while the page reports
 * itself busy — a paper open, a search typed, a page turned — a finished
 * ranking is parked in `pending` and the reader applies it when they are ready.
 * A ranking the reader asked for by hand always lands immediately: they are
 * watching for it.
 *
 * `collection` is the collection's own name; "" is the unfiled bucket, which is
 * a real collection here and not an absent one. Changing it reloads from
 * scratch: two collections are two separate questions and share no state.
 *
 * The hook also owns the reader's answers. Hiding a paper or sending it to the
 * library takes it out of the feed at once — a row that lingers after being
 * acted on is the surface failing to acknowledge the click — and the server is
 * told afterwards. Because a ranking already in flight was built from a feed
 * that still contained those papers, every response is filtered through the
 * answers given since, or a slow ranking would quietly put them all back.
 */
export function useDiscovery(collection: string) {
  const [data, setData] = useState<DiscoveryResponse>(emptyDiscovery);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [ranking, setRanking] = useState(false);
  const [rankError, setRankError] = useState<string | null>(null);
  /** When the in-flight ranking started, for "this is taking a while" wording. */
  const [rankingSince, setRankingSince] = useState<number | null>(null);
  /** A finished ranking held back because the reader was mid-task. */
  const [pending, setPending] = useState<DiscoveryResponse | null>(null);

  // A load generation counter: a response from a superseded request (a reload
  // fired while one was in flight, or a switch to another collection) must not
  // overwrite newer data.
  const generation = useRef(0);

  // Whether swapping the feed right now would move something the reader is
  // using. A ref, not state: it changes on every keystroke and nothing renders
  // from it.
  const holdRef = useRef(false);
  const setHold = useCallback((hold: boolean) => { holdRef.current = hold; }, []);

  // Papers answered for during this visit, lower-cased. A request already in
  // flight when the answer was given was built from a feed that still held
  // them, so every response is strained through this before it is shown.
  const answeredRef = useRef<Set<string>>(new Set());
  /** The last verdict, kept whole so one click can put the paper back. */
  const [lastVerdict, setLastVerdict] = useState<TakenVerdict | null>(null);
  const [verdictError, setVerdictError] = useState<string | null>(null);

  const prune = useCallback((resp: DiscoveryResponse): DiscoveryResponse => {
    if (answeredRef.current.size === 0) return resp;
    const kept = resp.items.filter((it) => !answeredRef.current.has(it.doi.toLowerCase()));
    return kept.length === resp.items.length ? resp : { ...resp, items: kept };
  }, []);

  const query = `?collection=${encodeURIComponent(collection)}`;

  /**
   * Pick up this collection's ranking, waiting on a queued pass if there is
   * one.
   *
   * The first call tells the server the reader wants a ranking for this
   * collection now; it returns at once, either with the cached one or with a
   * pass queued. While a pass is pending the hook re-asks on a timer, and only
   * the response that ends the wait is put on the page — the ones in between
   * carry the ranking the page is already showing, and swapping it in
   * repeatedly would be motion without news.
   */
  const requestInsights = useCallback(async (force: boolean) => {
    const gen = generation.current;
    const startedAt = Date.now();
    setRanking(true);
    setRankingSince(startedAt);
    setRankError(null);
    setPending(null);
    try {
      let first = true;
      for (;;) {
        const useRefresh = force && first;
        const path = useRefresh
          ? "/api/user/discovery-insights/refresh"
          : "/api/user/discovery-insights";
        const r = await authFetch(path + query, {
          method: useRefresh ? "POST" : "GET",
          credentials: "include",
        });
        first = false;
        if (!r.ok) throw new Error(`Ranking failed (${r.status})`);
        const next = (await r.json()) as DiscoveryResponse;
        if (gen !== generation.current) return;

        if (next.ranking_pending) {
          if (Date.now() - startedAt >= RANK_POLL_LIMIT_MS) {
            setRankError(
              "Recommendations are still being prepared."
            );
            return;
          }
          await new Promise((resolve) => setTimeout(resolve, RANK_POLL_MS));
          if (gen !== generation.current) return;
          continue;
        }

        // A hand-asked ranking is what the reader is waiting for, so it lands
        // whatever else they have open.
        if (holdRef.current && !force) setPending(prune(next));
        else setData(prune(next));
        if (next.ranking_error) setRankError(next.ranking_error);
        return;
      }
    } catch {
      if (gen !== generation.current) return;
      setRankError("Couldn't rank these recommendations. The citation ordering below still applies.");
    } finally {
      if (gen === generation.current) { setRanking(false); setRankingSince(null); }
    }
  }, [query, prune]);

  const load = useCallback(async () => {
    const gen = ++generation.current;
    setLoading(true);
    setError(null);
    setRankError(null);
    setPending(null);
    setLastVerdict(null);
    setVerdictError(null);
    try {
      const r = await authFetch("/api/user/discovered-papers" + query, { credentials: "include" });
      if (r.status === 404) throw new Error("missing");
      if (!r.ok) throw new Error(`Discovery failed (${r.status})`);
      const base = prune((await r.json()) as DiscoveryResponse);
      if (gen !== generation.current) return;
      setData(base);
      setLoading(false);
      // A cached ranking that still matches the candidate set comes back with
      // the first response, and usually one does — the scheduler will have
      // produced it long before this visit. The second call is for the two
      // cases it cannot cover: no ranking yet (ask for one and wait), and a
      // ranking with a scheduled pass already queued behind it (wait for the
      // newer answer while reading the older one).
      if (base.items.length > 0 && (!base.ranked || base.ranking_pending)) {
        void requestInsights(false);
      }
    } catch (e) {
      if (gen !== generation.current) return;
      setData(emptyDiscovery);
      setError(
        e instanceof Error && e.message === "missing"
          ? "That collection isn't in your library any more."
          : "Couldn't load these discoveries."
      );
      setLoading(false);
    }
  }, [query, prune, requestInsights]);

  // Loads once per collection. The collection is the key rather than a bare
  // "have I started" flag so a hook kept alive across a change still reloads —
  // leaving one collection's feed on screen while another is chosen would be
  // the mixing this surface exists to prevent — while React's development
  // double-mount still only fetches once.
  const loadedFor = useRef<string | null>(null);
  useEffect(() => {
    if (loadedFor.current === collection) return;
    loadedFor.current = collection;
    void load();
  }, [collection, load]);

  const applyPending = useCallback(() => {
    setPending((p) => { if (p) setData(p); return null; });
  }, []);

  /**
   * Take the reader's answer on one paper: hide it, or record that it has been
   * sent to the library.
   *
   * The two answers leave the page differently, because they mean different
   * things to someone watching it. Hiding is a rejection, so the row goes at
   * once — a row that sits there after being dismissed is the surface failing
   * to acknowledge the click — and the server is told afterwards. Sending a
   * paper to the library is not a rejection: the reader wants to see that it
   * worked, so the row stays put wearing its "queued" badge for the rest of
   * the visit and only stops being recommended on the next load, by which
   * time it is on its way in.
   *
   * A hide that the server refuses puts the paper back exactly where it was
   * and says so, which is the honest outcome and the only one the reader can
   * act on.
   */
  const answer = useCallback(async (item: DiscoveryItem, state: DiscoveryVerdict) => {
    const key = item.doi.toLowerCase();
    if (answeredRef.current.has(key)) return;

    const hide = state === "hidden";
    const at = data.items.findIndex((it) => it.doi.toLowerCase() === key);
    setVerdictError(null);
    if (hide) {
      answeredRef.current.add(key);
      setLastVerdict({ item, at: at < 0 ? 0 : at, state });
      setData((d) => withoutPaper(d, key));
    }

    try {
      const r = await authFetch("/api/user/discovery-feedback", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ collection, doi: item.doi, state, title: item.title }),
      });
      if (!r.ok) throw new Error(`Feedback failed (${r.status})`);
      const { handled } = (await r.json()) as { handled: number };
      setData((d) => ({ ...d, handled }));
    } catch {
      if (!hide) return; // The import still happened; only the note failed.
      answeredRef.current.delete(key);
      setLastVerdict(null);
      setVerdictError("Couldn't hide that paper.");
      setData((d) => restorePaper(d, item, at));
    }
  }, [collection, data.items]);

  /**
   * Undo a verdict, wherever it was given: the bar under the toolbar, or the
   * list of everything answered for so far.
   *
   * `item` is what the caller can put back on the page. The undo bar has the
   * whole row and its old position; the handled list has only a DOI and a
   * title, so it reloads instead — a paper returning from that list has to
   * find its place in the ranking again, and it is worth the round trip to put
   * it in the right one.
   */
  const clearLastVerdict = useCallback(() => setLastVerdict(null), []);

  const undo = useCallback(async (doi: string, item?: DiscoveryItem, at?: number) => {
    const key = doi.toLowerCase();
    answeredRef.current.delete(key);
    setVerdictError(null);
    setLastVerdict((v) => (v && v.item.doi.toLowerCase() === key ? null : v));
    if (item) setData((d) => restorePaper(d, item, at ?? 0));

    try {
      const r = await authFetch(
        `/api/user/discovery-feedback${query}&doi=${encodeURIComponent(doi)}`,
        { method: "DELETE", credentials: "include" }
      );
      if (!r.ok) throw new Error(`Undo failed (${r.status})`);
      const { handled } = (await r.json()) as { handled: number };
      setData((d) => ({ ...d, handled }));
      if (!item) void load();
    } catch {
      setVerdictError("Couldn't undo that.");
      void load();
    }
  }, [query, load]);

  return {
    data,
    /** The first-stage fetch is in flight; the page shows skeletons. */
    loading,
    /** The first stage failed; nothing can be shown.  */
    error,
    /** The LLM pass is running over an already-rendered feed. */
    ranking,
    /** Epoch ms the running pass started, or null when none is running. */
    rankingSince,
    /** The LLM pass failed; the deterministic feed still stands. */
    rankError,
    /** A finished ranking waiting for the reader to take it. */
    pending,
    /** Swap the held ranking in. */
    applyPending,
    /** Tell the hook whether a swap would disturb the reader right now. */
    setHold,
    /** Refetch everything from scratch. */
    reload: load,
    /** Force a fresh LLM ranking, ignoring the cache. */
    regenerate: () => requestInsights(true),
    /** Hide a paper, or record that it has been sent to the library. */
    answer,
    /** Put a paper back into the feed. */
    undo,
    /** The last verdict, offered back as one click of undo. */
    lastVerdict,
    /** Dismiss the undo offer without taking it. Stable, because the offer
     *  times itself out against this identity. */
    clearLastVerdict,
    /** A verdict the server refused; the feed is unchanged. */
    verdictError,
  };
}

/** One answer the reader gave, with everything needed to take it back. */
export interface TakenVerdict {
  item: DiscoveryItem;
  /** Where the row was, so undo returns it to its place rather than the top. */
  at: number;
  state: DiscoveryVerdict;
}

/**
 * Loads the papers already answered for in one collection, so they can be
 * taken back.
 *
 * It is fetched only when the reader opens the list. A count comes back with
 * the feed itself, and until they act on it the titles behind that count are
 * not worth a request.
 */
export function useHandledDiscoveries(collection: string) {
  const [items, setItems] = useState<DiscoveryHandledItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(false);

  const generation = useRef(0);

  const load = useCallback(async () => {
    const gen = ++generation.current;
    setLoading(true);
    setError(false);
    try {
      const r = await authFetch(
        `/api/user/discovery-feedback?collection=${encodeURIComponent(collection)}`,
        { credentials: "include" }
      );
      if (!r.ok) throw new Error(`Handled list failed (${r.status})`);
      const data = (await r.json()) as { items?: DiscoveryHandledItem[] };
      if (gen !== generation.current) return;
      setItems(data.items ?? []);
    } catch {
      if (gen !== generation.current) return;
      setItems([]);
      setError(true);
    } finally {
      if (gen === generation.current) setLoading(false);
    }
  }, [collection]);

  /** Drop a row locally, so an undo does not have to wait for a refetch. */
  const forget = useCallback((doi: string) => {
    const key = doi.toLowerCase();
    setItems((list) => list.filter((it) => it.doi.toLowerCase() !== key));
  }, []);

  return { items, loading, error, load, forget };
}

/**
 * Kicks off the server-side backfill that fetches citing papers for accessible
 * documents that have none cached yet — most importantly papers in shared
 * collections, whose owner's citation job may never have run for them.
 *
 * It polls until the pass reports done and calls `onFilled` when the pass
 * actually changed something, so the picker refreshes without the user having
 * to guess that more data arrived. Runs once per mount.
 */
export function useCitingPapersBackfill(onFilled: () => void) {
  const started = useRef(false);
  const [running, setRunning] = useState(false);

  useEffect(() => {
    if (started.current) return;
    started.current = true;
    let cancelled = false;

    const pollUntilDone = async () => {
      for (let i = 0; i < 30 && !cancelled; i++) {
        await new Promise((r) => setTimeout(r, 4000));
        if (cancelled) return;
        try {
          const res = await authFetch("/api/user/citing-papers-backfill-job", { credentials: "include" });
          const data = await res.json();
          if (["done", "skipped", "error", "idle"].includes(data?.status)) {
            // Reload when the pass found new citing papers, repaired missing
            // titles or filled citation counts — each changes what a
            // collection shows, and counts change its order too.
            const changed =
              Number(data?.extra?.docs_filled ?? 0) > 0 ||
              Number(data?.extra?.titles_healed ?? 0) > 0 ||
              Number(data?.extra?.counts_refreshed ?? 0) > 0;
            if (!cancelled) {
              setRunning(false);
              if (changed) onFilled();
            }
            return;
          }
        } catch {
          if (!cancelled) setRunning(false);
          return;
        }
      }
      if (!cancelled) setRunning(false);
    };

    setRunning(true);
    authFetch("/api/user/citing-papers-backfill", { method: "POST", credentials: "include" })
      .then(() => { if (!cancelled) void pollUntilDone(); })
      .catch(() => { if (!cancelled) setRunning(false); });

    return () => { cancelled = true; };
    // onFilled is captured once on purpose: the backfill is a one-shot pass and
    // re-running it whenever the callback identity changes would restart it on
    // every render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  return running;
}
