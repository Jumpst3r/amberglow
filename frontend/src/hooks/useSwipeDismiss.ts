import { useEffect, useRef } from "react";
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
 *  - Past `threshold` pixels, or on a flick, the sheet carries on down at the
 *    speed the finger left it with, and `onDismiss` fires when it lands. Short
 *    of that it settles back. A finger can catch it on the way.
 *  - A sheet that opens at part height passes `onExpand`: pulled up, it rises
 *    with the finger to full height, and past that the finger scrolls what is
 *    in it. Its height changes once, when the pull begins
 *    (`data-sheet-raised`, which its CSS gives the full height); every frame
 *    after that is a transform.
 *  - Any other sheet resists an upward pull after a few pixels.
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
  /** Set while the sheet stands at part height: called when a pull up takes it
   *  to its full height. */
  onExpand?: () => void;
  /** Optional backdrop, faded out in step with the drag. */
  backdropRef?: React.RefObject<HTMLElement | null>;
  /** Also close on the phone's back gesture while enabled (see
   *  useBackDismiss). Off for a surface that is a route of its own, or that
   *  manages its own history entries. */
  backDismiss?: boolean;
}

/** Pixels of finger movement before the gesture commits to an axis. */
const SLOP = 10;
/** px/ms at release that decides regardless of distance. */
const FLICK_VELOCITY = 0.4;
const RAISE_VELOCITY = 0.3;
/** A finger that moved the sheet less than this did not mean to close it. */
const MIN_PULL = 16;
/** The finger's speed is read over its last moments, so one uneven event does
 *  not decide, and a finger that rested before lifting has none. */
const VELOCITY_WINDOW_MS = 90;
/** Curve, its slope at the start, and how long it may take. The time is chosen
 *  so that the sheet sets off at the speed the finger left it with. */
const SETTLE = { curve: "cubic-bezier(0.2, 0.8, 0.2, 1)", slope: 4, min: 200, max: 380 };
const EXIT = { curve: "cubic-bezier(0.3, 0.6, 0.6, 1)", slope: 2, min: 150, max: 260 };

