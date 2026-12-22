import type { CSSProperties } from "react";
import { watchStatus, type WatchStatus, type WatchlistWatch } from "./watchlist";

/**
 * The Watching tables' columns, the order the papers' "found" column reads
 * in, and a watch's standing in a word. Heads and rows share one track list,
 * worked out here from the table's measured width.
 */

export type PaperColumn = "title" | "authors" | "venue" | "year" | "cited" | "from" | "actions";
export type TopicColumn = "title" | "collection" | "status" | "papers" | "new" | "actions";
export type AuthorColumn = "title" | "affiliation" | "papers" | "new" | "actions";

const TRACKS: Record<string, string> = {
  title: "minmax(10rem, 1fr)",
  from: "minmax(6rem, 9rem)",
  authors: "minmax(6rem, 9rem)",
  venue: "minmax(5rem, 7.5rem)",
  year: "3.25rem",
  cited: "4.5rem",
  collection: "minmax(6rem, 12rem)",
  status: "minmax(5rem, 9rem)",
  affiliation: "minmax(8rem, 1fr)",
  papers: "4rem",
  new: "3.5rem",
  actions: "var(--wch-actions-w, 3.25rem)",
};

export function trackList(cols: readonly string[]): CSSProperties {
  return { "--dsc-cols": cols.map((c) => TRACKS[c]).join(" ") } as CSSProperties;
}

/**
 * Which paper columns a list this wide can hold: the library's own (title,
 * authors, venue, year), then the citation count, then "From", the topic or
 * author that found it. The title never leaves. "From" also goes when the
 * list is already narrowed to one topic or author, where it would say the
 * same thing on every row.
 */
export function paperColumns(width: number, oneSource: boolean): PaperColumn[] {
  const cols: PaperColumn[] = ["title"];
  if (width >= 600) cols.push("authors");
  if (width >= 800) cols.push("venue");
  if (width >= 420) cols.push("year");
  if (width >= 960) cols.push("cited");
  if (!oneSource && width >= 720) cols.push("from");
  cols.push("actions");
  return cols;
}

export function topicColumns(width: number): TopicColumn[] {
  const cols: TopicColumn[] = ["title"];
  if (width >= 520) cols.push("collection");
  if (width >= 700) cols.push("status");
  cols.push("papers");
  if (width >= 420) cols.push("new");
  cols.push("actions");
  return cols;
}

export function authorColumns(width: number): AuthorColumn[] {
  const cols: AuthorColumn[] = ["title"];
  if (width >= 560) cols.push("affiliation");
  cols.push("papers");
  if (width >= 420) cols.push("new");
  cols.push("actions");
  return cols;
}

const STATUS: Record<Exclude<WatchStatus, "ok">, { label: string; note: string; warn?: boolean }> = {
  pending: { label: "Searching", note: "Looking for its first papers. This can take a few minutes." },
  paused: { label: "Paused", note: "Not looking for new papers. Resume it from its menu." },
  orphaned: { label: "Needs a collection", note: "Its collection was removed from your library. Edit it to choose another.", warn: true },
  error: { label: "Retrying", note: "The last search didn't go through. It will try again automatically." },
};

export function statusOf(w: WatchlistWatch, known: ReadonlySet<string> | null) {
  const s = watchStatus(w, known);
  return s === "ok" ? null : { key: s, ...STATUS[s] };
}

// ── Formatting ─────────────────────────────────────────────────────

/** "2026-11-03" → "3 Nov 2026"; anything else is shown as it came. */
export function formatDate(iso: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(iso);
  if (!m) return iso;
  const d = new Date(Date.UTC(+m[1], +m[2] - 1, +m[3]));
  return d.toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });
}
