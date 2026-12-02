import type { UserDocument } from "../types/library";

export interface ReadingProgress {
  pct: number;       // 1..100, never 0 (return null instead)
  read: number;      // pages reached
  total: number;     // total pages
  finished: boolean; // pct >= 100
}

// Returns the % read for a document, or null when it should not be shown
// (no page count, or user has not started reading yet).
export function readingProgress(doc: Pick<UserDocument, "page_count" | "read_pages_max"> | null | undefined): ReadingProgress | null {
  if (!doc) return null;
  const total = doc.page_count ?? 0;
  if (total <= 0) return null;
  const read = Math.max(0, doc.read_pages_max ?? 0);
  if (read <= 0) return null;
  const pct = Math.min(100, Math.round((read / total) * 100));
  return { pct, read, total, finished: pct >= 100 };
}
