import { useEffect, useRef } from "react";

/**
 * Pinch-to-zoom and double-tap for a scrolling PDF surface on a phone.
 *
 * The browser's own pinch zooms the *viewport*: the toolbar and the sheet
 * behind the reader come along, the canvas is a bitmap blown up past its
 * resolution, and the reader is left in a zoomed page they have to pinch back
 * out of to reach any control. This zooms the document instead — the page is
 * re-rendered at the new width, so type stays as sharp as the display allows,
 * the chrome keeps its size, and scroll position is preserved under the
 * fingers. The surface opts out of the browser gesture with `touch-action`.
 *
 * Disabled (desktop) the hook attaches nothing at all.
 */

/** Movement, in px, beyond which two taps are two taps rather than a double-tap. */
const DOUBLE_TAP_SLOP = 32;

/** Longest gap between the taps of a double-tap. */
const DOUBLE_TAP_MS = 320;

/** Zoom change too small to be worth re-rendering a page for. */
const ZOOM_EPSILON = 0.01;

export interface PdfZoomGestureOptions {
  /** Phone-only: desktop keeps the wheel/keyboard controls and attaches nothing. */
  enabled: boolean;
  /** The scrolling element the pages live in. */
  scrollRef: React.RefObject<HTMLElement | null>;
  /** Reads the zoom currently applied to this surface. */
  getZoom: () => number;
  setZoom: (zoom: number) => void;
  minZoom?: number;
  maxZoom?: number;
  /** A double-tap, in client coordinates — the caller decides what to zoom to. */
  onDoubleTap?: (point: { clientX: number; clientY: number }) => void;
}

function distance(a: Touch, b: Touch): number {
  return Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY);
}

