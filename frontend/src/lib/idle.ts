type IdleWindow = Window & {
  requestIdleCallback?: (cb: () => void, opts?: { timeout: number }) => number;
  cancelIdleCallback?: (handle: number) => void;
};

/**
 * Run `cb` when the browser is next idle, or after `timeout` ms at the latest,
 * so background work (preloading a chunk) never competes with what the reader
 * is waiting on. Falls back to a timer where requestIdleCallback is missing
 * (Safari). Returns a cancel function for effect cleanups.
 */
export function whenIdle(cb: () => void, timeout = 2000): () => void {
  const w = window as IdleWindow;
  if (w.requestIdleCallback) {
    const handle = w.requestIdleCallback(cb, { timeout });
    return () => w.cancelIdleCallback?.(handle);
  }
  const handle = window.setTimeout(cb, Math.min(timeout, 500));
  return () => window.clearTimeout(handle);
}
