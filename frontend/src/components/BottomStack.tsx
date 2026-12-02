import type { ReactNode } from "react";
import { createPortal } from "react-dom";

/**
 * One shelf at the bottom of the screen for everything transient: the
 * importing tray, the undo trays and the toasts.
 *
 * Each of these used to position itself, at its own `bottom`, with its own
 * z-index. On a phone that put them under the tab bar — the delete tray's Undo
 * could not be reached — and when two were up at once they were drawn on top
 * of each other. Portalled into one fixed column instead, they stack, and the
 * column alone knows where the bottom chrome ends (`--bottom-chrome`).
 *
 * The host is created on first use rather than rendered by App, so a child
 * that mounts in the same commit as the app shell still finds it.
 */
function host(): HTMLElement {
  let el = document.getElementById("bottom-stack");
  if (!el) {
    el = document.createElement("div");
    el.id = "bottom-stack";
    el.className = "bottom-stack";
    document.body.appendChild(el);
    // Publish the shelf's height so scrolling content can clear it: without
    // this the last rows of a list sit under the tray for as long as an
    // import runs, and cannot be scrolled out from under it.
    if (typeof ResizeObserver !== "undefined") {
      const shelf = el;
      new ResizeObserver(() => {
        const h = shelf.childElementCount ? shelf.getBoundingClientRect().height : 0;
        document.documentElement.style.setProperty("--bottom-stack-h", `${Math.ceil(h)}px`);
      }).observe(shelf);
    }
    bindSwipeDismiss(el);
  }
  return el;
}

/**
 * Sideways swipe dismisses a message, the way a phone's own notifications go.
 * Opt-in per child: `data-swipe-dismiss` on the message and `data-dismiss` on
 * the control that closes it, which the swipe presses once the message is
 * off-screen — so the close path is the same one a tap takes.
 */
function bindSwipeDismiss(shelf: HTMLElement) {
  let target: HTMLElement | null = null;
  let x0 = 0, y0 = 0, dx = 0;
  let axis: "x" | "y" | null = null;
  const reset = () => { target = null; axis = null; dx = 0; };
  shelf.addEventListener("touchstart", (e) => {
    const t = (e.target as HTMLElement).closest<HTMLElement>("[data-swipe-dismiss]");
    if (!t || e.touches.length !== 1) return;
    target = t; x0 = e.touches[0].clientX; y0 = e.touches[0].clientY; dx = 0; axis = null;
    t.style.transition = "none";
  }, { passive: true });
  shelf.addEventListener("touchmove", (e) => {
    if (!target) return;
    const mx = e.touches[0].clientX - x0, my = e.touches[0].clientY - y0;
    if (!axis && Math.hypot(mx, my) > 10) axis = Math.abs(mx) > Math.abs(my) ? "x" : "y";
    if (axis !== "x") return;
    dx = mx;
    target.style.transform = `translateX(${dx}px)`;
    target.style.opacity = String(Math.max(0, 1 - Math.abs(dx) / (target.offsetWidth * 0.9)));
  }, { passive: true });
  const end = () => {
    const t = target;
    if (!t) return;
    const out = axis === "x" && Math.abs(dx) > Math.min(96, t.offsetWidth * 0.3);
    t.style.transition = "transform var(--dur-2) var(--ease-out), opacity var(--dur-2) var(--ease-out)";
    if (out) {
      t.style.transform = `translateX(${Math.sign(dx) * t.offsetWidth * 1.1}px)`;
      t.style.opacity = "0";
      window.setTimeout(() => t.querySelector<HTMLElement>("[data-dismiss]")?.click(), 180);
    } else {
      t.style.transform = "";
      t.style.opacity = "";
    }
    reset();
  };
  shelf.addEventListener("touchend", end);
  shelf.addEventListener("touchcancel", end);
}

export default function BottomStack({ children }: { children: ReactNode }) {
  if (typeof document === "undefined") return null;
  return createPortal(children, host());
}