export function usePdfZoomGestures({
  enabled,
  scrollRef,
  getZoom,
  setZoom,
  minZoom = 0.5,
  maxZoom = 3,
  onDoubleTap,
}: PdfZoomGestureOptions) {
  // Everything the listeners need is read through a ref, so re-renders (which
  // happen on every zoom step) don't detach and re-attach mid-gesture.
  const optionsRef = useRef({ getZoom, setZoom, minZoom, maxZoom, onDoubleTap });
  optionsRef.current = { getZoom, setZoom, minZoom, maxZoom, onDoubleTap };

  useEffect(() => {
    const el = scrollRef.current;
    if (!enabled || !el) return;

    /** The in-flight pinch, in the coordinates it started in. */
    let pinch: {
      baseDistance: number;
      baseZoom: number;
      /** Where the fingers' midpoint sits in the content, measured at baseZoom. */
      anchorX: number;
      anchorY: number;
      applied: number;
    } | null = null;
    let frame: number | null = null;
    let settleFrame: number | null = null;
    let pendingAnchor: {
      anchorX: number;
      anchorY: number;
      baseZoom: number;
      zoom: number;
      offsetX: number;
      offsetY: number;
    } | null = null;
    let lastTapAt = 0;
    let lastTapX = 0;
    let lastTapY = 0;
    let ignoreTap = false;

    const midpoint = (a: Touch, b: Touch) => ({
      x: (a.clientX + b.clientX) / 2,
      y: (a.clientY + b.clientY) / 2,
    });

    const onTouchStart = (event: TouchEvent) => {
      if (event.touches.length !== 2) return;
      const [a, b] = [event.touches[0], event.touches[1]];
      const gap = distance(a, b);
      if (gap < 1) return;
      const rect = el.getBoundingClientRect();
      const mid = midpoint(a, b);
      if (frame !== null) { cancelAnimationFrame(frame); frame = null; }
      if (settleFrame !== null) { cancelAnimationFrame(settleFrame); settleFrame = null; }
      pendingAnchor = null;
      pinch = {
        baseDistance: gap,
        baseZoom: optionsRef.current.getZoom(),
        anchorX: el.scrollLeft + (mid.x - rect.left),
        anchorY: el.scrollTop + (mid.y - rect.top),
        applied: optionsRef.current.getZoom(),
      };
      // A two-finger sequence must never become a double-tap when the second
      // finger lifts. Mobile browsers disagree about which touchend is the
      // final one, so keep this guard until all fingers are gone.
      ignoreTap = true;
      // Two fingers on the page are a zoom, never a selection or a scroll.
      if (event.cancelable) event.preventDefault();
    };

    const onTouchMove = (event: TouchEvent) => {
      if (!pinch || event.touches.length !== 2) return;
      event.preventDefault();
      const [a, b] = [event.touches[0], event.touches[1]];
      const { minZoom: min, maxZoom: max } = optionsRef.current;
      const next = Math.min(max, Math.max(min, (pinch.baseZoom * distance(a, b)) / pinch.baseDistance));
      if (Math.abs(next - pinch.applied) < ZOOM_EPSILON) return;
      const rect = el.getBoundingClientRect();
      const mid = midpoint(a, b);
      const offsetX = mid.x - rect.left;
      const offsetY = mid.y - rect.top;
      pinch.applied = next;
      pendingAnchor = {
        anchorX: pinch.anchorX,
        anchorY: pinch.anchorY,
        baseZoom: pinch.baseZoom,
        zoom: next,
        offsetX,
        offsetY,
      };
      optionsRef.current.setZoom(next);
      // React may commit the wider canvas one frame after this native event.
      // Keep only the newest request and apply it after two frames, once the
      // placeholder/canvas geometry has caught up. The old implementation
      // applied stale frame requests, which made a pinch jump or snap back.
      if (frame !== null) cancelAnimationFrame(frame);
      if (settleFrame !== null) { cancelAnimationFrame(settleFrame); settleFrame = null; }
      frame = requestAnimationFrame(() => {
        frame = null;
        if (settleFrame !== null) cancelAnimationFrame(settleFrame);
        settleFrame = requestAnimationFrame(() => {
          settleFrame = null;
          const anchor = pendingAnchor;
          if (!anchor) return;
          pendingAnchor = null;
          const ratio = anchor.zoom / anchor.baseZoom;
          el.scrollLeft = Math.max(0, anchor.anchorX * ratio - anchor.offsetX);
          el.scrollTop = Math.max(0, anchor.anchorY * ratio - anchor.offsetY);
        });
      });
    };

    const onTouchEnd = (event: TouchEvent) => {
      if (pinch && event.touches.length < 2) {
        pinch = null;
        return;
      }
      if (ignoreTap) {
        if (event.touches.length === 0) {
          ignoreTap = false;
          lastTapAt = 0;
        }
        return;
      }
      const handler = optionsRef.current.onDoubleTap;
      if (!handler || event.touches.length > 0 || event.changedTouches.length !== 1) return;
      const touch = event.changedTouches[0];
      const now = Date.now();
      if (
        now - lastTapAt < DOUBLE_TAP_MS &&
        Math.abs(touch.clientX - lastTapX) < DOUBLE_TAP_SLOP &&
        Math.abs(touch.clientY - lastTapY) < DOUBLE_TAP_SLOP
      ) {
        lastTapAt = 0;
        // The browser's own double-tap zoom is what we are replacing.
        if (event.cancelable) event.preventDefault();
        handler({ clientX: touch.clientX, clientY: touch.clientY });
        return;
      }
      lastTapAt = now;
      lastTapX = touch.clientX;
      lastTapY = touch.clientY;
    };

    el.addEventListener("touchstart", onTouchStart, { passive: false });
    el.addEventListener("touchmove", onTouchMove, { passive: false });
    el.addEventListener("touchend", onTouchEnd, { passive: false });
    el.addEventListener("touchcancel", onTouchEnd, { passive: false });
    return () => {
      if (frame !== null) cancelAnimationFrame(frame);
      if (settleFrame !== null) cancelAnimationFrame(settleFrame);
      el.removeEventListener("touchstart", onTouchStart);
      el.removeEventListener("touchmove", onTouchMove);
      el.removeEventListener("touchend", onTouchEnd);
      el.removeEventListener("touchcancel", onTouchEnd);
    };
    // `enabled` is what tells this surface apart from the other one, and it
    // flips on the render that mounts it — by the time effects run, the ref is
    // attached.
  }, [enabled, scrollRef]);
}

export default usePdfZoomGestures;
