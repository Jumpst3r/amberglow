/**
 * The "Add to collections" sheet's arithmetic, for one paper or a selection.
 *
 * Each collection row is a three-way tick: every paper in it ("on"), none
 * ("off"), or some ("mixed"). A mixed row the reader leaves alone leaves each
 * paper as it was, so saving a selection never files papers into, or out of,
 * a collection the reader did not touch.
 */

export type Tick = "on" | "off" | "mixed";

/** The tick each collection starts on, from each paper's current filings. */
export function initialTicks(memberships: readonly (readonly string[])[]): Map<string, Tick> {
  const counts = new Map<string, number>();
  for (const filings of memberships) {
    for (const path of new Set(filings)) counts.set(path, (counts.get(path) ?? 0) + 1);
  }
  const ticks = new Map<string, Tick>();
  for (const [path, n] of counts) ticks.set(path, n === memberships.length ? "on" : "mixed");
  return ticks;
}

/** What a tap does: a mixed row becomes all, then none, then all again. */
export function nextTick(tick: Tick | undefined): Tick {
  return tick === "on" ? "off" : "on";
}

/** A paper's filings once the ticks are applied: the ones it keeps, in their
 *  order (the first is its primary collection), then the ones added, in the
 *  order the sheet lists them, then a new collection typed in. */
export function resultingFilings(
  current: readonly string[], ticks: ReadonlyMap<string, Tick>, order: readonly string[], extra = "",
): string[] {
  const out = current.filter((path) => ticks.get(path) !== "off");
  for (const path of order) {
    if (ticks.get(path) === "on" && !out.includes(path)) out.push(path);
  }
  for (const [path, tick] of ticks) {
    if (tick === "on" && !out.includes(path)) out.push(path);
  }
  const typed = extra.trim();
  if (typed && !out.includes(typed)) out.push(typed);
  return out;
}

/** The Unfiled row's tick: on when every paper would end up in no collection,
 *  mixed when some would. */
export function unfiledTick(
  memberships: readonly (readonly string[])[], ticks: ReadonlyMap<string, Tick>, order: readonly string[], extra = "",
): Tick {
  if (memberships.length === 0) return "off";
  const unfiled = memberships.filter((m) => resultingFilings(m, ticks, order, extra).length === 0).length;
  return unfiled === 0 ? "off" : unfiled === memberships.length ? "on" : "mixed";
}

/** The writes a save needs: papers grouped by the set of collections they end
 *  up in, leaving out the ones that do not change. */
export function planCollectionUpdates(
  ids: readonly string[], memberships: readonly (readonly string[])[], ticks: ReadonlyMap<string, Tick>,
  order: readonly string[], extra = "",
): { ids: string[]; paths: string[] }[] {
  const groups = new Map<string, { ids: string[]; paths: string[] }>();
  ids.forEach((id, i) => {
    const current = memberships[i] ?? [];
    const paths = resultingFilings(current, ticks, order, extra);
    const same = paths.length === new Set(current).size && paths.every((p) => current.includes(p));
    if (same) return;
    const key = JSON.stringify(paths);
    const group = groups.get(key);
    if (group) group.ids.push(id);
    else groups.set(key, { ids: [id], paths });
  });
  return [...groups.values()];
}
