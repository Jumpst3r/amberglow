import { useEffect, type RefObject } from "react";

/**
 * Brings a question that has just opened into view, all of it, and puts the
 * focus on one of its controls. A row at the panel's foot opens its question
 * below the fold, and focusing alone scrolls only the control into view.
 */
export function useReveal(
  block: RefObject<HTMLElement | null>,
  focus: RefObject<HTMLElement | null>,
  open = true,
) {
  useEffect(() => {
    if (!open) return;
    focus.current?.focus({ preventScroll: true });
    block.current?.scrollIntoView?.({ block: "nearest" });
  }, [block, focus, open]);
}
