import { useEffect, useRef, useState } from "react";

interface Props {
  value: string;
  label: string;
  placeholder?: string;
  onSave: (value: string) => Promise<void>;
  className?: string;
  display?: (value: string) => React.ReactNode;
  inputType?: string;
}

export default function DocPaneEditBadge({
  value, label, placeholder, onSave, className, display, inputType = "text",
}: Props) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(value);
  const [saving, setSaving] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => { if (editing) { inputRef.current?.focus(); inputRef.current?.select(); } }, [editing]);
  useEffect(() => { setDraft(value); }, [value]);

  const commit = async () => {
    const next = draft.trim();
    if (next === value) { setEditing(false); return; }
    setSaving(true);
    try { await onSave(next); } finally { setSaving(false); setEditing(false); }
  };

  if (editing) {
    return (
      <input
        ref={inputRef}
        type={inputType}
        className={`doc-pane-meta-badge doc-pane-meta-badge--edit ${className ?? ""}`}
        value={draft}
        placeholder={placeholder ?? label}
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

  if (!value) {
    return (
      <button
        type="button"
        className={`doc-pane-meta-badge doc-pane-meta-badge--add ${className ?? ""}`}
        onClick={() => setEditing(true)}
        title={`Add ${label}`}
      >
        + Add {label}
      </button>
    );
  }

  return (
    <button
      type="button"
      className={`doc-pane-meta-badge doc-pane-meta-badge--editable ${className ?? ""}`}
      onClick={() => setEditing(true)}
      title={`Click to edit ${label}`}
    >
      {display ? display(value) : value}
    </button>
  );
}
