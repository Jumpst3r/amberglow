import type { CSSProperties } from "react";

/**
 * The discovery table's columns: which ones a list of a given width can hold,
 * and the grid tracks they are laid out on. Heads and rows share one track
 * list, so they are worked out once, here, from the table's measured width.
 */

export type DiscoverColumn = "rank" | "title" | "authors" | "venue" | "year" | "cited" | "match" | "overlap" | "actions";

const TRACKS: Record<DiscoverColumn, string> = {
  rank: "1.75rem",
  title: "minmax(10rem, 1fr)",
  authors: "minmax(6rem, 10rem)",
  venue: "minmax(5rem, 9rem)",
  year: "3.25rem",
  cited: "4.5rem",
  match: "4.25rem",
  overlap: "5.25rem",
  actions: "1.5rem",
};

/**
 * Which columns a list this wide can hold.
 *
 * Columns leave from the least load-bearing end as the list narrows — which is
 * what happens every time a paper is opened and the pane takes its share. The
 * title, the rank and the overlap never leave: they are what the row is, where
 * it stands and why it is here.
 */
export function discoverColumns(width: number, hasSimilarity = false): DiscoverColumn[] {
  const cols: DiscoverColumn[] = ["rank", "title"];
  if (width >= 760) cols.push("authors");
  if (width >= 940) cols.push("venue");
  if (width >= 480) cols.push("year");
  if (width >= 600) cols.push("cited");
  // How close a paper is to the collection's subject, once the feed has
  // vectors to say: it goes before the citation count does.
  if (hasSimilarity && width >= 680) cols.push("match");
  cols.push("overlap", "actions");
  return cols;
}

/** Columns the reader can drag to a width of their own: not the rank, the
 *  title (which takes what is left) or the actions slot. */
export const RESIZABLE_DISCOVER_COLUMNS: ReadonlySet<DiscoverColumn> = new Set(["authors", "venue", "year", "cited", "match", "overlap"]);

export function discoverTrackList(cols: DiscoverColumn[], widths: Partial<Record<string, number>> = {}): CSSProperties {
  return {
    "--dsc-cols": cols.map((c) => (RESIZABLE_DISCOVER_COLUMNS.has(c) && widths[c] ? `${widths[c]}px` : TRACKS[c])).join(" "),
  } as CSSProperties;
}
