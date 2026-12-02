import { useCallback, useRef } from "react";

/**
 * Long-press on a touchscreen.
 *
 * In the library a hold on a row starts selecting, the way a phone's own
 * photo and mail lists do: the held row is the first one picked, and a tap
 * picks each one after it. (The row's menu is a swipe away, and in the
 * paper's sheet.)
 *
 * The press is abandoned as soon as the finger moves (that is a scroll or a
 * row swipe, and both must keep working) or a second finger lands. Shortly
 * after the finger lands the element gets `data-pressing`, so the row can sink
 * in while the hold arms: iOS has no `navigator.vibrate`, and without a
 * visible build-up the selection would appear out of nowhere.
 */

const HOLD_MS = 450;
/** When the row starts to show that a hold is arming. */
const ARM_MS = 150;
/** How far the finger may drift and still count as a press, not a scroll. */
const MOVE_TOLERANCE = 10;

export function useLongPress(
  onLongPress: (el: HTMLElement, point: { clientX: number; clientY: number }) => void,
  enabled = true,
) {
  const timers = useRef<ReturnType<typeof setTimeout>[]>([]);
  const origin = useRef({ x: 0, y: 0 });
  const target = useRef<HTMLElement | null>(null);

  const cancel = useCallback(() => {
    for (const t of timers.current) clearTimeout(t);
    timers.current = [];
    target.current?.removeAttribute("data-pressing");
    target.current = null;
  }, []);

  const onTouchStart = useCallback((e: React.TouchEvent<HTMLElement>) => {
    cancel();
    if (!enabled || e.touches.length !== 1) return;
    const t = e.touches[0];
    const el = e.currentTarget;
    origin.current = { x: t.clientX, y: t.clientY };
    target.current = el;
    timers.current.push(setTimeout(() => el.setAttribute("data-pressing", ""), ARM_MS));
    timers.current.push(setTimeout(() => {
      timers.current = [];
      el.removeAttribute("data-pressing");
      target.current = null;
      // The buzz is what says "this was deliberate" where the phone has one.
      navigator.vibrate?.(8);
      // Lifting the finger still produces a click, and that click would act
      // on the row a second time. Swallow the one that ends this press, and
      // stop listening either way so an unrelated tap later is not eaten too.
      const swallow = (ev: Event) => { ev.preventDefault(); ev.stopPropagation(); };
      document.addEventListener("click", swallow, { capture: true, once: true });
      setTimeout(() => document.removeEventListener("click", swallow, { capture: true }), 800);
      onLongPress(el, { clientX: origin.current.x, clientY: origin.current.y });
    }, HOLD_MS));
  }, [cancel, enabled, onLongPress]);

  const onTouchMove = useCallback((e: React.TouchEvent) => {
    if (!target.current) return;
    const t = e.touches[0];
    if (!t) { cancel(); return; }
    if (Math.abs(t.clientX - origin.current.x) > MOVE_TOLERANCE
      || Math.abs(t.clientY - origin.current.y) > MOVE_TOLERANCE) {
      cancel();
    }
  }, [cancel]);

  return enabled
    ? { onTouchStart, onTouchMove, onTouchEnd: cancel, onTouchCancel: cancel }
    : {};
}

export default useLongPress;
