import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { isPageZoomed } from "../lib/pageZoom";

/**
 * Swipe-to-reveal for a list of rows, the way a mail inbox does it.
 *
 * The rules this follows are the ones every native list obeys, and each of
 * them is why the gesture reads as the platform's rather than as a web page
 * imitating it:
 *
 *  - One listener set, on the list, not one per row. A library is hundreds of
 *    rows; hanging four React touch handlers off each of them puts the whole
 *    gesture through synthetic-event delegation, and React's `touchmove` at
 *    the root is passive, so `preventDefault()` there is a no-op and the
 *    browser scrolls the page out from under the finger. These are native,
 *    non-passive listeners on the container, and the row is found by
 *    `closest()`.
 *  - The finger owns the row. Transforms are written once per frame from a
 *    rAF, never once per touch event, and nothing re-renders while the finger
 *    is down: the open row is DOM state (a `data-swipe` attribute), not React
 *    state, so a long list is not reconciled in the middle of a gesture.
 *  - Each edge has one action, and the two edges do different things. Two
 *    identical trays is a menu that happens to slide; the direction is the
 *    choice.
 *  - The leading edge commits on a full swipe, like flagging a message: drag
 *    past half the row and letting go performs the action without asking for
 *    a second tap. Only the leading action does this, and only because it is
 *    reversible; nothing destructive is ever one gesture away.
 *
 * The hook owns the gesture and the open/closed state. What the actions *are*
 * stays in the markup: the row renders its own tray buttons.
 */

/** Revealed width of one action. Mirrors `--row-swipe-w` in 16-mobile-app.css. */
const ACTION_W = 88;
/** Movement before the gesture commits to an axis, in px. */
const AXIS_SLOP = 8;
/** Past this much drag, releasing opens the tray instead of springing back. */
const OPEN_AT = ACTION_W * 0.5;
/** A flick this fast (px/ms) opens or closes regardless of distance. */
const FLICK = 0.35;
/** Fraction of the row's width that arms the leading action's full swipe. */
const FULL_SWIPE_AT = 0.5;
/** Drag past the tray is resisted rather than blocked, so the row never feels stuck. */
const RUBBER = 0.3;
/** How long after a horizontal gesture a click is still the tail of that gesture. */
const CLICK_GUARD_MS = 400;

const SWIPE_SHELL_CLASS = "lib-card-swipe-shell";
/** The row and both its trays, as one piece. This is what actually moves. */
const SWIPE_TRACK_CLASS = "lib-card-swipe-track";
const SWIPE_TRAY_CLASS = "lib-card-swipe-actions";

interface Gesture {
  shell: HTMLElement;
  track: HTMLElement;
  id: string;
  hasLeading: boolean;
  startX: number;
  startY: number;
  /** Offset the row already had when the finger landed. */
  base: number;
  axis: "" | "x" | "y";
  /** Where the row should be; painted on the next frame. */
  target: number;
  lastX: number;
  lastT: number;
  velocity: number;
  width: number;
  /** Past the full-swipe threshold: releasing now runs the leading action. */
  armed: boolean;
}

interface Options {
  /** Off on desktop and in bulk mode; there the row has its own controls. */
  enabled: boolean;
  /** Full swipe from the leading edge. Absent means the full swipe is off. */
  onLeadingCommit?: (rowId: string) => void;
}

interface RowSwipe {
  /** Ref callback for the list element the rows live in. */
  attach: (el: HTMLElement | null) => void;
  /** Close the open row, if any; call it after running one of its actions. */
  close: () => void;
  /** True while a click is the tail end of a swipe and must not open a paper. */
  isSuppressingClick: () => boolean;
}

/** A tray is inert until its row is open: no tab stop, nothing to announce. */
function setTrayOpen(shell: HTMLElement, side: "leading" | "trailing" | null) {
  for (const tray of shell.querySelectorAll<HTMLElement>(`.${SWIPE_TRAY_CLASS}`)) {
    const open = side !== null && tray.classList.contains(`${SWIPE_TRAY_CLASS}--${side}`);
    tray.setAttribute("aria-hidden", open ? "false" : "true");
    for (const btn of tray.querySelectorAll<HTMLButtonElement>("button")) btn.tabIndex = open ? 0 : -1;
  }
}

