import { useCallback, useEffect, useRef } from "react";
import { isPageZoomed } from "../lib/pageZoom";
import { lockPageScroll } from "../lib/scrollLock";
import { useBackDismiss } from "./useBackDismiss";

/**
 * Swipe-down-to-dismiss for bottom sheets, on touchscreens only.
 *
 * A sheet that rises from the bottom of the screen is dismissed by pushing it
 * back down. On a phone that is how people expect to close things, and a
 * sheet that ignores it feels like a web page rather than an app. The close
 * button is still there for everyone who prefers it.
 *
 * How it behaves:
 *  - The drag starts anywhere inside the sheet, but only when the surface
 *    under the finger is already scrolled to its top. Otherwise the gesture
 *    belongs to that scroller and the sheet stays put, which is what keeps
 *    reading an abstract from throwing the sheet off the screen.
 *  - Anything marked `data-sheet-handle` starts the drag regardless of
 *    scroll position: the grab handle is the one place the gesture is
 *    unambiguous.
 *  - Anything inside `data-sheet-nodrag` never starts one (a horizontally
 *    scrolling chip row, a text field, the PDF canvas).
 *  - Dragging up is resisted to a few pixels, so the sheet cannot be pulled
 *    off the top of the screen.
 *  - Past `threshold` pixels, or on a flick, the sheet animates the rest of
 *    the way down and `onDismiss` fires when it lands. Short of that it
 *    springs back.
 *
 * While a sheet is up the page behind it holds still.
 *
 * The element keeps the dismissal animation to itself: `onDismiss` is the raw
 * close, not a close-with-animation, or the two would play in sequence.
 */

interface Options {
  /** Called once the sheet has animated off the bottom of the screen. */
  onDismiss: () => void;
  /** Off by default at cursor sizes; pass the phone check. */
  enabled?: boolean;
  /** How far the sheet must travel to count as a dismissal. */
  threshold?: number;
  /** Optional backdrop, faded out in step with the drag. */
  backdropRef?: React.RefObject<HTMLElement | null>;
  /** Also close on the phone's back gesture while enabled (see
   *  useBackDismiss). Off for a surface that is a route of its own, or that
   *  manages its own history entries. */
  backDismiss?: boolean;
}

/** Pixels of finger movement before the gesture commits to an axis. */
const SLOP = 10;
/** px/ms downward at release that dismisses regardless of distance. */
const FLICK_VELOCITY = 0.55;
const EXIT_MS = 190;

