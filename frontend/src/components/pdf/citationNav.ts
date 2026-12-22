/**
 * Moving an open PDF to another cited passage.
 *
 * A viewer opens on the first passage it is sent to (its pages held back until
 * the jump lands). Every later citation into the same paper moves the same
 * viewer, with its document and drawn pages, from where the reader is: no
 * reload, no trip back through page one, and no movement at all when the
 * passage is already on screen.
 */

/**
 * The key of one citation request. A viewer that sees it change is being sent
 * somewhere; `request` changes with every click, so clicking the passage that
 * is already open again counts too.
 */
export function citationNavKey(text: string | undefined, page: number | undefined, request: number | undefined): string {
  return `${page ?? ""}\u0000${request ?? ""}\u0000${text?.trim() ?? ""}`;
}

/** The scroll a move within the open document uses: none for a reader who asked for reduced motion. */
export function citationScrollBehavior(): ScrollBehavior {
  const reduce = typeof window !== "undefined"
    && typeof window.matchMedia === "function"
    && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  return reduce ? "instant" : "smooth";
}

/**
 * Whether the band from `top` to `bottom` (CSS px from the top of the scroll
 * root's visible area) is wholly on screen. A pixel or two either way counts:
 * a passage a previous jump placed sits on the edge it was placed against.
 */
export function bandInView(top: number, bottom: number, viewHeight: number, slack = 2): boolean {
  return top >= -slack && bottom <= viewHeight + slack;
}

/**
 * Whether a page whose box runs from `top` to `bottom` (as above) is the one
 * being read: it covers the middle of the screen. For a citation whose quote
 * can't be found, which can only be sent to its page.
 */
export function pageInView(top: number, bottom: number, viewHeight: number): boolean {
  const middle = viewHeight / 2;
  return top <= middle && bottom >= middle;
}
