import { useSyncExternalStore } from "react";

/**
 * Which collection the reader is pointing at in the sidebar's Discovery
 * panel, if any. The panel and the citation map live in different trees (the
 * sidebar and the page), so the one raises it here and the other reads it.
 */
let current: string | null = null;
const listeners = new Set<() => void>();

export function pointDiscoverCollection(name: string | null): void {
  if (current === name) return;
  current = name;
  listeners.forEach((l) => l());
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useDiscoverPointer(): string | null {
  return useSyncExternalStore(subscribe, () => current, () => null);
}
