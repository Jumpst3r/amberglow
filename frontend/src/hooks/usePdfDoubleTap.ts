import { useEffect, useRef } from "react";

/**
 * Double-tap on a scrolling PDF surface on a phone, in place of the browser's
 * own. Pinching is useSmoothPdfZoom's.
 */

/** Movement, in px, beyond which two taps are two taps rather than a double-tap. */
const DOUBLE_TAP_SLOP = 32;
/** Longest gap between the taps of a double-tap. */
const DOUBLE_TAP_MS = 320;
/** A finger that travels further than this is scrolling, not tapping. */
const TAP_SLOP = 10;

export function usePdfDoubleTap({ enabled, scrollRef, onDoubleTap }: {
  /** Phone-only: disabled, the hook attaches nothing. */
  enabled: boolean;
  scrollRef: React.RefObject<HTMLElement | null>;
  /** In client coordinates; the caller decides what to zoom to. */
  onDoubleTap: (point: { clientX: number; clientY: number }) => void;
}) {
  const handlerRef = useRef(onDoubleTap);
  handlerRef.current = onDoubleTap;

  useEffect(() => {
    const el = scrollRef.current;
    if (!enabled || !el) return;

    let down: { x: number; y: number } | null = null;
    let last: { x: number; y: number; at: number } | null = null;

    const onTouchStart = (event: TouchEvent) => {
      // Decided afresh by every first finger: a pinch may take away the
      // element its fingers landed on, and their touchend with it.
      if (event.touches.length !== 1) { down = null; last = null; return; }
      down = { x: event.touches[0].clientX, y: event.touches[0].clientY };
    };
    const onTouchMove = (event: TouchEvent) => {
      const touch = event.touches[0];
      if (!down || !touch) return;
      // A quick run of flicks ends in much the same spot each time.
      if (Math.hypot(touch.clientX - down.x, touch.clientY - down.y) > TAP_SLOP) { down = null; last = null; }
    };
    const onTouchEnd = (event: TouchEvent) => {
      const tapped = down;
      down = null;
      const touch = event.changedTouches[0];
      if (!tapped || !touch || event.touches.length > 0) return;
      const now = Date.now();
      const again = last && now - last.at < DOUBLE_TAP_MS
        && Math.abs(touch.clientX - last.x) < DOUBLE_TAP_SLOP
        && Math.abs(touch.clientY - last.y) < DOUBLE_TAP_SLOP;
      if (!again) { last = { x: touch.clientX, y: touch.clientY, at: now }; return; }
      last = null;
      if (event.cancelable) event.preventDefault();
      handlerRef.current({ clientX: touch.clientX, clientY: touch.clientY });
    };
    const onTouchCancel = () => { down = null; last = null; };

    el.addEventListener("touchstart", onTouchStart, { passive: true });
    el.addEventListener("touchmove", onTouchMove, { passive: true });
    el.addEventListener("touchend", onTouchEnd, { passive: false });
    el.addEventListener("touchcancel", onTouchCancel, { passive: true });
    return () => {
      el.removeEventListener("touchstart", onTouchStart);
      el.removeEventListener("touchmove", onTouchMove);
      el.removeEventListener("touchend", onTouchEnd);
      el.removeEventListener("touchcancel", onTouchCancel);
    };
    // `enabled` flips on the render that mounts the surface, so the ref is
    // attached by the time this runs.
  }, [enabled, scrollRef]);
}
