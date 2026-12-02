import { useCallback, useEffect, useRef, useState } from "react";
import { fetchStorageUsage, type StorageUsage } from "../lib/storage";
import { eventTouchesDocuments, useTrailingThrottle, useUserEvents } from "../lib/userEvents";
import { afterBoot } from "../lib/afterBoot";

/**
 * The signed-in reader's storage footprint, kept roughly current.
 *
 * It changes only when a paper is ingested or purged. An upload or a delete in
 * this tab refreshes the meter at once (the window event below), and a job
 * finishing in the worker does too, through the user event stream. Nothing
 * polls: what events miss (a second tab's delete, the trash reaper, a gap
 * while the stream was down) shows on the next snapshot, which follows any
 * reconnect, including the tab being shown again.
 */
/** Folds finished jobs into at most one read per interval: during an import
 *  one finishes every few seconds, and the meter needs no per-paper
 *  freshness. */
const JOB_REFRESH_INTERVAL_MS = 30_000;
const SNAPSHOT_RELOAD_AFTER_MS = 10_000;

/** Anything that changes what the library stores fires this. */
export const STORAGE_CHANGED_EVENT = "library:storage-changed";

export function emitStorageChanged(): void {
  window.dispatchEvent(new Event(STORAGE_CHANGED_EVENT));
}

interface UseStorageUsageResult {
  usage: StorageUsage | null;
  refresh: () => void;
}

export function useStorageUsage(): UseStorageUsageResult {
  const [usage, setUsage] = useState<StorageUsage | null>(null);

  const lastLoadRef = useRef(0);
  const refresh = useCallback(() => {
    lastLoadRef.current = Date.now();
    fetchStorageUsage()
      .then(setUsage)
      // A background reading must never interrupt the work in front of the
      // reader: a failed poll keeps the last known figure and tries again.
      .catch(() => {});
  }, []);

  // The meter is not what the first screen waits on: read it after the
  // library. Stamped now so the event stream's first snapshot does not read
  // it early instead.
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
      // A resync means events were lost, however recent the last load.
      if (s.resync || Date.now() - lastLoadRef.current > SNAPSHOT_RELOAD_AFTER_MS) refresh();
    },
  });

  useEffect(() => {
    const handler = () => refresh();
    window.addEventListener(STORAGE_CHANGED_EVENT, handler);
    return () => window.removeEventListener(STORAGE_CHANGED_EVENT, handler);
  }, [refresh]);

  return { usage, refresh };
}