export function useSwipeDismiss<T extends HTMLElement = HTMLElement>({
  onDismiss,
  enabled = true,
  threshold = 110,
  onExpand,
  backdropRef,
  backDismiss = true,
}: Options) {
  const sheetRef = useRef<T | null>(null);
  const dismissRef = useRef(onDismiss);
  dismissRef.current = onDismiss;
  useBackDismiss(enabled && backDismiss ? 1 : 0, onDismiss);
  const expandRef = useRef(onExpand);
  expandRef.current = onExpand;

  useEffect(() => (enabled ? lockPageScroll() : undefined), [enabled]);

  useEffect(() => {
    const el = sheetRef.current;
    if (!el || !enabled) return;

    let tracking = false;
    let axis: "y" | null = null;
    let startX = 0;
    let startY = 0;
    let samples: { y: number; t: number }[] = [];
    /** Where the sheet is, where this finger took it from, and where it rests:
     *  px below its laid-out place. Only a raised sheet rests below it. */
    let pos = 0;
    let from = 0;
    let rest = 0;
    let settling: number | null = null;
    let dismissed = false;
    /** What scrolls under the finger. */
    let scroller: HTMLElement | null = null;

    const paint = () => {
      el.style.transition = "none";
      el.style.transform = pos === 0 ? "" : `translate3d(0, ${pos}px, 0)`;
      const backdrop = backdropRef?.current;
      if (backdrop) {
        backdrop.style.transition = "none";
        backdrop.style.opacity = String(Math.min(1, Math.max(0, 1 - (pos - rest) / Math.max(1, el.offsetHeight - rest))));
      }
    };

    const stopSettling = () => {
      if (settling !== null) window.clearTimeout(settling);
      settling = null;
    };

    /** The sheet has arrived: its own CSS holds it from here. */
    const land = () => {
      el.style.transition = "none";
      el.style.transform = "";
      if (rest > 0) el.removeAttribute("data-sheet-raised");
      rest = 0;
      pos = 0;
      void el.offsetHeight;
      el.style.transition = "";
      el.style.willChange = "";
    };

    const glide = (to: number, velocity: number, { curve, slope, min, max }: typeof SETTLE, then: () => void) => {
      stopSettling();
      const distance = to - pos;
      const speed = velocity * Math.sign(distance);
      const ms = Math.round(Math.min(max, Math.max(min, speed > 0 ? (slope * Math.abs(distance)) / speed : max)));
      // The last painted place has to be the one the transition sets off from.
      void el.offsetHeight;
      el.style.transition = `transform ${ms}ms ${curve}`;
      el.style.transform = `translate3d(0, ${to}px, 0)`;
      const backdrop = backdropRef?.current;
      if (backdrop) {
        backdrop.style.transition = `opacity ${ms}ms ${curve}`;
        backdrop.style.opacity = dismissed ? "0" : "";
      }
      pos = to;
      settling = window.setTimeout(() => { settling = null; then(); }, ms);
    };
    const settle = (velocity = 0) => glide(rest, velocity, SETTLE, land);

    /** Give a part-height sheet its full height, without moving it. */
    const raise = (): boolean => {
      if (rest > 0) return true;
      if (!expandRef.current) return false;
      el.style.transition = "none";
      const top = el.getBoundingClientRect().top;
      el.setAttribute("data-sheet-raised", "");
      const gained = top - el.getBoundingClientRect().top;
      if (gained <= 1) { el.removeAttribute("data-sheet-raised"); return false; }
      rest = gained;
      pos += gained;
      from += gained;
      return true;
    };

    /** Does the gesture starting here belong to the sheet, or to a scroller
     *  inside it that still has room to move? */
    const gestureOwnedBySheet = (target: Element | null): boolean => {
      scroller = null;
      let node: Element | null = target;
      while (node && node !== el.parentElement) {
        if (node instanceof HTMLElement) {
          if (node.dataset.sheetNodrag !== undefined) return false;
          if (node.dataset.sheetHandle !== undefined) return true;
          const style = window.getComputedStyle(node);
          const scrolls = style.overflowY === "auto" || style.overflowY === "scroll";
          if (scrolls) scroller ??= node;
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
      if (dismissed || isPageZoomed()) return;
      if (!gestureOwnedBySheet(e.target as Element | null)) return;
      if (settling !== null) {
        // Caught on its way: it stays under the finger where it is.
        stopSettling();
        const drawn = getComputedStyle(el).transform;
        if (drawn && drawn !== "none" && typeof DOMMatrix !== "undefined") pos = new DOMMatrix(drawn).m42;
        paint();
      }
      const touch = e.touches[0];
      tracking = true;
      axis = null;
      from = pos;
      startX = touch.clientX;
      startY = touch.clientY;
      samples = [];
    };

    const onTouchMove = (e: TouchEvent) => {
      const touch = e.touches[0];
      if (!tracking || dismissed || !touch) return;

      if (axis === null) {
        const dy = touch.clientY - startY;
        const dx = touch.clientX - startX;
        if (Math.abs(dy) < SLOP && Math.abs(dx) < SLOP) return;
        const vertical = Math.abs(dy) > Math.abs(dx);
        // A horizontal swipe, or a pull upward on a sheet with nowhere to go,
        // is somebody else's gesture.
        if (!vertical || (!raise() && dy < 0 && pos === 0)) {
          tracking = false;
          if (pos !== rest) settle();
          return;
        }
        axis = "y";
        // Stop the entrance keyframe before the first drag frame. If it is
        // allowed to resume when `.sheet-dragging` is removed, it competes
        // with the release transition and makes the sheet jump or snap back.
        el.style.animation = "none";
        el.style.willChange = "transform";
        el.classList.add("sheet-dragging");
        // From here on, so the sheet does not leap by the distance it took to
        // tell the direction.
        startY = touch.clientY;
      }

      samples.push({ y: touch.clientY, t: e.timeStamp });
      while (samples.length > 2 && e.timeStamp - samples[0].t > VELOCITY_WINDOW_MS) samples.shift();

      const wanted = from + touch.clientY - startY;
      if (wanted >= 0) pos = wanted;
      else if (rest > 0) pos = 0;
      // Resisted rather than forbidden: the sheet stays attached to the finger.
      else pos = Math.max(wanted / 4, -24);
      if (rest > 0 && scroller) scroller.scrollTop = Math.max(0, -wanted);
      if (e.cancelable) e.preventDefault();
      paint();
    };

    const onTouchEnd = (e: TouchEvent) => {
      if (!tracking) return;
      tracking = false;
      if (axis !== "y") { if (pos !== rest) settle(); return; }
      axis = null;
      el.classList.remove("sheet-dragging");
      const recent = samples.filter((s) => e.timeStamp - s.t <= VELOCITY_WINDOW_MS);
      const first = recent[0];
      const last = recent.at(-1);
      const velocity = first && last && last.t > first.t ? (last.y - first.y) / (last.t - first.t) : 0;
      const pulled = pos - from;
      if (pulled > MIN_PULL && ((pos - rest > threshold && velocity > -RAISE_VELOCITY) || velocity > FLICK_VELOCITY)) {
        dismissed = true;
        glide(Math.max(el.offsetHeight, pos), velocity, EXIT, () => dismissRef.current());
        return;
      }
      if (rest > 0 && (velocity < -RAISE_VELOCITY || (pos < rest * 0.6 && velocity < RAISE_VELOCITY))) {
        // `data-sheet-raised` stays: it is the height the sheet now has.
        rest = 0;
        expandRef.current?.();
      }
      settle(velocity);
    };

    const onTouchCancel = () => {
      if (!tracking) return;
      tracking = false;
      axis = null;
      el.classList.remove("sheet-dragging");
      if (pos !== rest || rest > 0) settle();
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
      el.removeAttribute("data-sheet-raised");
      stopSettling();
      el.style.transition = "";
      el.style.transform = "";
      el.style.animation = "";
      el.style.willChange = "";
    };
  }, [enabled, threshold, backdropRef]);

  return sheetRef;
}
