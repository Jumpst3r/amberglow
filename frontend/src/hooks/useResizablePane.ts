import { useCallback, useRef, useState } from "react";
import type React from "react";

interface Options {
  /** localStorage key the settled width is kept under. */
  storageKey: string;
  /** Narrowest the pane may be dragged to, in CSS px. */
  min: number;
  /** Room the content beside the pane always keeps, in CSS px. */
  keep: number;
}

function readStored(key: string): number | null {
  try {
    const v = parseInt(localStorage.getItem(key) ?? "", 10);
    return Number.isFinite(v) && v > 0 ? v : null;
  } catch {
    return null;
  }
}

/**
 * Width of a pane docked to the right of a container, set by dragging its
 * leading edge (or with the arrow keys once that edge has focus).
 *
 * Null means no choice has been made: the pane keeps its CSS default, a share
 * of the window rather than a number of pixels. Once the reader drags, the
 * width they chose wins and is remembered for this browser — it is a property
 * of one window on one screen, so it is not synced to the account.
 */
export function useResizablePane({ storageKey, min, keep }: Options) {
  const [width, setWidth] = useState<number | null>(() => readStored(storageKey));
  const containerRef = useRef<HTMLDivElement | null>(null);
  const paneRef = useRef<HTMLDivElement | null>(null);

  const clamp = useCallback((w: number) => {
    const total = containerRef.current?.getBoundingClientRect().width ?? window.innerWidth;
    const max = Math.max(min, total - keep);
    return Math.round(Math.max(min, Math.min(w, max)));
  }, [min, keep]);

  const store = useCallback((w: number | null) => {
    setWidth(w);
    try {
      if (w === null) localStorage.removeItem(storageKey);
      else localStorage.setItem(storageKey, String(w));
    } catch { /* private mode: the width just isn't remembered */ }
  }, [storageKey]);

  const onPointerDown = useCallback((e: React.PointerEvent<HTMLElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    // Measured from the pane's own right edge, so a sidebar opening or closing
    // to the left never skews the drag.
    const right = paneRef.current?.getBoundingClientRect().right ?? window.innerWidth;
    const handle = e.currentTarget;
    handle.setPointerCapture(e.pointerId);
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
    let frame = 0;
    let latest = width ?? 0;
    const onMove = (ev: PointerEvent) => {
      latest = clamp(right - ev.clientX);
      // One layout per frame: every width change re-fits the PDF pages.
      if (!frame) frame = requestAnimationFrame(() => { frame = 0; setWidth(latest); });
    };
    const onUp = (ev: PointerEvent) => {
      cancelAnimationFrame(frame);
      handle.releasePointerCapture?.(ev.pointerId);
      handle.removeEventListener("pointermove", onMove);
      handle.removeEventListener("pointerup", onUp);
      handle.removeEventListener("pointercancel", onUp);
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
      if (latest > 0) store(latest);
    };
    handle.addEventListener("pointermove", onMove);
    handle.addEventListener("pointerup", onUp);
    handle.addEventListener("pointercancel", onUp);
  }, [clamp, store, width]);

  // The edge is a real separator: arrows nudge it (Shift for bigger steps),
  // Home or Enter goes back to the default share.
  const onKeyDown = useCallback((e: React.KeyboardEvent<HTMLElement>) => {
    const step = e.shiftKey ? 64 : 16;
    const current = paneRef.current?.getBoundingClientRect().width ?? min;
    if (e.key === "ArrowLeft") { e.preventDefault(); store(clamp(current + step)); }
    else if (e.key === "ArrowRight") { e.preventDefault(); store(clamp(current - step)); }
    else if (e.key === "Home" || e.key === "Enter") { e.preventDefault(); store(null); }
  }, [clamp, min, store]);

  const reset = useCallback(() => store(null), [store]);

  return { width, containerRef, paneRef, onPointerDown, onKeyDown, reset };
}
