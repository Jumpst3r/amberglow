import { whenDocumentsLoaded } from "./documentsStore";
import { whenIdle } from "./idle";

/** Longest a deferred read waits for the library, should it never load. */
const BOOT_WAIT_MS = 4000;

/**
 * Run `cb` once the app has booted: the library list has arrived (or
 * BOOT_WAIT_MS has passed) and the browser is next idle.
 *
 * For reads nothing on the first screen waits on — badges, counts, the trash,
 * warming the search backend. Fired at sign-in with everything else they
 * competed with the library's own requests for the connection, and their
 * responses queued behind its first render on the main thread. Returns a
 * cancel function for effect cleanups.
 */
export function afterBoot(cb: () => void): () => void {
  let cancelled = false;
  let cancelIdle: (() => void) | null = null;
  let timer = 0;
  const booted = new Promise<void>((resolve) => {
    timer = window.setTimeout(resolve, BOOT_WAIT_MS);
    void whenDocumentsLoaded().then(resolve);
  });
  void booted.then(() => {
    window.clearTimeout(timer);
    if (cancelled) return;
    cancelIdle = whenIdle(() => { if (!cancelled) cb(); }, 1500);
  });
  return () => {
    cancelled = true;
    window.clearTimeout(timer);
    cancelIdle?.();
  };
}
