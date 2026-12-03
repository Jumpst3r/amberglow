import { useState, useRef, useEffect } from "react";
import { useIsPhone } from "../hooks/useMediaQuery";

interface Props {
  value: string;
  placeholder?: string;
  label: string;
  onSave: (value: string) => Promise<void>;
  className?: string;
}

export default function DocPaneEditField({ value, placeholder, label, onSave, className }: Props) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(value);
  const [saving, setSaving] = useState(false);
  const [showSaved, setShowSaved] = useState(false);
  const inputRef = useRef<HTMLInputElement & HTMLTextAreaElement>(null);
  // On a phone the text is not the edit control, so a tap meant to read or
  // scroll does not raise the keyboard. A pencil button of its own does it.
  const isPhone = useIsPhone();

  useEffect(() => { if (editing) inputRef.current?.focus(); }, [editing]);
  useEffect(() => { setDraft(value); }, [value]);

  const commit = async () => {
    if (draft === value) { setEditing(false); return; }
    setSaving(true);
    try { await onSave(draft); setShowSaved(true); setTimeout(() => setShowSaved(false), 1800); } finally { setSaving(false); }
    setEditing(false);
  };

  if (editing && isPhone) {
    return (
      <textarea
        ref={inputRef}
        className={`doc-pane-edit-input ${className ?? ""}`}
        value={draft}
        rows={Math.min(4, Math.max(1, Math.ceil(draft.length / 32)))}
        onChange={(e) => setDraft(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === "Enter") { e.preventDefault(); commit(); }
          if (e.key === "Escape") { setDraft(value); setEditing(false); }
          e.stopPropagation();
        }}
        aria-label={`Edit ${label}`}
        disabled={saving}
        enterKeyHint="done"
      />
    );
  }

  if (editing) {
    return (
      <input
        ref={inputRef}
        className={`doc-pane-edit-input ${className ?? ""}`}
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === "Enter") { e.preventDefault(); commit(); }
          if (e.key === "Escape") { setDraft(value); setEditing(false); }
          e.stopPropagation();
        }}
        aria-label={`Edit ${label}`}
        disabled={saving}
      />
    );
  }

  const pencil = (
    <svg className="doc-pane-edit-icon" width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/><path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z"/>
    </svg>
  );
  const saved = showSaved && (
    <span className="doc-pane-edit-saved" key={Date.now()}>
      <svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12" /></svg>
      Saved
    </span>
  );

  if (isPhone) {
    return (
      <span className={`doc-pane-edit-value doc-pane-edit-value--phone ${className ?? ""}`}>
        {value || <span className="doc-pane-edit-placeholder">{placeholder ?? `Add ${label}`}</span>}
        {" "}
        <button type="button" className="doc-pane-edit-trigger" onClick={() => setEditing(true)} aria-label={`Edit ${label}`}>
          {pencil}
        </button>
        {saved}
      </span>
    );
  }

  return (
    <span
      className={`doc-pane-edit-value ${className ?? ""}`}
      onClick={() => setEditing(true)}
      title={`Click to edit ${label}`}
      role="button"
      tabIndex={0}
      onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") setEditing(true); }}
    >
      {value || <span className="doc-pane-edit-placeholder">{placeholder ?? `Add ${label}`}</span>}
      <svg className="doc-pane-edit-icon" width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/><path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z"/>
      </svg>
      {showSaved && (
        <span className="doc-pane-edit-saved" key={Date.now()}>
          <svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12" /></svg>
          Saved
        </span>
      )}
    </span>
  );
}
