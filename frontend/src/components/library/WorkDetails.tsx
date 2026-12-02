import type { UserDocument } from "../../types/library";
import { fieldValue, sourceNote, workFieldsFor, type FieldRef } from "../../lib/workFields";
import { formatPartialDate, isWebUrl, itemTypeLabel, todayISO, webHost } from "../../lib/workKind";
import { WebField } from "./WebPageDetails";

/**
 * What a work that is not a paper is cited by, at the top of its Details
 * tab: a report's institution and number, a book's publisher, place, edition
 * and ISBN, a talk's event. Which fields appear follows the entry's type
 * (lib/workFields.ts); each is edited in place, and a value the server
 * refuses stays in its input with the reason under it.
 */

/** Saves one field; resolves to the server's reason when it refused it. */
export type WorkFieldSave = (ref: FieldRef, value: string) => Promise<string | null>;
/** Keeps a field's value as the owner's own, so no later source replaces it. */
export type WorkFieldConfirm = (ref: FieldRef) => Promise<string | null>;


interface Props {
  doc: UserDocument;
  /** The type whose fields to ask for: the entry's own, or what an untyped
   *  entry is shown as ("document"). */
  itemType?: string;
  canEdit: boolean;
  onSave: WorkFieldSave;
  /** Keeps a value read off the PDF as it is. */
  onConfirm?: WorkFieldConfirm;
}

export default function WorkDetails({ doc, itemType = doc.item_type, canEdit, onSave, onConfirm }: Props) {
  const fields = workFieldsFor(itemType);
  if (fields.length === 0) return null;
  const kind = itemTypeLabel(itemType) || "Work";
  return (
    <section className="web-details work-details" aria-label={`${kind} details`}>
      <dl className="web-details__list">
        {fields.map((f) => {
          // The day it was read only means something beside an address.
          if ("column" in f.ref && f.ref.column === "access_date" && !doc.source_url && !doc.access_date) return null;
          const value = fieldValue(doc, f.ref);
          const key = "work" in f.ref ? f.ref.work : f.ref.column;
          const isDate = "column" in f.ref && (f.ref.column === "pub_date" || f.ref.column === "access_date");
          const isUrl = "column" in f.ref && f.ref.column === "source_url";
          const isAccessed = "column" in f.ref && f.ref.column === "access_date";
          const source = doc.field_sources?.[key];
          const ref = f.ref;
          // A value read off the PDF is the owner's to check: one click keeps
          // it, and an edit replaces it, either way making it theirs.
          const confirm = source === "pdf" && value && canEdit && onConfirm ? {
            label: "Looks right",
            title: `Keep this ${f.label.toLowerCase()}. It won't be replaced by another source.`,
            run: () => onConfirm(ref),
          } : undefined;
          return (
            <WebField
              key={key}
              label={f.label}
              value={value}
              placeholder={f.placeholder}
              canEdit={canEdit}
              inputMode={isUrl ? "url" : "text"}
              block={isUrl && !!value}
              onSave={(v) => onSave(f.ref, v)}
              empty={f.empty ?? "Not set"}
              note={value ? sourceNote(source) : undefined}
              display={isDate
                ? (v) => formatPartialDate(v)
                : isUrl
                ? (v) => isWebUrl(v)
                  ? <a className="web-details__url" href={v} target="_blank" rel="noopener noreferrer" title={`Open ${webHost(v)} in a new tab`}>{v}</a>
                  : <span className="web-details__muted">{v}</span>
                : undefined}
              action={isAccessed && canEdit && isWebUrl(doc.source_url) && doc.access_date !== todayISO() ? {
                label: "Today",
                title: "Set the access date to today",
                run: () => onSave(f.ref, todayISO()),
              } : confirm}
            />
          );
        })}
      </dl>
    </section>
  );
}
