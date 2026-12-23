import { useCallback, useEffect, useRef } from "react";
import { flushSync } from "react-dom";
import { holdPagePictures } from "../components/pdf/pageBackdrop";

/**
 * Pinch, Ctrl/⌘+wheel and animated button zoom for a scrolling PDF surface.
 *
 * A trackpad pinch reaches the page as a stream of `wheel` events with
 * `ctrlKey` set (Chrome, Firefox, Edge) or as `gesture*` events (Safari).
 * Left alone, the browser answers either by zooming the whole application.
 * Answered by setting the zoom on every event, each tick re-lays-out the
 * document at a new width and every visible canvas blanks until pdf.js has
 * redrawn it, which is the stutter between steps.
 *
 * This does what a native viewer does instead: while the gesture runs, the
 * already-drawn pages are scaled with a CSS transform around the pointer,
 * which the compositor handles at display rate. Once the gesture settles the
 * zoom is committed once, synchronously, and the scroll position is corrected
 * in the same frame so the point under the pointer stays where it was.
 * Each page's old picture is held over it until the sharp redraw lands
 * (`holdPagePictures`), so the commit never flashes.
 *
 * On a phone (`touch`) two fingers do the same. Nothing may be redrawn while
 * they are down: that would remove the page's canvas from under them, and the
 * browser reports a touch only to the element it began on. The surface opts
 * out of the browser's own pinch with `touch-action`, which would take the
 * toolbar along and leave the reader away from every control.
 */

/** Quiet time after the last wheel event before the zoom is committed. */
const WHEEL_SETTLE_MS = 160;

/** Zoom factor per pixel of wheel delta: exp(-deltaY * speed). */
const WHEEL_ZOOM_SPEED = 0.01;

/**
 * Largest wheel delta counted from one event. A trackpad pinch reports a few
 * px per event; a mouse notch reports ~100, which would otherwise be a 2.7×
 * jump. Capped, a notch is about 28%.
 */
const MAX_WHEEL_DELTA = 25;

/** Pixels per line for `deltaMode === 1` wheel events (Firefox with a mouse). */
const WHEEL_LINE_PX = 16;

/** Duration of an animated zoom from a button or a keyboard shortcut. */
const ANIMATE_MS = 180;

/** The element that holds one page, and the box inside it the page is drawn in. */
const PAGE_SLOT_SELECTOR = ".pdf-page-slot";
const PAGE_BOX_SELECTOR = ".react-pdf__Page, .pdf-page-placeholder";

/** Sent to the scrolling element once a zoom has been laid out. */
export const ZOOM_SETTLED_EVENT = "pdf:zoom-settled";
const ZOOMING_ATTRIBUTE = "data-pdf-zooming";
/** True while a zoom of this surface is only previewed. */
export function isZooming(root: Element | null): boolean {
  return root?.hasAttribute(ZOOMING_ATTRIBUTE) ?? false;
}

/** Safari's trackpad pinch event, which lib.dom does not declare. */
interface GestureEvent extends UIEvent {
  readonly scale: number;
  readonly clientX: number;
  readonly clientY: number;
}

interface Fingers { gap: number; x: number; y: number }

interface SmoothPdfZoomOptions {
  /** Attach the listeners. Disabled, the returned zoom function sets the zoom directly. */
  enabled: boolean;
  /** A phone: also zoom with two fingers. Its pages are scaled rather than
   *  redrawn (VirtualPageList's `drawWidth`). */
  touch?: boolean;
  /** The scrolling element the pages live in. */
  scrollRef: React.RefObject<HTMLElement | null>;
  /** The element inside it that holds the pages; the preview transform is applied here. */
  contentRef: React.RefObject<HTMLElement | null>;
  /** Reads the zoom currently applied to this surface. */
  getZoom: () => number;
  setZoom: (zoom: number) => void;
  minZoom: number;
  maxZoom: number;
}

/** Zoom by an absolute value or relative to the zoom the surface is heading for. */
type SmoothZoomTarget = number | ((zoom: number) => number);

