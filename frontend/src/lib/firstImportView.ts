import { useEffect, useSyncExternalStore } from "react";

/**
 * Whether the library page is showing the first papers arrive
 * (FirstImportProgress). The importing tray lives at the app root and shows
 * the same files; it reads this to stand down while the page has them.
 */
let shown = 0;
const listeners = new Set<() => void>();

function change(by: number) {
  shown += by;
  for (const l of listeners) l();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

/** Announces the progress view for as long as it has papers to show. */
export function useAnnounceFirstImport(active: boolean) {
  useEffect(() => {
    if (!active) return;
    change(1);
    return () => change(-1);
  }, [active]);
}

export function useFirstImportShown(): boolean {
  return useSyncExternalStore(subscribe, () => shown > 0);
}
