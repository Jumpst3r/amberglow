/** Ranks commands: a prefix match beats a word-start match beats a substring. */
export function rankCommands<T extends { label: string; haystack: string }>(items: T[], query: string, limit = 12): T[] {
  const q = query.trim().toLowerCase();
  if (!q) return items.slice(0, limit);
  const scored: { item: T; score: number }[] = [];
  for (const item of items) {
    const label = item.label.toLowerCase();
    const hay = item.haystack.toLowerCase();
    let score = -1;
    if (label.startsWith(q)) score = 3;
    else if (label.split(/[\s@._-]+/).some((w) => w.startsWith(q))) score = 2;
    else if (hay.includes(q)) score = 1;
    if (score >= 0) scored.push({ item, score });
  }
  scored.sort((a, b) => b.score - a.score || a.item.label.localeCompare(b.item.label));
  return scored.slice(0, limit).map((s) => s.item);
}
