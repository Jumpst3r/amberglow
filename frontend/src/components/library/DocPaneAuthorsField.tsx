import { Fragment, useState, useRef, useEffect } from "react";
import { Link } from "react-router-dom";
import { splitAuthors } from "../../lib/authors";
import { creatorName, type Creator, type CreatorRole } from "../../types/library";

const ROLES: { value: CreatorRole; label: string }[] = [
  { value: "author", label: "Author" },
  { value: "editor", label: "Editor" },
  { value: "translator", label: "Translator" },
  { value: "contributor", label: "Contributor" },
];

interface Props {
  /** The document's derived display string — what a document with no creator
   *  rows still has, and the fallback the chips render from. */
  value: string;
  /** The structured creator list, when the document has one. */
  creators?: Creator[];
  placeholder?: string;
  label: string;
  /** Saves the structured list. */
  onSave: (creators: Creator[]) => Promise<void>;
  className?: string;
  /** When provided, an author opens discovery in place via this callback
   *  instead of routing to the standalone author page. */
  onAuthorClick?: (name: string) => void;
}

/** A blank row, ready to be typed into. */
function emptyRow(role: CreatorRole = "author"): Creator {
  return { position: 0, role, given: "", family: "", literal: "" };
}

/** Seeds the editor for a document that has no creator rows yet: the display
 *  string is split on the separators the ingestion paths produce, and each name
 *  on its last space. It is a guess — that is exactly what the creators table
 *  replaces — but it is a guess the user is about to see and correct, rather
 *  than one made silently at export time. */
function seedFromString(value: string): Creator[] {
  const names = splitAuthors(value);
  if (names.length === 0) return [emptyRow()];
  return names.map((name, position) => {
    const words = name.split(/\s+/).filter(Boolean);
    const family = words.length > 0 ? words[words.length - 1] : "";
    return {
      position,
      role: "author" as CreatorRole,
      given: words.slice(0, -1).join(" "),
      family,
      literal: "",
    };
  });
}

function isLiteral(c: Creator): boolean {
  return !!c.literal;
}

function rowIsEmpty(c: Creator): boolean {
  return creatorName(c) === "";
}

