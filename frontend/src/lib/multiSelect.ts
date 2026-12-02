// Shift / Ctrl(Cmd)-click multi-selection, kept free of React so the rules are
// unit-testable and the same semantics can back any list view.
//
// Semantics (matching what users expect from file managers and mail clients):
//   • plain or toggle click → flip the clicked row, which becomes the anchor
//   • shift click           → add every selectable row between the anchor and
//                             the clicked row, leaving the anchor in place so a
//                             second shift-click re-extends from the same point

export interface MultiSelectMods {
  /** Shift held: extend from the anchor to the clicked row. */
  shiftKey: boolean;
  /** Ctrl (or Cmd on macOS) held: toggle just the clicked row. */
  toggleKey: boolean;
}

// macOS reserves Ctrl-click for the context menu, so the "add one" modifier is
// Cmd there and Ctrl everywhere else.
const IS_MAC =
  typeof navigator !== "undefined" && /Mac|iPhone|iPad|iPod/.test(navigator.platform || navigator.userAgent);

/** Label for the toggle modifier, for hints and help text. */
export const TOGGLE_KEY_LABEL = IS_MAC ? "\u2318" : "Ctrl";

/** Read the selection modifiers off a mouse event. */
export function readMultiSelectMods(e: { shiftKey: boolean; ctrlKey: boolean; metaKey: boolean }): MultiSelectMods {
  return { shiftKey: e.shiftKey, toggleKey: IS_MAC ? e.metaKey : e.ctrlKey };
}

export interface MultiSelectInput {
  /** Every visible row id, in the order they are rendered. */
  orderedIds: readonly string[];
  /** Ids eligible for selection — shared (collaborator-owned) docs are not. */
  selectableIds: ReadonlySet<string>;
  /** Current selection. */
  selected: ReadonlySet<string>;
  /** Row the last non-shift click landed on, or null. */
  anchorId: string | null;
  /** Row that was just clicked. */
  targetId: string;
  mods: MultiSelectMods;
}

export interface MultiSelectResult {
  selected: Set<string>;
  anchorId: string | null;
}

export function applyMultiSelect({
  orderedIds,
  selectableIds,
  selected,
  anchorId,
  targetId,
  mods,
}: MultiSelectInput): MultiSelectResult {
  // Clicking a row that can't take part (a shared doc) leaves everything as-is.
  if (!selectableIds.has(targetId)) return { selected: new Set(selected), anchorId };

  if (mods.shiftKey && anchorId !== null && anchorId !== targetId) {
    const from = orderedIds.indexOf(anchorId);
    const to = orderedIds.indexOf(targetId);
    // The anchor can sit on another page (or have been filtered away); with no
    // range to walk, fall back to a plain toggle of the clicked row.
    if (from !== -1 && to !== -1) {
      const [lo, hi] = from < to ? [from, to] : [to, from];
      const next = new Set(selected);
      for (const id of orderedIds.slice(lo, hi + 1)) {
        if (selectableIds.has(id)) next.add(id);
      }
      return { selected: next, anchorId };
    }
  }

  const next = new Set(selected);
  if (next.has(targetId)) next.delete(targetId);
  else next.add(targetId);
  return { selected: next, anchorId: targetId };
}
