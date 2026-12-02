import type { UserDocument } from "../types/library";

function isMissing(value: string | null | undefined): boolean {
  return !value || !String(value).trim();
}

/**
 * What "complete metadata" means, in one place.
 *
 * The library's metadata menu reports these field by field; the phone filter
 * sheet offers the same papers as a single "incomplete only" filter. Both
 * read this list, so the two can't drift into disagreeing about which papers
 * need attention.
 */
export const METADATA_FIELDS: { key: string; label: string; missing: (d: UserDocument) => boolean }[] = [
  { key: "authors", label: "Authors", missing: (d) => isMissing(d.authors) },
  { key: "title",   label: "Title",   missing: (d) => isMissing(d.description) },
  { key: "year",    label: "Year",    missing: (d) => isMissing(d.pub_year) },
  { key: "venue",   label: "Venue",   missing: (d) => isMissing(d.venue) },
  { key: "doi",     label: "DOI",     missing: (d) => isMissing(d.doi) },
];

/** Research papers missing at least one of the fields above. */
export function countIncompleteMetadata(documents: UserDocument[]): number {
  return documents.filter(
    (d) => d.is_research_paper && METADATA_FIELDS.some((f) => f.missing(d)),
  ).length;
}
