import { useEffect } from "react";
import { isPageZoomed } from "../lib/pageZoom";

/**
 * Tracks the on-screen keyboard for the phone layout.
 *
 * Three things are published on <html>:
 *
 *  - `--kb-inset`: how much of the layout viewport the keyboard covers.
 *    `interactive-widget=resizes-content` in the viewport meta handles this
 *    for us on Chrome: the layout viewport shrinks and anything docked to the
 *    bottom rises with it, so this stays 0 there. Safari ignores that hint and
 *    slides the keyboard over a viewport that does not move; the visual
 *    viewport knows by how much, and that difference is what CSS adds. Only
 *    while a text field has focus: the visual viewport also moves with
 *    Safari's toolbar, a pinch zoom and the bounce at the end of the page,
 *    and nothing docked to the bottom should move with those.
 *
 *  - `.kb-open`: a text field has focus on a touch screen, so the keyboard is
 *    (about to be) up. The tab bar hides while it is: on Chrome it would ride
 *    on top of the keyboard and eat a sixth of what is left of the screen, and
 *    on Safari it sits under the keyboard while everything docked above it
 *    keeps its height in reserve: an empty band between composer and keys.
 *    The phone stylesheet zeroes `--tabbar-h` and `--safe-bottom` under this
 *    class, so every offset built from them collapses with it.
 *
 *  - `.page-zoomed`: the page is pinched larger, and one finger moves around
 *    it, over rows that otherwise keep a sideways drag for their actions.
 *
 * Mounted once, by the app shell.
 */

const TEXT_INPUT_TYPES = new Set(["", "text", "search", "email", "url", "tel", "password", "number"]);

function isTextEntry(el: Element | null): boolean {
  if (!el) return false;
  if (el instanceof HTMLTextAreaElement) return !el.readOnly;
  if (el instanceof HTMLInputElement) return !el.readOnly && TEXT_INPUT_TYPES.has(el.type);
  return el instanceof HTMLElement && el.isContentEditable;
}

export function useKeyboardInset() {
  useEffect(() => {
    const root = document.documentElement;
    const coarse = typeof window.matchMedia === "function" ? window.matchMedia("(pointer: coarse)") : null;
    const vv = window.visualViewport;

    let inset = 0;
    const update = () => {
      const typing = isTextEntry(document.activeElement);
      if (vv) {
        // `offsetTop` is included because iOS scrolls the visual viewport up
        // rather than resizing it when a field near the bottom takes focus.
        // It goes negative in the bounce at the top of the page.
        // Pinched larger, the page shows less of itself and moves about.
        const zoomed = isPageZoomed();
        const covered = window.innerHeight - vv.height * (vv.scale || 1) - (zoomed ? 0 : Math.max(0, vv.offsetTop));
        root.classList.toggle("page-zoomed", zoomed);
        inset = typing ? Math.max(0, Math.round(covered)) : 0;
        root.style.setProperty("--kb-inset", `${inset}px`);
      }
      root.classList.toggle("kb-open", typing && (inset > 0 || !!coarse?.matches));
    };

    // Focus moves field to field through a blur, so the check waits a tick
    // rather than dropping the class (and flashing the tab bar) in between.
    let focusTimer: number | undefined;
    const onFocusChange = () => {
      window.clearTimeout(focusTimer);
      focusTimer = window.setTimeout(update, 0);
    };

    update();
    vv?.addEventListener("resize", update);
    vv?.addEventListener("scroll", update);
    document.addEventListener("focusin", onFocusChange);
    document.addEventListener("focusout", onFocusChange);
    return () => {
      window.clearTimeout(focusTimer);
      vv?.removeEventListener("resize", update);
      vv?.removeEventListener("scroll", update);
      document.removeEventListener("focusin", onFocusChange);
      document.removeEventListener("focusout", onFocusChange);
      root.style.removeProperty("--kb-inset");
      root.classList.remove("kb-open", "page-zoomed");
    };
  }, []);
}
