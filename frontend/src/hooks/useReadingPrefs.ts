import { useCallback, useEffect, useSyncExternalStore } from "react";
import {
  DEFAULT_PREFS,
  SIZE_STEP,
  applyPrefs,
  clampSize,
  getPrefs,
  setPrefs,
  subscribePrefs,
  type ReadingPrefs,
} from "../lib/readingPrefs";

export interface ReadingPrefsApi {
  prefs: ReadingPrefs;
  /** Patch one or more fields; the rest are preserved. */
  update: (patch: Partial<ReadingPrefs>) => void;
  /** Nudge the text size by ±1px, clamped to the allowed range. */
  stepSize: (delta: number) => void;
  reset: () => void;
}

/**
 * Subscribes to the shared reading-preferences store.
 *
 * public/theme-init.js already writes the saved values onto `<html>` before
 * first paint; the effect below re-applies them (and pulls in the chosen
 * webfont, which is loaded on demand) so the DOM is correct even if that
 * script did not run.
 */
export function useReadingPrefs(): ReadingPrefsApi {
  const prefs = useSyncExternalStore(subscribePrefs, getPrefs, () => DEFAULT_PREFS);

  useEffect(() => { applyPrefs(prefs); }, [prefs]);

  const update = useCallback((patch: Partial<ReadingPrefs>) => {
    setPrefs({ ...getPrefs(), ...patch });
  }, []);

  const stepSize = useCallback((delta: number) => {
    const cur = getPrefs();
    setPrefs({ ...cur, size: clampSize(cur.size + delta * SIZE_STEP) });
  }, []);

  const reset = useCallback(() => { setPrefs({ ...DEFAULT_PREFS }); }, []);

  return { prefs, update, stepSize, reset };
}
