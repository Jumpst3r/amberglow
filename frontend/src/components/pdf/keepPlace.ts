import { flushSync } from "react-dom";
import { holdPagePictures } from "./pageBackdrop";

const PAGE_SLOT_SELECTOR = ".pdf-page-slot";

/**
 * Lay the pages out at another width (the phone was turned) with the same line
 * at the top of the surface. Synchronous, like a zoom's commit: a drawn page
 * has no height between its new width and its next drawing, and a scroll worked
 * out in that gap lands pages away.
 */
function relayoutKeepingPlace(root: HTMLElement, relayout: () => void): void {
  const top = root.getBoundingClientRect().top;
  const slot = root.scrollTop > 0
    ? [...root.querySelectorAll<HTMLElement>(PAGE_SLOT_SELECTOR)].find((el) => el.getBoundingClientRect().bottom > top)
    : undefined;
  const before = slot?.getBoundingClientRect();
  const left = root.scrollLeft;
  holdPagePictures(root);
  flushSync(relayout);
  if (!slot || !before?.height || !before.width) return;
  const after = slot.getBoundingClientRect();
  root.scrollTo({
    top: root.scrollTop + after.top + ((top - before.top) / before.height) * after.height - root.getBoundingClientRect().top,
    left: left * (after.width / before.width),
    // Reading mode's body scrolls smoothly by default.
    behavior: "instant",
  });
}

/** Report a surface's width now and whenever it changes. Returns the cleanup. */
export function measureWidth(el: HTMLElement, setWidth: (width: number) => void, keepPlace: boolean): () => void {
  let last = el.offsetWidth;
  if (last) setWidth(last);
  const observer = new ResizeObserver((entries) => {
    const width = entries[0]?.contentRect.width;
    if (!width || width === last) return;
    // A fraction of a pixel draws the same page: nothing to keep a place through.
    const redrawn = last > 0 && Math.round(width) !== Math.round(last);
    last = width;
    if (keepPlace && redrawn) relayoutKeepingPlace(el, () => setWidth(width));
    else setWidth(width);
  });
  observer.observe(el);
  return () => observer.disconnect();
}
