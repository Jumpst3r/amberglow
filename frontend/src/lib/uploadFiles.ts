/** Helpers for the upload dialog's file handling. */

/** A PDF by extension or by the type the browser reports — some downloads
 *  arrive without the extension, and some file managers drop the type. */
export function isPdf(file: Pick<File, "name" | "type">): boolean {
  return file.type === "application/pdf" || file.name.toLowerCase().endsWith(".pdf");
}

/** A Zotero RDF export, bare or zipped with its attachments. */
export function isZoteroExport(file: Pick<File, "name">): boolean {
  const n = file.name.toLowerCase();
  return n.endsWith(".rdf") || n.endsWith(".zip");
}

/** Compact size for a file row: "820 B", "195 KB", "2.4 MB", "38 MB". */
export function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  const mb = bytes / (1024 * 1024);
  return `${mb < 10 ? mb.toFixed(1) : Math.round(mb)} MB`;
}

/** A reference list from any manager: BibTeX, RIS, or CSL-JSON (which Zotero,
 *  Mendeley and most citation tools export). */
export function isReferenceFile(file: Pick<File, "name">): boolean {
  const n = file.name.toLowerCase();
  return n.endsWith(".bib") || n.endsWith(".bibtex") || n.endsWith(".ris") || n.endsWith(".json");
}

/** What a drop on the library-import tab amounts to: a reference file (with
 *  an optional zip of its PDFs), a Zotero export, or nothing usable. */
export function classifyLibraryDrop<T extends Pick<File, "name">>(files: T[]):
  | { kind: "refs"; file: T; pdfs?: T }
  | { kind: "zotero"; file: T }
  | { kind: "none" } {
  const ref = files.find(isReferenceFile);
  const zip = files.find((f) => f.name.toLowerCase().endsWith(".zip"));
  if (ref) return { kind: "refs", file: ref, pdfs: zip };
  const rdf = files.find((f) => f.name.toLowerCase().endsWith(".rdf"));
  if (rdf || zip) return { kind: "zotero", file: (rdf ?? zip)! };
  return { kind: "none" };
}
