import { useEffect, useRef, useState } from "react";
import type { UserDocument } from "../../types/library";
import { filelessKind, formatPartialDate, isWebUrl, todayISO, webHost } from "../../lib/workKind";

/**
 * The first tab of a web page's detail pane, where a paper has its abstract
 * and AI summary. A web page needs neither — it is short enough to open — but
 * its citation rests on things a paper's does not: the address, the site it is
 * on, when it was published and the day it was read. They are set out here,
 * each editable in place, with what the library holds of the page itself.
 *
 * Nothing here reaches the page: the address is only ever a link the reader
 * follows, never fetched.
 */

/** Saves one field; resolves to the server's reason when it refused it. */
export type WebFieldSave = (field: "source_url" | "venue" | "pub_date" | "access_date", value: string) => Promise<string | null>;

interface Props {
  doc: UserDocument;
  /** The owner can edit; someone the collection is shared with cannot. */
  canEdit: boolean;
  onSave: WebFieldSave;
  /** Opens the snapshot (the PDF tab). */
  onOpenSnapshot: () => void;
}

export default function WebPageDetails({ doc, canEdit, onSave, onOpenSnapshot }: Props) {
  const url = isWebUrl(doc.source_url) ? doc.source_url : "";
  const host = webHost(url);
  const kind = filelessKind(doc.item_type) ?? "Web page";
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const t = setTimeout(() => setCopied(false), 1600);
    return () => clearTimeout(t);
  }, [copied]);

  const snapshot = doc.has_pdf === true;
  const fromZotero = doc.pdf_origin === "web_snapshot";

  return (
    <section className="web-details" aria-label={`${kind} details`}>
      <dl className="web-details__list">
        <WebField
          label="Address"
          value={doc.source_url ?? ""}
          placeholder="https://…"
          canEdit={canEdit}
          inputMode="url"
          onSave={(v) => onSave("source_url", v)}
          display={() => url ? (
            <a className="web-details__url" href={url} target="_blank" rel="noopener noreferrer" title={`Open ${host} in a new tab`}>
              {url}
            </a>
          ) : <span className="web-details__muted">{doc.source_url}</span>}
          empty="No address yet. A web page is cited by it."
          block
          action={url ? {
            label: copied ? "Copied" : "Copy",
            title: "Copy the address",
            run: async () => {
              await navigator.clipboard?.writeText(url);
              setCopied(true);
              return null;
            },
          } : undefined}
        />
        <WebField
          label={doc.item_type === "blogPost" ? "Blog" : doc.item_type === "forumPost" ? "Forum" : "Website"}
          value={doc.venue ?? ""}
          placeholder={host || "Site name"}
          canEdit={canEdit}
          onSave={(v) => onSave("venue", v)}
          empty={host ? `Unnamed: citations show only the address (${host}).` : "Unnamed"}
        />
        <WebField
          label="Published"
          value={doc.pub_date || doc.pub_year || ""}
          placeholder="2024, 2024-03 or 2024-03-15"
          canEdit={canEdit}
          onSave={(v) => onSave("pub_date", v)}
          display={(v) => formatPartialDate(v)}
          empty="No date. Citations say n.d."
        />
        <WebField
          label="Accessed"
          value={doc.access_date ?? ""}
          placeholder="YYYY-MM-DD"
          canEdit={canEdit}
          onSave={(v) => onSave("access_date", v)}
          display={(v) => formatPartialDate(v)}
          empty="Unknown. Styles print the day a page was read."
          action={canEdit && doc.access_date !== todayISO() ? {
            label: "Today",
            title: "Set the access date to today",
            run: () => onSave("access_date", todayISO()),
          } : undefined}
        />
      </dl>

      <div className="web-details__snapshot">
        <h3 className="web-details__heading">Snapshot</h3>
        {snapshot ? (
          <p className="web-details__text">
            {fromZotero && doc.imported_via === "extension"
              ? "The library holds a copy of this page as you saved it with the browser extension: its text and images, without scripts or anything loaded from the web. It is what search and chat read."
              : fromZotero
              ? "The library holds a copy of this page, made from the snapshot Zotero saved: its text and images, without scripts or anything loaded from the web. It is what search and chat read."
              : "The library holds a PDF of this page. It is what search and chat read."}
            {" "}
            <button type="button" className="web-details__link-btn" onClick={onOpenSnapshot}>Open it</button>
          </p>
        ) : (
          <p className="web-details__text">
            No copy of the page is stored, so search and chat cannot read it; it still cites and exports.
            {canEdit && <> To keep its text, open the page and save it with the browser extension, or save it as a PDF from your browser (Print, then Save as PDF) and{" "}
              <button type="button" className="web-details__link-btn" onClick={onOpenSnapshot}>attach it</button>.</>}
          </p>
        )}
      </div>
    </section>
  );
}

