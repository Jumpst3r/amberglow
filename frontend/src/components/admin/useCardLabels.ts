import { useLayoutEffect, useRef } from "react";

/**
 * Labels every body cell with its column's heading (data-label), so on a
 * phone a table with the admin-table--auto class can lay each row out as a
 * card of "label · value" pairs instead of scrolling sideways. Runs after
 * every render of the owner, which is when its rows can have changed.
 */
export function useCardLabels() {
  const ref = useRef<HTMLTableElement>(null);
  useLayoutEffect(() => {
    const t = ref.current;
    if (!t) return;
    const heads = Array.from(t.querySelectorAll("thead th")).map((th) => (th.getAttribute("aria-label") || th.textContent || "").replace(/[↑↓]/g, "").trim());
    t.querySelectorAll("tbody tr").forEach((tr) => {
      Array.from(tr.children).forEach((td, i) => {
        if (heads[i]) td.setAttribute("data-label", heads[i]);
        else td.removeAttribute("data-label");
      });
    });
  });
  return ref;
}
