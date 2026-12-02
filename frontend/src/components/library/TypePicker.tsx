import { useEffect, useRef, useState } from "react";
import { ITEM_TYPES, itemTypeInfo, untypedLabel, type WorkKind } from "../../lib/workKind";
import type { UserDocument } from "../../types/library";

/**
 * The kind of work an entry is, on the detail pane's facts line. The owner
 * can change it: it decides how the entry is cited and which facts its
 * Details tab asks for, and nothing already entered is lost by changing it.
 */

const KIND_GROUPS: { kind: WorkKind; label: string }[] = [
  { kind: "paper", label: "Papers" },
  { kind: "document", label: "Reports & documents" },
  { kind: "book", label: "Books" },
  { kind: "web", label: "Web" },
  { kind: "media", label: "Software, data & media" },
];

interface Props {
  doc: UserDocument;
  canEdit: boolean;
  /** Saves the type; a refusal's reason, when it returns one, is shown. */
  onChange: (itemType: string) => void | Promise<string | null>;
  className?: string;
  /** Focus the picker and open its menu once shown (from the pane's menu). */
  autoOpen?: boolean;
}

export default function TypePicker({ doc, canEdit, onChange, className, autoOpen = false }: Props) {
  const current = itemTypeInfo(doc.item_type);
  const label = current?.label ?? untypedLabel(doc);
  const selectRef = useRef<HTMLSelectElement>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!autoOpen || !selectRef.current) return;
    const el = selectRef.current;
    el.focus();
    try { el.showPicker?.(); } catch { /* not allowed without a gesture in some browsers: focus is enough */ }
  }, [autoOpen]);

  useEffect(() => {
    if (!error) return;
    const t = setTimeout(() => setError(null), 6000);
    return () => clearTimeout(t);
  }, [error]);

  const change = async (itemType: string) => {
    setError(null);
    const err = await onChange(itemType);
    if (err) setError(err);
  };

  if (!canEdit) return <span className={className}>{label}</span>;
  return (
    <span className={`doc-pane-type ${className ?? ""}`}>
      <select
        className="doc-pane-type__select"
        value={current?.id ?? ""}
        aria-label={`Kind of work: ${label}. Change how it is cited`}
        title="What kind of work this is. It decides how the entry is cited and which details it asks for."
        ref={selectRef}
        onChange={(e) => { if (e.target.value) void change(e.target.value); }}
      >
        {!current && <option value="">{label}</option>}
        {KIND_GROUPS.map((g) => (
          <optgroup key={g.kind} label={g.label}>
            {ITEM_TYPES.filter((t) => t.kind === g.kind && (t.pick || t.id === current?.id)).map((t) => (
              <option key={t.id} value={t.id}>{t.label}</option>
            ))}
          </optgroup>
        ))}
      </select>
      <span className="doc-pane-type__label" aria-hidden="true">{label}</span>
      {error && <span className="doc-pane-type__error" role="alert">{error}</span>}
    </span>
  );
}
