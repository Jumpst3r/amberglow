import { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import { fetchAICredits, onAICreditsChanged, onAICreditsRefused, type AICredits } from "../lib/aiCredits";
import { eventTouchesDocuments, useTrailingThrottle, useUserEvents } from "../lib/userEvents";
import { afterBoot } from "../lib/afterBoot";

/**
 * The signed-in reader's AI credits this month, kept roughly current.
 *
 * Credits go down when an answer or a paper chat finishes in this tab (the
 * window event in lib/aiCredits) and as imports finish in the worker (the
 * user event stream, folded into one read per interval). What those miss
 * shows on the next snapshot. The server's own figure is up to a minute old
 * anyway, so nothing here needs to be fresher than that.
 */
const JOB_REFRESH_INTERVAL_MS = 30_000;
const SNAPSHOT_RELOAD_AFTER_MS = 10_000;

export interface UseAICreditsResult {
  credits: AICredits | null;
  refresh: () => void;
}

/** One reading of the credits for the whole app (AICreditsProvider), so the
 *  sidebar, the composers and settings agree and poll once. */
export const AICreditsContext = createContext<UseAICreditsResult | null>(null);

const outside: UseAICreditsResult = { credits: null, refresh: () => {} };

/**
 * The reader's AI credits, from the app's AICreditsProvider. Outside it (a
 * public share page, an account not yet approved) there is no reading, and
 * nothing is gated on one.
 */
export function useAICredits(): UseAICreditsResult {
  return useContext(AICreditsContext) ?? outside;
}

/** The polling behind AICreditsProvider. */
export function useAICreditsSource(): UseAICreditsResult {
  const [credits, setCredits] = useState<AICredits | null>(null);

  const lastLoadRef = useRef(0);
  const refresh = useCallback(() => {
    lastLoadRef.current = Date.now();
    fetchAICredits()
      .then(setCredits)
      // A failed reading keeps the last figure; the next event tries again.
      .catch(() => {});
  }, []);

  useEffect(() => {
    lastLoadRef.current = Date.now();
    return afterBoot(refresh);
  }, [refresh]);

  const refreshSoon = useTrailingThrottle(refresh, JOB_REFRESH_INTERVAL_MS);
  useUserEvents({
    job: (ev) => {
      const stage = ev.job?.stage ?? ev.stage;
      if (eventTouchesDocuments({ stage, status: ev.status })) refreshSoon();
    },
    snapshot: (s) => {
      if (s.resync || Date.now() - lastLoadRef.current > SNAPSHOT_RELOAD_AFTER_MS) refresh();
    },
  });

  // The usage an answer records takes a moment to land; read after it has.
  useEffect(() => onAICreditsChanged(() => window.setTimeout(refresh, 1500)), [refresh]);

  // A request refused for want of credits means the reading is behind:
  // show it as used up at once, so every composer closes now rather than on
  // the next read, then read the real figures.
  useEffect(() => onAICreditsRefused(() => {
    setCredits((c) => (c && c.limit_credits ? { ...c, exhausted: true, warn: true } : c));
    refresh();
  }), [refresh]);

  return { credits, refresh };
}
