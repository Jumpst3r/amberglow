import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { authFetch } from "../lib/authFetch";
import { useUserEvents } from "../lib/userEvents";
import { importDiscoveredPaper, type UnpaywallState } from "../lib/discoveredImport";
import { isWithinCollection, onDiscoveryExclusions, setDiscoveryExcluded } from "../lib/discoveryExclusions";
import { cachedPicks, hydratePicks, rememberPicks } from "../lib/picksCache";
import {
  announceLibraryPicksPref,
  libraryPicksUrl,
  onLibraryPicksPref,
  pickKey,
  pickScopeKey,
  unreportedToday,
  type LibraryPick,
  type LibraryPicksResponse,
  type PickScope,
} from "../lib/libraryPicks";

/** How long a page must have been hidden before coming back to it counts as a
 *  new visit, for picks that changed while it was away. */
const REVISIT_AFTER_MS = 10 * 60 * 1000;

/** Longest a row says "Adding" while its paper is on its way. */
const QUEUED_FOR_MS = 60 * 1000;

/** How many picks each shelf showed last time, so the strip can hold their
 *  place while it loads rather than pushing the papers down a second later. */
const LAST_COUNT_KEY = "lib-picks-last-count";
const ANY_SCOPE = "_last";

function readLastCount(key: string): number {
  try {
    const raw = window.localStorage.getItem(LAST_COUNT_KEY);
    if (!raw) return 0;
    const counts = JSON.parse(raw) as Record<string, number>;
    const n = key in counts ? counts[key] : counts[ANY_SCOPE];
    return typeof n === "number" && n > 0 ? Math.min(n, 10) : 0;
  } catch {
    return 0;
  }
}

function writeLastCount(key: string, n: number) {
  try {
    const raw = window.localStorage.getItem(LAST_COUNT_KEY);
    const counts = (raw ? JSON.parse(raw) : {}) as Record<string, number>;
    counts[key] = n;
    counts[ANY_SCOPE] = n;
    window.localStorage.setItem(LAST_COUNT_KEY, JSON.stringify(counts));
  } catch {
    // A per-browser nicety: without it the strip just appears when it lands.
  }
}

interface LibraryPicksApi {
  /** null until the server has answered once. */
  enabled: boolean | null;
  /** The picks on screen, minus the ones answered this session. */
  items: LibraryPick[];
  /** While this shelf's picks are on their way: how many rows to hold for
   *  them (what the shelf showed last time). 0 when none are expected. */
  loadingCount: number;
  /** Picks the reader added and whose import is on its way. */
  queued: Map<string, string>;
  /** Take a pick off the strip and the Discover feed. Resolves to an undo. */
  dismiss: (pick: LibraryPick) => () => void;
  /** Import a pick in one press. A paper that needs the reader's hands (no
   *  open copy, a restrictive licence) comes back un-queued so the caller can
   *  open its pane instead. */
  add: (pick: LibraryPick) => Promise<UnpaywallState>;
  /** The pane's own import went through. */
  noteImported: (pick: LibraryPick) => void;
  /** The reader's switch for the whole strip. */
  setEnabled: (on: boolean) => Promise<boolean>;
  /** Take a collection, and what is nested in it, out of discovery, or put it
   *  back. Resolves to whether that was saved. */
  setExcluded: (collection: string, excluded: boolean) => Promise<boolean>;
  /** These picks were on screen. */
  reportSeen: (picks: LibraryPick[]) => void;
  /** A paper with this DOI arrived in the library: its pick is done. */
  resolveArrived: (doi: string) => void;
  /** These picks are in the library now, imported some other way than from
   *  the strip: take them off and fetch what takes their place. */
  noteHeld: (picks: LibraryPick[]) => void;
}

async function sendFeedback(pick: LibraryPick, state: "hidden" | "saved"): Promise<void> {
  const r = await authFetch("/api/user/discovery-feedback", {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ collection: pick.collection, doi: pick.doi, state, title: pick.title }),
  });
  if (!r.ok) throw new Error(`Feedback failed (${r.status})`);
}

/**
 * The library's strip of discovery picks for one shelf.
 *
 * A shelf the reader has seen before shows its last picks at once (from
 * lib/picksCache, this tab's or the last visit's), while the current ones
 * are fetched; the strip animates any that changed (LibraryPicksSection).
 * Otherwise the strip does not change under the reader: a ranking that
 * finishes while the library is open marks it stale, and the new picks are
 * fetched on the next visit (a change of shelf or tab, or coming back to a
 * browser tab hidden for a while), not swapped in beneath the cursor.
 */
