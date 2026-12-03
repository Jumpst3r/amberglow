/** Compact page list with ellipses: always shows first/last/current ±1.
 *  Returned numbers are 0-based page indices; "…" marks an omitted range. */
export function pageList(current: number, totalPages: number): (number | "…")[] {
  const wanted = new Set([0, totalPages - 1, current, current - 1, current + 1]);
  const sorted = [...wanted].filter((p) => p >= 0 && p < totalPages).sort((a, b) => a - b);
  const out: (number | "…")[] = [];
  let prev: number | null = null;
  for (const p of sorted) {
    if (prev !== null && p - prev > 1) out.push("…");
    out.push(p);
    prev = p;
  }
  return out;
}
