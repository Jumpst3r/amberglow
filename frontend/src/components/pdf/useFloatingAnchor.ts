import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { AnchorRect } from "./types";

/** Keep this much clear of the viewport edge. */
const VIEWPORT_MARGIN = 10;
/** Distance between the anchor and the surface pointing at it. */
const ANCHOR_GAP = 12;

interface FloatingGeometry {
  left: number;
  top: number;
  /** True when the surface sits below the anchor because there was no room above. */
  flipped: boolean;
  /** Arrow offset from the surface's left edge, so it keeps pointing at the anchor. */
  arrowX: number;
}

function sameRect(a: AnchorRect, b: AnchorRect): boolean {
  return (
    Math.abs(a.top - b.top) < 0.5 &&
    Math.abs(a.left - b.left) < 0.5 &&
    Math.abs(a.width - b.width) < 0.5 &&
    Math.abs(a.height - b.height) < 0.5
  );
}

function isOnScreen(rect: AnchorRect): boolean {
  const vh = window.innerHeight;
  const vw = window.innerWidth;
  return rect.top < vh && rect.top + rect.height > 0 && rect.left < vw && rect.left + rect.width > 0;
}

/**
 * Follow an anchor that moves.
 *
 * The viewer's pages scroll inside their own container, so a surface positioned
 * once against a selection drifts away from it the moment the reader scrolls.
 * Rather than close on scroll (which would throw away a half-written note),
 * re-measure the anchor each frame the page moves, and report when it has left
 * the viewport so the caller can hide the surface without discarding its state.
 */
