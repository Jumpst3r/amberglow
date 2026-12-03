import type { SortField, SortDir } from "../types/library";

// Sort options. "Best match" only exists while a query does — it is the
// order the search itself produced, and offering it over an empty box would
// be offering to sort by nothing.
export const SORT_OPTIONS: { value: `${SortField}:${SortDir}`; label: string }[] = [
  { value: "created:desc", label: "Recently added" },
  { value: "created:asc",  label: "First added" },
  { value: "title:asc",    label: "Title A–Z" },
  { value: "title:desc",   label: "Title Z–A" },
  { value: "authors:asc",  label: "Authors A–Z" },
  { value: "year:desc",    label: "Publication year, newest" },
  { value: "year:asc",     label: "Publication year, oldest" },
  { value: "venue:asc",    label: "Source A–Z" },
  { value: "citations:desc", label: "Most cited" },
];

/** The name a sort order goes by in the sheet and in the scope line. */
export function sortLabel(field: SortField, dir: SortDir): string {
  if (field === "relevance") return "Best match";
  return SORT_OPTIONS.find((o) => o.value === `${field}:${dir}`)?.label ?? "Custom order";
}
