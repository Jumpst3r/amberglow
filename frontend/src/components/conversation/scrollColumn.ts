/**
 * Scrolls the answer column so `el` sits at its top, as far as the column
 * can scroll. On a desktop the column is its own scroller; stacked (phone,
 * narrow window) the page scrolls. Unlike scrollIntoView this moves only that
 * one scroller, never the workspace around it, which would drag the source
 * rail off screen.
 */
export function scrollToTopOfColumn(el: HTMLElement | null, column: HTMLElement | null, smooth: boolean) {
  if (!el) return;
  const behavior: ScrollBehavior = smooth ? "smooth" : "auto";
  const margin = parseFloat(getComputedStyle(el).scrollMarginTop) || 0;
  const columnScrolls = !!column && /(auto|scroll)/.test(getComputedStyle(column).overflowY) && column.scrollHeight > column.clientHeight;
  if (column && columnScrolls) {
    const delta = el.getBoundingClientRect().top - column.getBoundingClientRect().top - margin;
    if (Math.abs(delta) > 1) column.scrollTo({ top: column.scrollTop + delta, behavior });
    return;
  }
  const delta = el.getBoundingClientRect().top - margin;
  if (Math.abs(delta) > 1) window.scrollTo({ top: window.scrollY + delta, behavior });
}