export function useTrackedAnchor(
  measure: () => AnchorRect | null,
  fallback: AnchorRect,
  enabled: boolean,
): { rect: AnchorRect; onScreen: boolean } {
  const [rect, setRect] = useState<AnchorRect>(fallback);
  const rectRef = useRef(rect);
  rectRef.current = rect;
  const [onScreen, setOnScreen] = useState(true);
  const measureRef = useRef(measure);
  measureRef.current = measure;

  // A new anchor (different selection, different annotation) resets the tracked rect.
  useLayoutEffect(() => {
    setRect(fallback);
    setOnScreen(isOnScreen(fallback));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [fallback.top, fallback.left, fallback.width, fallback.height]);

  useEffect(() => {
    if (!enabled) return;
    let frame = 0;
    const sync = () => {
      frame = 0;
      const next = measureRef.current() ?? rectRef.current;
      if (!sameRect(next, rectRef.current)) setRect(next);
      setOnScreen(isOnScreen(next));
    };
    const schedule = () => {
      if (frame) return;
      frame = requestAnimationFrame(sync);
    };
    window.addEventListener("scroll", schedule, true);
    window.addEventListener("resize", schedule);
    return () => {
      if (frame) cancelAnimationFrame(frame);
      window.removeEventListener("scroll", schedule, true);
      window.removeEventListener("resize", schedule);
    };
  }, [enabled]);

  return { rect, onScreen };
}

/**
 * Where the centre of a surface `width` wide goes so it stays inside the
 * viewport and, given `bounds` (the left and right of the pane it belongs to),
 * inside that pane too: a surface portaled to the page would otherwise spill
 * over the list beside a side pane. When it can't fit in the pane, the pane
 * is let go of and only the viewport holds.
 */
export function clampCenter(
  anchorX: number,
  width: number,
  viewportWidth: number,
  bounds?: { left: number; right: number } | null,
): number {
  const halfW = width / 2;
  let lo = VIEWPORT_MARGIN;
  let hi = viewportWidth - VIEWPORT_MARGIN;
  if (bounds) {
    // The pane's own edges, inset by the usual margin or by what is left
    // over when the surface only just fits.
    const room = Math.min(hi, bounds.right) - Math.max(lo, bounds.left);
    if (room >= width) {
      const inset = Math.min(VIEWPORT_MARGIN, (room - width) / 2);
      lo = Math.max(lo, bounds.left + inset);
      hi = Math.min(hi, bounds.right - inset);
    }
  }
  const minCenter = lo + halfW;
  const maxCenter = hi - halfW;
  // A surface wider than the viewport would produce min > max; centre it then.
  if (minCenter > maxCenter) return viewportWidth / 2;
  return Math.max(minCenter, Math.min(maxCenter, anchorX));
}

/**
 * Place a floating surface against an anchor: above it when there is room,
 * below it when there is not, always inside the viewport, with the arrow left
 * pointing at the anchor's centre even after the surface has been clamped.
 *
 * Returns null for the first paint, which is the caller's cue to render the
 * surface hidden — measuring it is what produces the position, and showing it
 * at a guessed position first is a visible jump.
 */
export function useFloatingGeometry(
  elRef: React.RefObject<HTMLElement | null>,
  anchor: AnchorRect,
  enabled: boolean,
  /** Bumped by the caller whenever the surface's content changes size. */
  contentKey: unknown,
  /** The pane the surface belongs to; it is kept inside it when it fits. */
  boundsRef?: React.RefObject<HTMLElement | null>,
): FloatingGeometry | null {
  const [geometry, setGeometry] = useState<FloatingGeometry | null>(null);

  const anchorCenterX = anchor.left + anchor.width / 2;
  const anchorTop = anchor.top;
  const anchorBottom = anchor.top + anchor.height;

  const compute = useCallback(() => {
    const el = elRef.current;
    if (!el) return;
    const width = el.offsetWidth;
    const height = el.offsetHeight;
    const vw = window.innerWidth;
    const vh = window.innerHeight;

    const roomAbove = anchorTop - VIEWPORT_MARGIN;
    const roomBelow = vh - anchorBottom - VIEWPORT_MARGIN;
    const needed = height + ANCHOR_GAP;
    // Prefer above (it never covers the text you just selected); flip only when
    // above does not fit and below fits better.
    const flipped = roomAbove < needed && roomBelow > roomAbove;

    const halfW = width / 2;
    const boundsEl = boundsRef?.current;
    const bounds = boundsEl ? boundsEl.getBoundingClientRect() : null;
    const center = clampCenter(anchorCenterX, width, vw, bounds);

    let top = flipped ? anchorBottom + ANCHOR_GAP : anchorTop - ANCHOR_GAP;
    // Keep the body of the surface on screen even when the anchor is at an edge.
    if (flipped) top = Math.min(top, vh - VIEWPORT_MARGIN - height);
    else top = Math.max(top, VIEWPORT_MARGIN + height);

    const arrowX = Math.max(14, Math.min(width - 14, anchorCenterX - (center - halfW)));
    setGeometry((prev) => {
      if (prev && prev.left === center && prev.top === top && prev.flipped === flipped && prev.arrowX === arrowX) {
        return prev;
      }
      return { left: center, top, flipped, arrowX };
    });
  }, [elRef, anchorCenterX, anchorTop, anchorBottom, boundsRef]);

  useLayoutEffect(() => {
    if (!enabled) { setGeometry(null); return; }
    compute();
  }, [enabled, compute, contentKey]);

  // Content can also change size without a React render (a textarea auto-growing
  // as it is typed into), which would otherwise leave the surface half off-screen.
  useEffect(() => {
    const el = elRef.current;
    if (!enabled || !el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => compute());
    ro.observe(el);
    return () => ro.disconnect();
  }, [elRef, enabled, compute]);

  return geometry;
}

/** Union of a set of elements' rects, in viewport coordinates. */
export function unionRect(elements: ArrayLike<Element>): AnchorRect | null {
  if (elements.length === 0) return null;
  let top = Infinity;
  let left = Infinity;
  let right = -Infinity;
  let bottom = -Infinity;
  for (let i = 0; i < elements.length; i++) {
    const r = elements[i].getBoundingClientRect();
    if (r.width === 0 && r.height === 0) continue;
    top = Math.min(top, r.top);
    left = Math.min(left, r.left);
    right = Math.max(right, r.right);
    bottom = Math.max(bottom, r.bottom);
  }
  if (!Number.isFinite(top)) return null;
  return { top, left, width: right - left, height: bottom - top };
}