interface Engine {
  animateTo: (target: SmoothZoomTarget) => void;
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

export function useSmoothPdfZoom({
  enabled,
  touch = false,
  scrollRef,
  contentRef,
  getZoom,
  setZoom,
  minZoom,
  maxZoom,
}: SmoothPdfZoomOptions): (target: SmoothZoomTarget) => void {
  // Read through a ref so re-renders (one per committed zoom) don't detach the
  // listeners mid-gesture.
  const optionsRef = useRef({ getZoom, setZoom, minZoom, maxZoom });
  optionsRef.current = { getZoom, setZoom, minZoom, maxZoom };
  const engineRef = useRef<Engine | null>(null);

  useEffect(() => {
    const scrollEl = scrollRef.current;
    if (!enabled || !scrollEl) return;
    // The pages' box is looked up per gesture rather than captured here: it
    // mounts only once the PDF has been fetched (after this effect has run)
    // and is replaced when another document opens. Captured at mount, it would
    // be null on first open, the listeners would never attach, and a pinch
    // would fall through to the browser zooming the whole application.
    const currentContent = () => contentRef.current;

    /**
     * The zoom being previewed: `base` is what is laid out, `scale` the CSS
     * scale on top of it, and (tx, ty) the translation that keeps the pointer
     * fixed. (px, py) is the latest pointer position, in client coordinates.
     */
    let preview: { el: HTMLElement; base: number; scale: number; tx: number; ty: number; px: number; py: number } | null = null;
    let settleTimer: number | null = null;
    let animFrame: number | null = null;
    let animTarget: number | null = null;
    let gestureActive = false;
    let gestureLastScale = 1;
    /** Two fingers on the pages: how far apart, and the point between them. */
    let fingers: Fingers | null = null;
    /** Where they are now. Followed once per frame, however often they report. */
    let fingersNow: Fingers | null = null;
    let fingersFrame: number | null = null;

    const clearSettle = () => {
      if (settleTimer !== null) { window.clearTimeout(settleTimer); settleTimer = null; }
    };
    const cancelAnimation = () => {
      if (animFrame !== null) { cancelAnimationFrame(animFrame); animFrame = null; }
      animTarget = null;
    };

    const effectiveZoom = () => (preview ? preview.base * preview.scale : optionsRef.current.getZoom());

    const applyTransform = () => {
      if (!preview) return;
      const { el } = preview;
      el.style.transformOrigin = "0 0";
      el.style.willChange = "transform";
      el.style.transform = `translate(${preview.tx}px, ${preview.ty}px) scale(${preview.scale})`;
    };

    const clearTransform = (el: HTMLElement) => {
      el.style.transform = "";
      el.style.transformOrigin = "";
      el.style.willChange = "";
    };

    /** Scale the preview by `factor`, keeping the client point (x, y) fixed on screen. */
    const zoomAround = (factor: number, x: number, y: number) => {
      const { minZoom: min, maxZoom: max } = optionsRef.current;
      if (preview && !preview.el.isConnected) {
        // The document was swapped mid-gesture; start over on the new one.
        preview = null;
      }
      if (!preview) {
        const el = currentContent();
        if (!el) return;
        const base = optionsRef.current.getZoom();
        preview = { el, base, scale: 1, tx: 0, ty: 0, px: x, py: y };
        scrollEl.setAttribute(ZOOMING_ATTRIBUTE, "");
      }
      preview.px = x;
      preview.py = y;
      const current = preview.base * preview.scale;
      const next = clamp(current * factor, min, max);
      const f = next / current;
      if (Math.abs(f - 1) < 1e-4) return;
      // With the origin at 0 0, the box's top-left sits at its untransformed
      // position plus the translation, which recovers the untransformed
      // position even when the surface has scrolled since the preview began.
      const rect = preview.el.getBoundingClientRect();
      const originX = rect.left - preview.tx;
      const originY = rect.top - preview.ty;
      preview.tx = (x - originX) * (1 - f) + f * preview.tx;
      preview.ty = (y - originY) * (1 - f) + f * preview.ty;
      preview.scale *= f;
      applyTransform();
    };

    /** The page under (or nearest to) a client point, and where on it the point falls. */
    const findAnchor = (x: number, y: number) => {
      let best: { slot: HTMLElement; distance: number; fx: number; fy: number } | null = null;
      for (const slot of scrollEl.querySelectorAll<HTMLElement>(PAGE_SLOT_SELECTOR)) {
        const box = slot.querySelector<HTMLElement>(PAGE_BOX_SELECTOR) ?? slot;
        const rect = box.getBoundingClientRect();
        if (rect.width <= 0 || rect.height <= 0) continue;
        const distance = y < rect.top ? rect.top - y : y > rect.bottom ? y - rect.bottom : 0;
        if (!best || distance < best.distance) {
          best = { slot, distance, fx: (x - rect.left) / rect.width, fy: (y - rect.top) / rect.height };
          if (distance === 0) break;
        }
      }
      return best;
    };

    /** Lay the previewed zoom out for real, and put the anchor point back under the pointer. */
    const commit = () => {
      clearSettle();
      cancelAnimation();
      const p = preview;
      if (!p) return;
      preview = null;
      layOut(p);
      scrollEl.removeAttribute(ZOOMING_ATTRIBUTE);
      scrollEl.dispatchEvent(new Event(ZOOM_SETTLED_EVENT));
    };

    const layOut = (p: NonNullable<typeof preview>) => {
      const next = p.base * p.scale;
      const anchor = findAnchor(p.px, p.py);
      if (!touch) holdPagePictures(p.el);
      // Synchronous, so the new layout, the dropped transform and the scroll
      // correction all land in the same frame.
      flushSync(() => optionsRef.current.setZoom(next));
      clearTransform(p.el);
      if (!anchor) return;
      const box = anchor.slot.querySelector<HTMLElement>(PAGE_BOX_SELECTOR) ?? anchor.slot;
      const rect = box.getBoundingClientRect();
      scrollEl.scrollTo({
        left: scrollEl.scrollLeft + rect.left + anchor.fx * rect.width - p.px,
        top: scrollEl.scrollTop + rect.top + anchor.fy * rect.height - p.py,
        // Reading mode's body scrolls smoothly by default; a correction that
        // animates is a correction the reader sees.
        behavior: "instant",
      });
    };

    const scheduleCommit = (delay: number) => {
      clearSettle();
      settleTimer = window.setTimeout(commit, delay);
    };

    const onWheel = (event: WheelEvent) => {
      if (!event.ctrlKey && !event.metaKey) return;
      // This is what stops the browser zooming the whole application.
      event.preventDefault();
      if (gestureActive) return;
      cancelAnimation();
      const unit = event.deltaMode === 1 ? WHEEL_LINE_PX : event.deltaMode === 2 ? scrollEl.clientHeight : 1;
      const delta = clamp(event.deltaY * unit, -MAX_WHEEL_DELTA, MAX_WHEEL_DELTA);
      zoomAround(Math.exp(-delta * WHEEL_ZOOM_SPEED), event.clientX, event.clientY);
      scheduleCommit(WHEEL_SETTLE_MS);
    };

    const spread = ([a, b]: TouchList | Touch[]) => ({
      gap: Math.max(1, Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY)),
      x: (a.clientX + b.clientX) / 2,
      y: (a.clientY + b.clientY) / 2,
    });
    const onTouchStart = (event: TouchEvent) => {
      if (event.touches.length !== 2) return;
      if (event.cancelable) event.preventDefault();
      cancelAnimation();
      clearSettle();
      fingers = spread(event.touches);
    };
    const onTouchMove = (event: TouchEvent) => {
      if (!fingers || event.touches.length !== 2) return;
      if (event.cancelable) event.preventDefault();
      fingersNow = spread(event.touches);
      fingersFrame ??= requestAnimationFrame(followFingers);
    };
    const followFingers = () => {
      if (fingersFrame !== null) cancelAnimationFrame(fingersFrame);
      fingersFrame = null;
      const now = fingersNow;
      fingersNow = null;
      if (!now || !fingers) return;
      if (preview) {
        // The page goes where both fingers go.
        preview.tx += now.x - fingers.x;
        preview.ty += now.y - fingers.y;
        applyTransform();
      }
      zoomAround(now.gap / fingers.gap, now.x, now.y);
      fingers = now;
    };
    const onTouchEnd = (event: TouchEvent) => {
      if (!fingers || event.touches.length >= 2) return;
      followFingers();
      fingers = null;
      commit();
    };

    // Safari on a phone reports a pinch as touches and as gesture events.
    const onGestureStart = (event: Event) => {
      event.preventDefault();
      if (touch) return;
      cancelAnimation();
      clearSettle();
      gestureActive = true;
      gestureLastScale = 1;
    };
    const onGestureChange = (event: Event) => {
      event.preventDefault();
      if (touch) return;
      const gesture = event as GestureEvent;
      if (!gesture.scale) return;
      zoomAround(gesture.scale / gestureLastScale, gesture.clientX, gesture.clientY);
      gestureLastScale = gesture.scale;
    };
    const onGestureEnd = (event: Event) => {
      event.preventDefault();
      if (touch) return;
      gestureActive = false;
      scheduleCommit(0);
    };

    engineRef.current = {
      animateTo: (target) => {
        clearSettle();
        const from = effectiveZoom();
        const { minZoom: min, maxZoom: max } = optionsRef.current;
        // Relative steps build on where a running animation is headed, so three
        // quick presses of "+" are three steps, not one.
        const base = animTarget ?? from;
        const to = clamp(typeof target === "function" ? target(base) : target, min, max);
        if (animFrame !== null) cancelAnimationFrame(animFrame);
        animTarget = to;
        const rect = scrollEl.getBoundingClientRect();
        const cx = rect.left + scrollEl.clientWidth / 2;
        const cy = rect.top + scrollEl.clientHeight / 2;
        const start = performance.now();
        const step = (now: number) => {
          const t = Math.min(1, (now - start) / ANIMATE_MS);
          const eased = 1 - (1 - t) ** 3;
          const desired = from + (to - from) * eased;
          zoomAround(desired / effectiveZoom(), cx, cy);
          if (t < 1) { animFrame = requestAnimationFrame(step); return; }
          animFrame = null;
          animTarget = null;
          if (preview) commit();
          else optionsRef.current.setZoom(to);
        };
        animFrame = requestAnimationFrame(step);
      },
    };

    scrollEl.addEventListener("wheel", onWheel, { passive: false });
    scrollEl.addEventListener("gesturestart", onGestureStart);
    scrollEl.addEventListener("gesturechange", onGestureChange);
    scrollEl.addEventListener("gestureend", onGestureEnd);
    if (touch) {
      scrollEl.addEventListener("touchstart", onTouchStart, { passive: false });
      scrollEl.addEventListener("touchmove", onTouchMove, { passive: false });
      scrollEl.addEventListener("touchend", onTouchEnd);
      scrollEl.addEventListener("touchcancel", onTouchEnd);
    }
    return () => {
      scrollEl.removeEventListener("touchstart", onTouchStart);
      scrollEl.removeEventListener("touchmove", onTouchMove);
      scrollEl.removeEventListener("touchend", onTouchEnd);
      scrollEl.removeEventListener("touchcancel", onTouchEnd);
      scrollEl.removeEventListener("wheel", onWheel);
      scrollEl.removeEventListener("gesturestart", onGestureStart);
      scrollEl.removeEventListener("gesturechange", onGestureChange);
      scrollEl.removeEventListener("gestureend", onGestureEnd);
      clearSettle();
      cancelAnimation();
      if (fingersFrame !== null) cancelAnimationFrame(fingersFrame);
      scrollEl.removeAttribute(ZOOMING_ATTRIBUTE);
      engineRef.current = null;
      // Torn down mid-gesture (the surface closed): keep the zoom the reader
      // had reached, without the synchronous scroll fix-up.
      if (preview) {
        const next = preview.base * preview.scale;
        const el = preview.el;
        preview = null;
        clearTransform(el);
        optionsRef.current.setZoom(next);
      }
    };
  }, [enabled, touch, scrollRef, contentRef]);

  return useCallback((target: SmoothZoomTarget) => {
    const engine = engineRef.current;
    if (engine) { engine.animateTo(target); return; }
    const { getZoom: read, setZoom: write, minZoom: min, maxZoom: max } = optionsRef.current;
    write(clamp(typeof target === "function" ? target(read()) : target, min, max));
  }, []);
}
