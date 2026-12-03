import { lazy, type ComponentType, type LazyExoticComponent } from "react";

/**
 * React.lazy with a `preload()` that starts fetching the chunk before the
 * component renders — on sign-in, on hover over a link — so the first visit to
 * a split-out page does not wait on its code. The import is shared, so a
 * preload followed by a render fetches once.
 */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export function lazyWithPreload<T extends ComponentType<any>>(
  factory: () => Promise<{ default: T }>,
): LazyExoticComponent<T> & { preload: () => Promise<{ default: T }> } {
  let pending: Promise<{ default: T }> | null = null;
  const load = () => {
    pending ??= factory().catch((err) => {
      // A failed fetch (deploy swapped the chunk, network blip) must not be
      // cached: the next attempt should try again.
      pending = null;
      throw err;
    });
    return pending;
  };
  return Object.assign(lazy(load), { preload: load });
}
