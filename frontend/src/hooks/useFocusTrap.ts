import { useEffect, useRef } from "react";

// Elements that can take keyboard focus. `[tabindex="-1"]` is excluded: those
// are programmatic focus targets, not stops on the Tab sequence.
const FOCUSABLE =
  'button:not([disabled]), [href], input:not([disabled]):not([type="hidden"]), ' +
  'textarea:not([disabled]), select:not([disabled]), summary, ' +
  '[tabindex]:not([tabindex="-1"])';

function focusableWithin(root: HTMLElement): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    // Skip anything hidden: a collapsed section's buttons are still in the
    // DOM, and tabbing to something invisible looks like focus vanishing.
    (el) => el.offsetParent !== null || el.getClientRects().length > 0,
  );
}

// Open traps, innermost last. Only the innermost answers Tab: with a dialog
// open over a side sheet, the sheet's trap would otherwise pull focus back out
// of the dialog.
const openTraps: symbol[] = [];

/**
 * Keeps keyboard focus inside an open dialog and restores it on close.
 *
 * Attach the returned ref to the dialog's outermost element. While `active`,
 * Tab and Shift+Tab cycle within it, focus moves to the first focusable child
 * (or the element matching `initialFocusSelector`) on open, and the element
 * that was focused beforehand is restored on close.
 *
 * This is what makes a `role="dialog"` actually modal for keyboard and screen
 * reader users: without it, Tab walks straight out into the page behind the
 * overlay, which is still visible but not operable.
 */
export function useFocusTrap<T extends HTMLElement = HTMLDivElement>(
  active: boolean,
  initialFocusSelector?: string,
) {
  const containerRef = useRef<T | null>(null);
  const previousFocusRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    if (!active) return;

    const trap = Symbol("focus-trap");
    openTraps.push(trap);
    previousFocusRef.current = (document.activeElement as HTMLElement) ?? null;

    // Defer so the dialog's children have mounted before we look for one.
    const timer = window.setTimeout(() => {
      const root = containerRef.current;
      if (!root) return;
      const preferred = initialFocusSelector
        ? root.querySelector<HTMLElement>(initialFocusSelector)
        : null;
      (preferred ?? focusableWithin(root)[0] ?? root).focus();
    }, 0);

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Tab" || openTraps[openTraps.length - 1] !== trap) return;
      const root = containerRef.current;
      if (!root) return;
      const focusables = focusableWithin(root);
      if (focusables.length === 0) {
        // Nothing to cycle through: hold focus on the dialog itself rather
        // than letting Tab escape to the page behind.
        e.preventDefault();
        return;
      }
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      const activeEl = document.activeElement as HTMLElement | null;

      // Focus outside the dialog (a click on the backdrop, say) pulls back in.
      if (!activeEl || !root.contains(activeEl)) {
        e.preventDefault();
        (e.shiftKey ? last : first).focus();
        return;
      }
      if (e.shiftKey && activeEl === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && activeEl === last) {
        e.preventDefault();
        first.focus();
      }
    };

    document.addEventListener("keydown", onKeyDown);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener("keydown", onKeyDown);
      openTraps.splice(openTraps.indexOf(trap), 1);
      // Return focus to whatever opened the dialog, so the reader lands back
      // where they were rather than at the top of the document.
      previousFocusRef.current?.focus?.();
    };
  }, [active, initialFocusSelector]);

  return containerRef;
}