export default function DocPaneAuthorsField({ value, creators, placeholder, label, onSave, className, onAuthorClick }: Props) {
  const [editing, setEditing] = useState(false);
  const [showEditors, setShowEditors] = useState(false);
  const [rows, setRows] = useState<Creator[]>([]);
  const [saving, setSaving] = useState(false);
  const [showSaved, setShowSaved] = useState(false);
  const firstInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (editing) firstInputRef.current?.focus();
  }, [editing]);

  // A detail pane instance is reused as the reader moves between papers. Keep
  // editor-role creators collapsed for each newly opened paper.
  useEffect(() => {
    setShowEditors(false);
  }, [value, creators]);

  const openEditor = () => {
    setRows(creators && creators.length > 0 ? creators.map((c) => ({ ...c })) : seedFromString(value));
    setEditing(true);
  };

  const patchRow = (i: number, patch: Partial<Creator>) =>
    setRows((prev) => prev.map((r, n) => (n === i ? { ...r, ...patch } : r)));

  const removeRow = (i: number) => setRows((prev) => prev.filter((_, n) => n !== i));

  const moveRow = (i: number, delta: number) =>
    setRows((prev) => {
      const to = i + delta;
      if (to < 0 || to >= prev.length) return prev;
      const next = [...prev];
      [next[i], next[to]] = [next[to], next[i]];
      return next;
    });

  // Toggling a row to a literal name keeps whatever was typed: the two halves
  // are joined into the single name, and split back on the last space when the
  // toggle comes off, so flipping it by mistake costs nothing.
  const toggleLiteral = (i: number) =>
    setRows((prev) =>
      prev.map((r, n) => {
        if (n !== i) return r;
        if (isLiteral(r)) {
          const words = (r.literal ?? "").split(/\s+/).filter(Boolean);
          return { ...r, literal: "", given: words.slice(0, -1).join(" "), family: words[words.length - 1] ?? "" };
        }
        return { ...r, literal: creatorName(r), given: "", family: "" };
      })
    );

  const commit = async () => {
    const cleaned = rows
      .filter((r) => !rowIsEmpty(r))
      .map((r, position) => ({ ...r, position }));
    setSaving(true);
    try {
      await onSave(cleaned);
      setShowSaved(true);
      setTimeout(() => setShowSaved(false), 1800);
    } finally {
      setSaving(false);
    }
    setEditing(false);
  };

  if (editing) {
    return (
      <div
        className={`doc-pane-creators ${className ?? ""}`}
        onKeyDown={(e) => {
          e.stopPropagation();
          if (e.key === "Escape") setEditing(false);
        }}
      >
        <div className="doc-pane-creators__rows" role="group" aria-label={`Edit ${label}`}>
          {rows.map((row, i) => (
            <div className="doc-pane-creator-row" key={i}>
              <div className="doc-pane-creator-row__order">
                <button
                  type="button"
                  className="doc-pane-creator-row__move"
                  onClick={() => moveRow(i, -1)}
                  disabled={i === 0 || saving}
                  title="Move up"
                  aria-label={`Move ${creatorName(row) || "row"} up`}
                >
                  ↑
                </button>
                <button
                  type="button"
                  className="doc-pane-creator-row__move"
                  onClick={() => moveRow(i, 1)}
                  disabled={i === rows.length - 1 || saving}
                  title="Move down"
                  aria-label={`Move ${creatorName(row) || "row"} down`}
                >
                  ↓
                </button>
              </div>

              {isLiteral(row) ? (
                <input
                  ref={i === 0 ? firstInputRef : undefined}
                  className="doc-pane-edit-input doc-pane-creator-row__literal"
                  value={row.literal ?? ""}
                  placeholder="Organisation or single name"
                  aria-label="Name"
                  disabled={saving}
                  onChange={(e) => patchRow(i, { literal: e.target.value })}
                />
              ) : (
                <>
                  <input
                    ref={i === 0 ? firstInputRef : undefined}
                    className="doc-pane-edit-input doc-pane-creator-row__given"
                    value={row.given ?? ""}
                    placeholder="Given name"
                    aria-label="Given name"
                    disabled={saving}
                    onChange={(e) => patchRow(i, { given: e.target.value })}
                  />
                  <input
                    className="doc-pane-edit-input doc-pane-creator-row__family"
                    value={row.family ?? ""}
                    placeholder="Family name"
                    aria-label="Family name"
                    disabled={saving}
                    onChange={(e) => patchRow(i, { family: e.target.value })}
                  />
                </>
              )}

              <label className="doc-pane-creator-row__literal-toggle" title="An organization or a single name, kept whole">
                <input
                  type="checkbox"
                  checked={isLiteral(row)}
                  disabled={saving}
                  onChange={() => toggleLiteral(i)}
                />
                One name
              </label>

              <select
                className="doc-pane-creator-row__role"
                value={row.role}
                aria-label="Role"
                disabled={saving}
                onChange={(e) => patchRow(i, { role: e.target.value as CreatorRole })}
              >
                {ROLES.map((r) => (
                  <option key={r.value} value={r.value}>
                    {r.label}
                  </option>
                ))}
              </select>

              <button
                type="button"
                className="doc-pane-creator-row__remove"
                onClick={() => removeRow(i)}
                disabled={saving}
                title="Remove"
                aria-label={`Remove ${creatorName(row) || "row"}`}
              >
                ×
              </button>
            </div>
          ))}
        </div>

        <div className="doc-pane-creators__actions">
          <button
            type="button"
            className="doc-pane-creators__add"
            onClick={() => setRows((prev) => [...prev, emptyRow(prev[prev.length - 1]?.role ?? "author")])}
            disabled={saving}
          >
            + Add
          </button>
          <span className="doc-pane-creators__spacer" />
          <button type="button" className="doc-pane-creators__cancel" onClick={() => setEditing(false)} disabled={saving}>
            Cancel
          </button>
          <button type="button" className="doc-pane-creators__save" onClick={commit} disabled={saving}>
            {saving ? "Saving…" : "Save"}
          </button>
        </div>
      </div>
    );
  }

  // Read mode. Structured rows are shown with their roles; a document with none
  // falls back to the display string exactly as before.
  const structured = creators ?? [];
  const chips: { name: string; role: CreatorRole }[] =
    structured.length > 0
      ? structured.map((c) => ({ name: creatorName(c), role: c.role })).filter((c) => c.name !== "")
      : splitAuthors(value).map((name) => ({ name, role: "author" as CreatorRole }));
  const editorCount = chips.filter(({ role }) => role === "editor").length;
  const visibleChips = showEditors ? chips : chips.filter(({ role }) => role !== "editor");

  return (
    <span className={`doc-pane-authors-field ${className ?? ""}`}>
      {visibleChips.length === 0 ? (
        // The same "+ Add …" blank as year, venue and DOI, so every missing
        // field in the pane reads as one kind of thing.
        <button
          type="button"
          className="doc-pane-meta-badge doc-pane-meta-badge--add"
          onClick={openEditor}
          title={`Add ${label.toLowerCase()}`}
        >
          + {placeholder ?? `Add ${label.toLowerCase()}`}
        </button>
      ) : (
        <span className="doc-pane-author-chips">
          {visibleChips.map(({ name, role }, i) => (
            <Fragment key={`${name}-${i}`}>
              {i > 0 && <span className="doc-pane-author-sep">, </span>}
              {onAuthorClick ? (
                <button
                  type="button"
                  className="doc-pane-author-chip"
                  title={`See other papers by ${name}`}
                  onClick={() => onAuthorClick(name)}
                >
                  {name}
                </button>
              ) : (
                <Link
                  to={`/library/author/${encodeURIComponent(name)}`}
                  className="doc-pane-author-chip"
                  title={`See other papers by ${name}`}
                >
                  {name}
                </Link>
              )}
              {role !== "author" && (
                <span className="doc-pane-author-role" title={role}>
                  {" "}
                  ({role === "editor" ? "ed." : role === "translator" ? "trans." : "contrib."})
                </span>
              )}
            </Fragment>
          ))}
        </span>
      )}
      {editorCount > 0 && (
        <button
          type="button"
          className="doc-pane-authors-editors-toggle"
          onClick={() => setShowEditors((visible) => !visible)}
          aria-expanded={showEditors}
        >
          {showEditors ? "Hide" : "Show"} {editorCount} editor{editorCount === 1 ? "" : "s"}
        </button>
      )}
      {/* With no names yet the "+ Add" blank is the edit control; a pencil
          beside it offered the same thing twice. */}
      {visibleChips.length > 0 && (
      <button
        type="button"
        className="doc-pane-authors-edit-btn"
        onClick={openEditor}
        title={`Edit ${label}`}
        aria-label={`Edit ${label}`}
      >
        <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" />
          <path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" />
        </svg>
      </button>
      )}
      {showSaved && (
        <span className="doc-pane-edit-saved" key={Date.now()}>
          <svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12" /></svg>
          Saved
        </span>
      )}
    </span>
  );
}
