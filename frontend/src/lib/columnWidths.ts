import { useCallback, useState } from "react";

/**
 * Widths the reader has dragged a table's columns to, in px, by column id.
 *
 * A column with no entry keeps the flexible track its table gives it; one the
 * reader has sized gets a fixed track at that width. The title is never sized
 * this way: it is the column that takes up whatever the others leave.
 *
 * Kept per table in localStorage — it is a per-viewer convenience, and every
 * read and write tolerates storage being unavailable.
 */
export type ColumnWidths = Record<string, number>;

export const MIN_COLUMN_WIDTH = 40;
export const MAX_COLUMN_WIDTH = 640;

export function clampColumnWidth(px: number): number {
  return Math.round(Math.min(MAX_COLUMN_WIDTH, Math.max(MIN_COLUMN_WIDTH, px)));
}

function load(key: string): ColumnWidths {
  try {
    const raw = localStorage.getItem(key);
    if (!raw) return {};
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    const out: ColumnWidths = {};
    for (const [id, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof v === "number" && Number.isFinite(v)) out[id] = clampColumnWidth(v);
    }
    return out;
  } catch {
    return {};
  }
}

function save(key: string, widths: ColumnWidths): void {
  try { localStorage.setItem(key, JSON.stringify(widths)); } catch { /* ignore */ }
}

/** The reader's column widths for one table, and a setter (`null` resets a column). */
export function useColumnWidths(storageKey: string): [ColumnWidths, (id: string, px: number | null) => void] {
  const [widths, setWidths] = useState<ColumnWidths>(() => load(storageKey));
  const setWidth = useCallback((id: string, px: number | null) => {
    setWidths((prev) => {
      const next = { ...prev };
      if (px == null) delete next[id];
      else next[id] = clampColumnWidth(px);
      save(storageKey, next);
      return next;
    });
  }, [storageKey]);
  return [widths, setWidth];
}
