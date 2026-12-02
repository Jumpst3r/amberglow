// The citation facts the detail pane asks for about a work that is not a
// paper, by item type. A report is cited by who issued it and its number, a
// book by its publisher, place and edition, a talk by where it was given;
// each of those is a field here, saved where the backend keeps it: a column
// of the document row, or one of its work fields (documents.csl_fields,
// keyed by CSL variable; see the backend's db.WorkFieldKeys).

import type { UserDocument } from "../types/library";
import { displayVenue, kindOf } from "./workKind";
import workFieldTable from "./workFields.json";

/** A document column the metadata PATCH writes. */
export type ColumnField = "venue" | "publisher" | "number" | "version" | "volume" | "pages" | "pub_date" | "source_url" | "access_date";
/** A work field, by CSL variable name. */
export type WorkFieldKey = "ISBN" | "edition" | "publisher-place" | "collection-title" | "genre" | "event-title" | "event-place" | "medium";

export type FieldRef = { column: ColumnField } | { work: WorkFieldKey };

export interface WorkFieldSpec {
  ref: FieldRef;
  label: string;
  placeholder: string;
  /** Shown when the entry has no value. */
  empty?: string;
}

type SchemaRow = ({ column: ColumnField } | { work: WorkFieldKey }) & { label: string; placeholder: string; empty?: string };

// The table itself is shared with the backend, which reads which fields each
// type has to know what to extract (see workFields.json).
const SCHEMAS: Record<string, WorkFieldSpec[]> = Object.fromEntries(
  Object.entries((workFieldTable as { types: Record<string, SchemaRow[]> }).types).map(([type, rows]) => [
    type,
    rows.map(({ label, placeholder, empty, ...ref }) => ({ ref: ref as FieldRef, label, placeholder, empty })),
  ]),
);

/** The facts asked for about an entry of this item type, or [] for a type
 *  that has none of its own (a paper, which shows venue and year in its
 *  header, or a web page, which has its own tab). */
export function workFieldsFor(itemType?: string): WorkFieldSpec[] {
  if (!itemType || !Object.hasOwn(SCHEMAS, itemType)) return [];
  return SCHEMAS[itemType];
}

/** The line under a value saying where it came from (see
 *  UserDocument.field_sources), or "" for the owner's own and an import's. */
export function sourceNote(source: string | undefined): string {
  switch (source) {
    case "pdf": return "Read from the PDF. Check it.";
    case "crossref": return "From Crossref";
    default: return "";
  }
}

/** The value an entry holds for a field. */
export function fieldValue(doc: UserDocument, ref: FieldRef): string {
  if ("work" in ref) return doc.work_fields?.[ref.work] ?? "";
  if (ref.column === "pub_date") return doc.pub_date || doc.pub_year || "";
  return (doc[ref.column] as string | undefined) ?? "";
}

/** The PATCH body that saves one field. */
export function fieldPatch(ref: FieldRef, value: string): Record<string, unknown> {
  return "work" in ref ? { work_fields: { [ref.work]: value } } : { [ref.column]: value };
}

/** Where an entry comes from, as the detail pane's header line names it:
 *  the library's Source (see displayVenue), except that a web page's site is
 *  shown only when named, its host being linked beside it. */
export function sourceOf(doc: Parameters<typeof displayVenue>[0]): string {
  return kindOf(doc) === "web" ? doc.venue ?? "" : displayVenue(doc);
}