export function useSwipeDismiss<T extends HTMLElement = HTMLElement>({
  onDismiss,
  enabled = true,
  threshold = 110,
  backdropRef,
  backDismiss = true,
}: Options) {
  const sheetRef = useRef<T | null>(null);
  const dismissRef = useRef(onDismiss);
  dismissRef.current = onDismiss;
  useBackDismiss(enabled && backDismiss ? 1 : 0, onDismiss);
  const dismissTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const dismissTokenRef = useRef(0);

  const drag = useRef({
    tracking: false,
    axis: null as null | "x" | "y",
    startX: 0,
    startY: 0,
    lastY: 0,
    lastT: 0,
    velocity: 0,
    offset: 0,
    dismissed: false,
  });

  const paint = useCallback((offset: number) => {
    const el = sheetRef.current;
    if (!el) return;
    el.style.transition = "none";
    el.style.transform = offset === 0 ? "" : `translate3d(0, ${offset}px, 0)`;
    const backdrop = backdropRef?.current;
    if (backdrop) {
      const fade = Math.max(0, 1 - offset / 320);
      backdrop.style.transition = "none";
      backdrop.style.opacity = String(fade);
    }
  }, [backdropRef]);

  const release = useCallback((dismiss: boolean) => {
    const el = sheetRef.current;
    if (!el) return;
    const backdrop = backdropRef?.current;
    if (dismiss) {
      drag.current.dismissed = true;
      if (dismissTimerRef.current) clearTimeout(dismissTimerRef.current);
      const token = ++dismissTokenRef.current;
      const distance = el.getBoundingClientRect().height || window.innerHeight;
      el.style.transition = `transform ${EXIT_MS}ms cubic-bezier(0.32, 0, 0.67, 0)`;
      el.style.transform = `translate3d(0, ${distance}px, 0)`;
      if (backdrop) {
        backdrop.style.transition = `opacity ${EXIT_MS}ms linear`;
        backdrop.style.opacity = "0";
      }
      dismissTimerRef.current = window.setTimeout(() => {
        dismissTimerRef.current = null;
        // If the gesture was cancelled by a remount/reopen, an old timer must
        // never close the newly opened sheet.
        if (token === dismissTokenRef.current) dismissRef.current();
      }, EXIT_MS);
      return;
    }
    drag.current.dismissed = false;
    el.style.transition = "transform 0.22s cubic-bezier(0.22, 1, 0.36, 1)";
    el.style.transform = "";
    if (backdrop) {
      backdrop.style.transition = "opacity 0.22s linear";
      backdrop.style.opacity = "";
    }
  }, [backdropRef]);

  useEffect(() => (enabled ? lockPageScroll() : undefined), [enabled]);

  useEffect(() => {
    const el = sheetRef.current;
    if (!el || !enabled) return;

    /** Does the gesture starting here belong to the sheet, or to a scroller
     *  inside it that still has room to move? */
    const gestureOwnedBySheet = (target: Element | null): boolean => {
      let node: Element | null = target;
      while (node && node !== el.parentElement) {
        if (node instanceof HTMLElement) {
          if (node.dataset.sheetNodrag !== undefined) return false;
          if (node.dataset.sheetHandle !== undefined) return true;
          const style = window.getComputedStyle(node);
          const scrolls = style.overflowY === "auto" || style.overflowY === "scroll";
          if (scrolls && node.scrollHeight > node.clientHeight + 1) {
            return node.scrollTop <= 0;
          }
        }
        node = node.parentElement;
      }
      return true;
    };

    const onTouchStart = (e: TouchEvent) => {
      // A second finger makes it a pinch: the sheet goes back to its place.
      if (e.touches.length > 1) { onTouchCancel(); return; }
      if (drag.current.dismissed || isPageZoomed()) return;
      if (dismissTimerRef.current) {
        clearTimeout(dismissTimerRef.current);
        dismissTimerRef.current = null;
        dismissTokenRef.current += 1;
      }
      const touch = e.touches[0];
      if (!gestureOwnedBySheet(e.target as Element | null)) return;
      drag.current.tracking = true;
      drag.current.axis = null;
      drag.current.startX = touch.clientX;
      drag.current.startY = touch.clientY;
      drag.current.lastY = touch.clientY;
      drag.current.lastT = e.timeStamp;
      drag.current.velocity = 0;
      drag.current.offset = 0;
      // A previous cancelled/reopened gesture may have left a transition or
      // transform inline. Reset both before this finger can take ownership.
      el.style.transition = "none";
      el.style.transform = "";
    };

    const onTouchMove = (e: TouchEvent) => {
      const d = drag.current;
      if (!d.tracking || d.dismissed) return;
      const touch = e.touches[0];
      if (!touch) return;
      const dy = touch.clientY - d.startY;
      const dx = touch.clientX - d.startX;

      if (d.axis === null) {
        if (Math.abs(dy) < SLOP && Math.abs(dx) < SLOP) return;
        // A horizontal swipe, or a pull upward, is somebody else's gesture.
        d.axis = Math.abs(dy) > Math.abs(dx) && dy > 0 ? "y" : "x";
        if (d.axis === "x") { d.tracking = false; return; }
        // Stop the entrance keyframe before the first drag frame. If it is
        // allowed to resume when `.sheet-dragging` is removed, it competes
        // with the release transition and makes the sheet jump or snap back.
        el.style.animation = "none";
        el.classList.add("sheet-dragging");
        d.lastY = touch.clientY;
        d.lastT = e.timeStamp;
      }

      const dt = e.timeStamp - d.lastT;
      if (dt > 0) d.velocity = (touch.clientY - d.lastY) / dt;
      d.lastY = touch.clientY;
      d.lastT = e.timeStamp;

      // Resist upward travel rather than forbidding it: the sheet stays
      // attached to the finger, which is what makes the gesture feel real.
      const offset = dy > 0 ? dy : Math.max(dy / 4, -24);
      d.offset = offset;
      if (e.cancelable) e.preventDefault();
      paint(offset);
    };

    const onTouchEnd = () => {
      const d = drag.current;
      if (!d.tracking) return;
      d.tracking = false;
      if (d.axis !== "y") return;
      el.classList.remove("sheet-dragging");
      release(d.offset > threshold || (d.offset > 24 && d.velocity > FLICK_VELOCITY));
      d.axis = null;
      d.offset = 0;
    };

    const onTouchCancel = () => {
      const d = drag.current;
      if (!d.tracking) return;
      d.tracking = false;
      el.classList.remove("sheet-dragging");
      if (d.axis === "y") release(false);
      d.axis = null;
      d.offset = 0;
    };

    el.addEventListener("touchstart", onTouchStart, { passive: true });
    el.addEventListener("touchmove", onTouchMove, { passive: false });
    el.addEventListener("touchend", onTouchEnd);
    el.addEventListener("touchcancel", onTouchCancel);
    return () => {
      el.removeEventListener("touchstart", onTouchStart);
      el.removeEventListener("touchmove", onTouchMove);
      el.removeEventListener("touchend", onTouchEnd);
      el.removeEventListener("touchcancel", onTouchCancel);
      el.classList.remove("sheet-dragging");
      if (dismissTimerRef.current) {
        clearTimeout(dismissTimerRef.current);
        dismissTimerRef.current = null;
      }
      dismissTokenRef.current += 1;
      el.style.transition = "";
      el.style.transform = "";
      el.style.animation = "";
    };
  }, [enabled, paint, release, threshold]);

  return sheetRef;
}
