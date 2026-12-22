const TYPE_LABEL: Record<string, string> = {
  pdf: "PDF upload",
  import: "Import",
  zotero_import: "Zotero import",
  bib_import: "BibTeX import",
};

/** A background job's type in words. */
export function jobTypeLabel(t: string): string {
  return TYPE_LABEL[t] ?? t.replace(/_/g, " ");
}
