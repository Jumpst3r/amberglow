import { type CitationStyleId, STYLES } from "./csl";

// The bibliography formats a collection or the library exports to, in the
// order a user is most likely to want them.
//
// The data formats come straight from the server (mirrors bibgen.ParseFormat).
// The styled reference lists are rendered in the browser from the server's
// CSL-JSON, by the same CSL processor as the Cite popover.
export const DATA_EXPORT_FORMATS = [
  { id: "bibtex", label: "BibTeX", hint: "LaTeX (.bib)" },
  { id: "csl", label: "CSL-JSON", hint: "Zotero, Word (.json)" },
  { id: "ris", label: "RIS", hint: "EndNote, Mendeley (.ris)" },
] as const;

export const STYLED_EXPORT_FORMATS: { id: CitationStyleId; label: string; hint: string }[] = STYLES.map((s) => ({
  id: s.id,
  label: s.label,
  hint: "Formatted list (.txt)",
}));