export interface FieldProps {
  label: string;
  value: string;
  placeholder: string;
  canEdit: boolean;
  onSave: (value: string) => Promise<string | null>;
  display?: (value: string) => React.ReactNode;
  /** Shown in place of a value the page does not have. */
  empty: string;
  inputMode?: "url" | "text";
  /** A one-click shortcut beside the value ("Today"). */
  action?: { label: string; title: string; run: () => Promise<string | null> };
  /** A line under the value: where it came from. */
  note?: string;
  /** The value takes its own line and the controls go under it: for a long
   *  value (an address) that would otherwise push them onto lines of their
   *  own, one under the other. */
  block?: boolean;
}

/** One row: the value as it reads, and an input in its place while edited. A
 *  value the server refuses stays in the input with the reason under it. */
export function WebField({ label, value, placeholder, canEdit, onSave, display, empty, inputMode = "text", action, note, block = false }: FieldProps) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(value);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => { if (!editing) setDraft(value); }, [value, editing]);
  useEffect(() => { if (editing) { inputRef.current?.focus(); inputRef.current?.select(); } }, [editing]);

  // Enter commits, and the input then blurs as it is disabled for the save:
  // one save per edit, not two.
  const committing = useRef(false);
  const commit = async () => {
    if (committing.current) return;
    const next = draft.trim();
    if (next === value.trim()) { setEditing(false); setError(null); return; }
    committing.current = true;
    setSaving(true);
    const err = await onSave(next).catch(() => "Couldn't save that. Check your connection.");
    committing.current = false;
    setSaving(false);
    if (err) { setError(err); return; }
    setError(null);
    setEditing(false);
  };

  const runAction = async () => {
    if (!action) return;
    setSaving(true);
    const err = await action.run().catch(() => "Couldn't save that. Check your connection.");
    setSaving(false);
    setError(err);
  };

  const id = `web-field-${label.toLowerCase().replace(/[^a-z0-9]+/g, "-")}`;
  return (
    <div className="web-details__row">
      <dt className="web-details__label" id={id}>{label}</dt>
      <dd className="web-details__value">
        {editing ? (
          <input
            ref={inputRef}
            className="web-details__input"
            type="text"
            inputMode={inputMode}
            autoComplete="off"
            spellCheck={false}
            value={draft}
            placeholder={placeholder}
            aria-labelledby={id}
            aria-invalid={!!error}
            aria-describedby={error ? `${id}-error` : undefined}
            disabled={saving}
            onChange={(e) => { setDraft(e.target.value); setError(null); }}
            onBlur={() => { void commit(); }}
            onKeyDown={(e) => {
              if (e.key === "Enter") { e.preventDefault(); void commit(); }
              if (e.key === "Escape") { e.stopPropagation(); setDraft(value); setError(null); setEditing(false); }
            }}
          />
        ) : (
          <span className={`web-details__shown${block ? " web-details__shown--block" : ""}`}>
            {value
              ? (display ? display(value) : <span>{value}</span>)
              : <span className="web-details__muted">{empty}</span>}
            <span className="web-details__controls">
            {canEdit && (
              <button type="button" className="web-details__mini-btn" onClick={() => setEditing(true)} aria-label={`${value ? "Edit" : "Add"} ${label.toLowerCase()}`}>
                {value ? "Edit" : "Add"}
              </button>
            )}
            {action && !editing && (
              <button type="button" className="web-details__mini-btn" onClick={() => { void runAction(); }} title={action.title} disabled={saving}>
                {action.label}
              </button>
            )}
            </span>
          </span>
        )}
        {note && !editing && value && <span className="web-details__note">{note}</span>}
        {error && <span className="web-details__error" id={`${id}-error`} role="alert">{error}</span>}
      </dd>
    </div>
  );
}