export function useLibraryPicks(scope: PickScope | null): LibraryPicksApi {
  const [enabled, setEnabledState] = useState<boolean | null>(() => cachedPicks(pickScopeKey(scope))?.enabled ?? null);
  const [byScope, setByScope] = useState<{ key: string; items: LibraryPick[] }>(() => {
    const k = pickScopeKey(scope);
    const cached = cachedPicks(k);
    return cached ? { key: k, items: cached.items } : { key: "", items: [] };
  });
  // The shelf whose fetch last finished, answered or not: a failed fetch must
  // not leave placeholders up for good.
  const [settledKey, setSettledKey] = useState("");
  // Answers given this session. The server forgets them too, but a strip it
  // cached a moment before the answer must not bring the paper back.
  const [answered, setAnswered] = useState<Set<string>>(() => new Set());
  const [queued, setQueued] = useState<Map<string, string>>(() => new Map());
  const stale = useRef(false);
  // The last answer said a ranking pass is on its way for this shelf.
  const pending = useRef(false);
  const hiddenAt = useRef<number | null>(null);
  const generation = useRef(0);

  const key = pickScopeKey(scope);
  const scopeRef = useRef(scope);
  scopeRef.current = scope;

  const load = useCallback(async () => {
    const s = scopeRef.current;
    if (!s) return;
    const gen = ++generation.current;
    const k = pickScopeKey(s);
    try {
      const r = await authFetch(libraryPicksUrl(s), { credentials: "include" });
      if (!r.ok) return;
      const body = (await r.json()) as LibraryPicksResponse;
      if (gen !== generation.current) return;
      stale.current = false;
      pending.current = !!body.pending;
      const got = Array.isArray(body.items) ? body.items : [];
      setEnabledState(body.enabled);
      setByScope({ key: k, items: got });
      rememberPicks(k, { enabled: !!body.enabled, items: got });
      writeLastCount(k, body.enabled ? got.length : 0);
    } catch {
      // The strip is an extra: a failed fetch shows none, quietly.
    } finally {
      if (gen === generation.current) setSettledKey(k);
    }
  }, []);

  // A new shelf is a new visit: what it showed last time, at once, then
  // what it shows now.
  useEffect(() => {
    if (!key) return;
    const show = () => {
      const cached = cachedPicks(key);
      // Read back late, the reader may be on another shelf by now.
      if (!cached || pickScopeKey(scopeRef.current) !== key) return;
      setByScope((cur) => (cur.key === key ? cur : { key, items: cached.items }));
      setEnabledState((cur) => cur ?? cached.enabled);
    };
    show();
    // The copy kept between visits, if this tab has none yet; a fetch that
    // lands first is kept (setByScope above leaves a current shelf alone).
    if (!cachedPicks(key)) void hydratePicks().then(show);
    void load();
  }, [key, load]);

  // A strip with picks on it is not changed under the reader: the new ones
  // wait for the next visit. One left empty while its ranking was redone (the
  // start of a week, when the feed has turned over) has nothing to disturb, so
  // it fills as soon as the pass lands.
  const shownRef = useRef(0);
  useUserEvents({
    discoveryPicks: () => {
      if (pending.current && shownRef.current === 0) void load();
      else stale.current = true;
    },
  });

  // The switch changed elsewhere (Settings): follow it.
  useEffect(() => onLibraryPicksPref((on) => {
    setEnabledState(on);
    if (on) void load();
  }), [load]);

  // A collection went out of discovery or came back, here or in Settings: its
  // picks go at once, and what this shelf shows now is fetched.
  useEffect(() => onDiscoveryExclusions((excluded) => {
    setByScope((cur) => ({
      ...cur,
      items: cur.items.filter((p) => !excluded.some((root) => isWithinCollection(p.collection, root))),
    }));
    void load();
  }), [load]);

  useEffect(() => {
    const onVisibility = () => {
      if (document.visibilityState === "hidden") {
        hiddenAt.current = Date.now();
        return;
      }
      const away = hiddenAt.current === null ? 0 : Date.now() - hiddenAt.current;
      hiddenAt.current = null;
      if (stale.current || away >= REVISIT_AFTER_MS) void load();
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [load]);

  const items = useMemo(() => {
    if (!key || byScope.key !== key || enabled === false) return [];
    return byScope.items.filter((p) => !answered.has(pickKey(p)) || queued.has(pickKey(p)));
  }, [key, byScope, enabled, answered, queued]);

  shownRef.current = items.length;

  const expected = useMemo(() => readLastCount(key), [key]);
  const loadingCount = key && settledKey !== key && byScope.key !== key && enabled !== false ? expected : 0;

  const markAnswered = useCallback((pick: LibraryPick, on: boolean) => {
    setAnswered((prev) => {
      const next = new Set(prev);
      if (on) next.add(pickKey(pick)); else next.delete(pickKey(pick));
      return next;
    });
  }, []);

  const dismiss = useCallback((pick: LibraryPick) => {
    markAnswered(pick, true);
    let undone = false;
    const sent = sendFeedback(pick, "hidden").catch(() => {
      // Not recorded: put it back rather than pretend.
      if (!undone) markAnswered(pick, false);
    });
    return () => {
      undone = true;
      markAnswered(pick, false);
      void sent.then(() => authFetch(
        `/api/user/discovery-feedback?collection=${encodeURIComponent(pick.collection)}&doi=${encodeURIComponent(pick.doi)}`,
        { method: "DELETE", credentials: "include" },
      )).catch(() => undefined);
    };
  }, [markAnswered]);

  const noteImported = useCallback((pick: LibraryPick) => {
    markAnswered(pick, true);
    setQueued((prev) => new Map(prev).set(pickKey(pick), pick.collection));
    // An import that never lands (a failed job) must not leave the row saying
    // "Adding" for good; the job tray says what happened to it.
    window.setTimeout(() => {
      setQueued((prev) => {
        if (!prev.has(pickKey(pick))) return prev;
        const next = new Map(prev);
        next.delete(pickKey(pick));
        return next;
      });
    }, QUEUED_FOR_MS);
    // The import is what matters; the note only keeps the paper off the feed.
    void sendFeedback(pick, "saved").catch(() => undefined);
  }, [markAnswered]);

  const add = useCallback(async (pick: LibraryPick) => {
    const result = await importDiscoveredPaper({
      doi: pick.doi,
      title: pick.title,
      authors: pick.authors,
      year: pick.pub_year || undefined,
      collection: pick.collection,
    });
    if (result.status === "done") noteImported(pick);
    return result;
  }, [noteImported]);

  const resolveArrived = useCallback((doi: string) => {
    const k = doi.toLowerCase();
    setQueued((prev) => {
      if (!prev.has(k)) return prev;
      const next = new Map(prev);
      next.delete(k);
      return next;
    });
    // The paper is in: the next pick, if there is one, takes its row. The
    // server leaves out what the reader holds, so this cannot bring it back.
    void load();
  }, [load]);

  const noteHeld = useCallback((picks: LibraryPick[]) => {
    if (picks.length === 0) return;
    setAnswered((prev) => {
      const next = new Set(prev);
      for (const p of picks) next.add(pickKey(p));
      return next;
    });
    // Not "saved": nothing was answered from the feed. Having the paper is
    // what keeps it off both surfaces, and the server sees that for itself.
    void load();
  }, [load]);

  const setEnabled = useCallback(async (on: boolean) => {
    const prev = enabled;
    setEnabledState(on);
    try {
      const r = await authFetch("/api/user/preferences/library-picks", {
        method: "PUT",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ enabled: on }),
      });
      if (!r.ok) throw new Error(String(r.status));
      // Tells Settings, if it is open, and this hook's own listener reloads.
      announceLibraryPicksPref(on);
      return true;
    } catch {
      setEnabledState(prev);
      return false;
    }
  }, [enabled, load]);

  const setExcluded = useCallback(async (collection: string, excluded: boolean) => {
    try {
      // This hook's own listener updates the strip.
      await setDiscoveryExcluded(collection, excluded);
      return true;
    } catch {
      return false;
    }
  }, []);

  const reportSeen = useCallback((picks: LibraryPick[]) => {
    const dois = unreportedToday(picks.map((p) => p.doi));
    if (dois.length === 0) return;
    void authFetch("/api/user/library-picks/impressions", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ dois }),
    }).catch(() => undefined);
  }, []);

  return { enabled, items, loadingCount, queued, dismiss, add, noteImported, setEnabled, setExcluded, reportSeen, resolveArrived, noteHeld };
}
