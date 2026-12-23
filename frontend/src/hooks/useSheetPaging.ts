import { useEffect, useRef } from "react";
import { isPageZoomed } from "../lib/pageZoom";

/**
 * Sideways swipes on a paper sheet step to the next or previous paper in
 * the list it was opened from, the way a phone pages through mail or
 * photos, without closing the sheet and aiming for the next row.
 *
 * Only a deliberate, mostly-horizontal flick counts: the sheet's own
 * vertical gestures (scrolling the abstract, pulling the sheet down) keep
 * winning everything else, and anything that scrolls sideways itself, or is
 * marked `data-sheet-nodrag`, is left alone.
 *
 * Listeners are native and passive on the element: nothing here ever
 * cancels a touch, it only reads where one went.
 */

/** Horizontal travel that counts as a page turn, in px. */
const MIN_DX = 64;
/** How much more horizontal than vertical the swipe has to be. */
const RATIO = 1.8;
/** Slower than this is a drag, not a flick. */
const MAX_MS = 650;

export function useSheetPaging<T extends HTMLElement>(
  ref: React.RefObject<T | null>,
  { enabled, onPrev, onNext }: { enabled: boolean; onPrev?: () => void; onNext?: () => void },
) {
  const handlers = useRef({ onPrev, onNext });
  handlers.current = { onPrev, onNext };

  useEffect(() => {
    const el = ref.current;
    if (!el || !enabled) return;
    let start: { x: number; y: number; t: number } | null = null;

    const onStart = (e: TouchEvent) => {
      start = null;
      if (e.touches.length !== 1 || isPageZoomed()) return;
      const target = e.target as Element | null;
      if (target?.closest("input, textarea, select, [contenteditable], [data-sheet-nodrag], .doc-summary-pane-body--pdf")) return;
      const t = e.touches[0];
      start = { x: t.clientX, y: t.clientY, t: e.timeStamp };
    };
    const onEnd = (e: TouchEvent) => {
      const s = start;
      start = null;
      if (!s) return;
      const t = e.changedTouches[0];
      if (!t) return;
      const dx = t.clientX - s.x;
      const dy = t.clientY - s.y;
      if (e.timeStamp - s.t > MAX_MS) return;
      if (Math.abs(dx) < MIN_DX || Math.abs(dx) < Math.abs(dy) * RATIO) return;
      // A selection being extended is not a page turn.
      if (window.getSelection?.()?.toString()) return;
      const step = dx < 0 ? handlers.current.onNext : handlers.current.onPrev;
      if (!step) return;
      navigator.vibrate?.(4);
      step();
    };
    const onCancel = () => { start = null; };

    el.addEventListener("touchstart", onStart, { passive: true });
    el.addEventListener("touchend", onEnd, { passive: true });
    el.addEventListener("touchcancel", onCancel, { passive: true });
    return () => {
      el.removeEventListener("touchstart", onStart);
      el.removeEventListener("touchend", onEnd);
      el.removeEventListener("touchcancel", onCancel);
    };
  }, [ref, enabled]);
}