export function useRowSwipe({ enabled, onLeadingCommit }: Options): RowSwipe {
  // The list element is state, not a ref: binding the listeners is an effect,
  // and the effect has to run again the moment the element exists.
  const [list, setList] = useState<HTMLElement | null>(null);
  const openRef = useRef<HTMLElement | null>(null);
  const gestureRef = useRef<Gesture | null>(null);
  const frameRef = useRef<number | null>(null);
  const guardUntilRef = useRef(0);

  const enabledRef = useRef(enabled);
  enabledRef.current = enabled;
  const commitRef = useRef(onLeadingCommit);
  commitRef.current = onLeadingCommit;

  const close = useCallback(() => {
    const shell = openRef.current;
    openRef.current = null;
    if (!shell || !shell.isConnected) return;
    const track = shell.querySelector<HTMLElement>(`.${SWIPE_TRACK_CLASS}`);
    if (track) track.style.transform = "";
    shell.removeAttribute("data-swipe");
    shell.classList.remove("is-armed");
    setTrayOpen(shell, null);
  }, []);

  const isSuppressingClick = useCallback(() => Date.now() < guardUntilRef.current, []);

  useEffect(() => {
    if (!list || !enabled) return;

    const paint = () => {
      frameRef.current = null;
      const g = gestureRef.current;
      if (!g) return;
      g.track.style.transform = g.target === 0 ? "" : `translate3d(${g.target}px, 0, 0)`;
    };

    const requestPaint = () => {
      if (frameRef.current === null) frameRef.current = requestAnimationFrame(paint);
    };

    const guardClicks = () => { guardUntilRef.current = Date.now() + CLICK_GUARD_MS; };

    const settle = (shell: HTMLElement, track: HTMLElement, side: "leading" | "trailing" | null) => {
      if (frameRef.current !== null) { cancelAnimationFrame(frameRef.current); frameRef.current = null; }
      shell.classList.remove("is-armed");
      if (side === null) {
        track.style.transform = "";
        shell.removeAttribute("data-swipe");
        setTrayOpen(shell, null);
        if (openRef.current === shell) openRef.current = null;
        return;
      }
      track.style.transform = `translate3d(${side === "leading" ? ACTION_W : -ACTION_W}px, 0, 0)`;
      shell.dataset.swipe = side;
      setTrayOpen(shell, side);
      openRef.current = shell;
    };

    const onTouchStart = (event: TouchEvent) => {
      if (!enabledRef.current) return;
      if (event.touches.length !== 1) {
        // A second finger is a pinch or a scroll, never this gesture.
        const g = gestureRef.current;
        if (g) { g.track.classList.remove("is-swiping"); settle(g.shell, g.track, null); gestureRef.current = null; }
        return;
      }
      const target = event.target as Element | null;
      if (!target || isPageZoomed()) return;
      // The tray's own buttons, and anything else that handles a tap itself,
      // are not draggable surfaces.
      if (target.closest(`.${SWIPE_TRAY_CLASS}, button, a, input, select, textarea, [data-swipe-ignore]`)) return;
      const shell = target.closest<HTMLElement>(`.${SWIPE_SHELL_CLASS}`);
      const track = shell?.querySelector<HTMLElement>(`.${SWIPE_TRACK_CLASS}`);
      const id = shell?.dataset.swipeRowId;
      if (!shell || !track || !id) return;

      const open = openRef.current;
      if (open && open !== shell) close();

      const touch = event.touches[0];
      const wasOpen = shell.dataset.swipe;
      gestureRef.current = {
        shell,
        track,
        id,
        hasLeading: shell.dataset.swipeLeading === "true",
        startX: touch.clientX,
        startY: touch.clientY,
        base: wasOpen === "leading" ? ACTION_W : wasOpen === "trailing" ? -ACTION_W : 0,
        axis: "",
        target: wasOpen === "leading" ? ACTION_W : wasOpen === "trailing" ? -ACTION_W : 0,
        lastX: touch.clientX,
        lastT: event.timeStamp,
        velocity: 0,
        width: track.getBoundingClientRect().width || window.innerWidth,
        armed: false,
      };
    };

    const onTouchMove = (event: TouchEvent) => {
      const g = gestureRef.current;
      if (!g || event.touches.length !== 1) return;
      const touch = event.touches[0];
      const dx = touch.clientX - g.startX;
      const dy = touch.clientY - g.startY;

      if (g.axis === "") {
        if (Math.abs(dx) < AXIS_SLOP && Math.abs(dy) < AXIS_SLOP) return;
        // A list scrolls far more often than it is swiped, so the vertical
        // reading wins ties and ends the gesture outright.
        if (Math.abs(dy) >= Math.abs(dx)) { gestureRef.current = null; return; }
        g.axis = "x";
        g.track.classList.add("is-swiping");
        guardClicks();
      }

      const dt = event.timeStamp - g.lastT;
      if (dt > 0) g.velocity = (touch.clientX - g.lastX) / dt;
      g.lastX = touch.clientX;
      g.lastT = event.timeStamp;

      const raw = g.base + dx;
      // Only an edge with an action behind it gives. The other one resists
      // from zero, so the row can be nudged but never hangs open on nothing.
      const side = raw > 0 ? "leading" : "trailing";
      let offset: number;
      if (side === "leading") {
        // With a full swipe on offer the row travels freely, but never past
        // its own width: the tray behind it is exactly one row wide.
        offset = g.hasLeading
          ? (commitRef.current
            ? Math.min(raw, g.width)
            : Math.min(raw, ACTION_W + (raw - ACTION_W) * RUBBER))
          : raw * RUBBER * 0.5;
      } else {
        offset = Math.max(raw, -ACTION_W + (raw + ACTION_W) * RUBBER);
      }
      g.target = offset;

      const revealed = offset > 0 ? "leading" : offset < 0 ? "trailing" : null;
      if (revealed && g.shell.dataset.swipe !== revealed) g.shell.dataset.swipe = revealed;

      // The full swipe announces itself before the finger lifts: the tray
      // takes over the row and the phone gives the same short tick a native
      // list does, so the commit is never a surprise.
      const armed = !!commitRef.current && g.hasLeading && offset >= g.width * FULL_SWIPE_AT;
      if (armed !== g.armed) {
        g.armed = armed;
        g.shell.classList.toggle("is-armed", armed);
        if (armed) navigator.vibrate?.(6);
      }

      if (event.cancelable) event.preventDefault();
      requestPaint();
    };

    const finish = (cancelled: boolean) => {
      const g = gestureRef.current;
      gestureRef.current = null;
      if (!g) return;
      g.track.classList.remove("is-swiping");
      if (g.axis !== "x") {
        settle(g.shell, g.track, (g.shell.dataset.swipe as "leading" | "trailing" | undefined) ?? null);
        return;
      }
      guardClicks();
      if (cancelled) { settle(g.shell, g.track, null); return; }

      if (g.armed && commitRef.current) {
        // Run it, then let the row slide home under the tray that did it,
        // the same beat as a message flying back after a flag.
        settle(g.shell, g.track, null);
        navigator.vibrate?.(10);
        commitRef.current(g.id);
        return;
      }

      const { target: offset, velocity } = g;
      const flick = Math.abs(velocity) >= FLICK && Math.sign(velocity) === Math.sign(offset);
      const opens = Math.abs(offset) >= OPEN_AT || flick;
      const side = offset > 0 ? "leading" : "trailing";
      if (!opens || (side === "leading" && !g.hasLeading)) { settle(g.shell, g.track, null); return; }
      settle(g.shell, g.track, side);
      navigator.vibrate?.(4);
    };

    const onTouchEnd = () => finish(false);
    const onTouchCancel = () => finish(true);

    // A click that ends a swipe, or one aimed at a row that is standing open,
    // belongs to the gesture, not to the paper underneath it.
    const onClickCapture = (event: MouseEvent) => {
      const target = event.target as Element | null;
      if (target?.closest(`.${SWIPE_TRAY_CLASS}`)) return;
      const onOpenRow = !!openRef.current && !!target?.closest(`.${SWIPE_SHELL_CLASS}`)
        && target.closest(`.${SWIPE_SHELL_CLASS}`) === openRef.current;
      if (!isSuppressingClick() && !onOpenRow) return;
      event.preventDefault();
      event.stopPropagation();
      guardUntilRef.current = 0;
      close();
    };

    // Scrolling the list, or touching anything outside the open row, closes
    // it: an open row is a transient state, not a mode to get stuck in.
    const onScroll = () => { if (openRef.current && !gestureRef.current) close(); };
    const onPointerDown = (event: PointerEvent) => {
      if (!openRef.current) return;
      const target = event.target as Element | null;
      if (target?.closest(`.${SWIPE_SHELL_CLASS}`) === openRef.current) return;
      // The touch that closes an open row is spent on closing it: it must not
      // also open whatever paper it happened to land on.
      guardClicks();
      close();
    };

    list.addEventListener("touchstart", onTouchStart, { passive: true });
    list.addEventListener("touchmove", onTouchMove, { passive: false });
    list.addEventListener("touchend", onTouchEnd, { passive: true });
    list.addEventListener("touchcancel", onTouchCancel, { passive: true });
    list.addEventListener("click", onClickCapture, true);
    window.addEventListener("scroll", onScroll, { passive: true, capture: true });
    document.addEventListener("pointerdown", onPointerDown, true);

    return () => {
      list.removeEventListener("touchstart", onTouchStart);
      list.removeEventListener("touchmove", onTouchMove);
      list.removeEventListener("touchend", onTouchEnd);
      list.removeEventListener("touchcancel", onTouchCancel);
      list.removeEventListener("click", onClickCapture, true);
      window.removeEventListener("scroll", onScroll, true);
      document.removeEventListener("pointerdown", onPointerDown, true);
      if (frameRef.current !== null) { cancelAnimationFrame(frameRef.current); frameRef.current = null; }
      const g = gestureRef.current;
      if (g) g.track.classList.remove("is-swiping");
      gestureRef.current = null;
      close();
    };
  }, [close, enabled, isSuppressingClick, list]);

  const attach = useCallback((el: HTMLElement | null) => setList(el), []);

  // Stable: the list's ref callback is built from this, and a new identity on
  // every render would detach and re-attach the list on every render with it.
  return useMemo(() => ({ attach, close, isSuppressingClick }), [attach, close, isSuppressingClick]);
}
