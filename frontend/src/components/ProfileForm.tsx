import { useState, useEffect, useRef } from "react";
import { authFetch } from "../lib/authFetch";
import type { UserProfile } from "../hooks/useUserProfile";

interface AcademicField {
  id: number;
  name: string;
}

interface AcademicSubcategory {
  id: number;
  field_id: number;
  name: string;
}

interface AcademicVenue {
  id: number;
  name: string;
  abbreviation: string;
  venue_type: string;
}

/** A field/subfield change that dropped venue selections, held for one undo. */
interface UndoableChange {
  label: string;
  fieldID: number | null;
  fieldName: string;
  subcatID: number | null;
  subcatName: string;
  venueIDs: Set<number>;
}

interface Props {
  initialValues: UserProfile;
  onSave: (p: UserProfile) => Promise<void>;
  saving: boolean;
  error: string | null;
  onSkip?: () => void;
  /** First-run setup asks only for the essentials; Settings keeps the full editor. */
  compact?: boolean;
  saveLabel?: string;
  /** Reports whether the form holds edits that have not been saved yet. */
  onDirtyChange?: (dirty: boolean) => void;
  /** The values shown were filled in for the reader and never saved, so
   *  they can be saved as they stand. */
  unsaved?: boolean;
}

interface ComboboxProps {
  label: string;
  value: string;
  options: { id: number; name: string }[];
  loading: boolean;
  disabled?: boolean;
  placeholder: string;
  onSelect: (id: number, name: string) => void;
  onClear: () => void;
}

function Combobox({ label, value, options, loading, disabled, placeholder, onSelect, onClear }: ComboboxProps) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);
  const wrapRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (open) inputRef.current?.focus();
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const handler = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false);
        setQuery("");
      }
    };
    document.addEventListener("mousedown", handler);
    return () => document.removeEventListener("mousedown", handler);
  }, [open]);

  const filtered = query
    ? options.filter((o) => o.name.toLowerCase().includes(query.toLowerCase()))
    : options;

  return (
    <div className="form-row">
      <label>{label}</label>
      <div className="profile-combobox-wrap" ref={wrapRef}>
        <div
          className={`profile-combobox-trigger${disabled ? " profile-combobox-trigger--disabled" : ""}`}
          onClick={() => { if (!disabled) setOpen((o) => !o); }}
          role="combobox"
          aria-expanded={open}
          aria-haspopup="listbox"
          tabIndex={disabled ? -1 : 0}
          onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); if (!disabled) setOpen((o) => !o); } }}
        >
          <span className={value ? "profile-combobox-value" : "profile-combobox-placeholder"}>
            {value || placeholder}
          </span>
          {value && !disabled && (
            <button
              className="profile-combobox-clear"
              onClick={(e) => { e.stopPropagation(); onClear(); setOpen(false); setQuery(""); }}
              aria-label="Clear selection"
              tabIndex={-1}
            >
              &times;
            </button>
          )}
          {!value && (
            <svg className="profile-combobox-chevron" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <polyline points="6 9 12 15 18 9" />
            </svg>
          )}
        </div>
        {open && (
          <div className="profile-combobox-dropdown" role="listbox">
            <input
              ref={inputRef}
              className="profile-combobox-search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search…"
              onKeyDown={(e) => {
                if (e.key === "Enter" && filtered.length === 1) {
                  onSelect(filtered[0].id, filtered[0].name);
                  setOpen(false);
                  setQuery("");
                }
                if (e.key === "Escape") { setOpen(false); setQuery(""); }
                e.stopPropagation();
              }}
            />
            <div className="profile-combobox-list">
              {loading ? (
                <div className="profile-combobox-empty">Loading…</div>
              ) : filtered.length === 0 ? (
                <div className="profile-combobox-empty">No matches</div>
              ) : (
                filtered.map((o) => (
                  <button
                    key={o.id}
                    className="profile-combobox-item"
                    role="option"
                    aria-selected={o.name === value}
                    onClick={() => { onSelect(o.id, o.name); setOpen(false); setQuery(""); }}
                  >
                    {o.name}
                  </button>
                ))
              )}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}

/** Set equality against the saved list, order-insensitively. */
function sameIDs(current: Set<number>, saved: number[]): boolean {
  if (current.size !== saved.length) return false;
  return saved.every((id) => current.has(id));
}

export default function ProfileForm({ initialValues, onSave, saving, error, onSkip, compact = false, saveLabel = "Save profile", onDirtyChange, unsaved = false }: Props) {
  const [displayName, setDisplayName] = useState(initialValues.display_name);
  const [institution, setInstitution] = useState(initialValues.institution);
  const [fieldID, setFieldID] = useState<number | null>(initialValues.academic_field_id);
  const [fieldName, setFieldName] = useState("");
  const [subcatID, setSubcatID] = useState<number | null>(initialValues.field_subcategory_id);
  const [subcatName, setSubcatName] = useState("");
  const [venueIDs, setVenueIDs] = useState<Set<number>>(new Set(initialValues.followed_venue_ids));
  // What the last field/subfield change discarded, so it can be put back.
  // Changing a field clears the venues chosen under the old one — they do not
  // exist under the new one — and offering an undo beats asking first.
  const [undoable, setUndoable] = useState<UndoableChange | null>(null);

  const [fields, setFields] = useState<AcademicField[]>([]);
  const [subcats, setSubcats] = useState<AcademicSubcategory[]>([]);
  const [venues, setVenues] = useState<AcademicVenue[]>([]);
  const [loadingFields, setLoadingFields] = useState(false);
  const [loadingSubcats, setLoadingSubcats] = useState(false);
  const [loadingVenues, setLoadingVenues] = useState(false);

  // Load fields on mount
  useEffect(() => {
    setLoadingFields(true);
    authFetch("/api/taxonomy/fields", { credentials: "include" })
      .then((r) => (r.ok ? r.json() : []))
      .then((data: AcademicField[]) => {
        setFields(data);
        if (initialValues.academic_field_id) {
          const f = data.find((x) => x.id === initialValues.academic_field_id);
          if (f) setFieldName(f.name);
        }
      })
      .catch(() => {})
      .finally(() => setLoadingFields(false));
  }, [initialValues.academic_field_id]);

  // Load subcategories when field changes
  useEffect(() => {
    if (!fieldID) { setSubcats([]); return; }
    setLoadingSubcats(true);
    authFetch(`/api/taxonomy/fields/${fieldID}/subcategories`, { credentials: "include" })
      .then((r) => (r.ok ? r.json() : []))
      .then((data: AcademicSubcategory[]) => {
        setSubcats(data);
        if (initialValues.field_subcategory_id && fieldID === initialValues.academic_field_id) {
          const s = data.find((x) => x.id === initialValues.field_subcategory_id);
          if (s) setSubcatName(s.name);
        }
      })
      .catch(() => {})
      .finally(() => setLoadingSubcats(false));
  }, [fieldID, initialValues.field_subcategory_id, initialValues.academic_field_id]);

  // Load venues when subcategory changes
  useEffect(() => {
    if (!subcatID) { setVenues([]); return; }
    setLoadingVenues(true);
    authFetch(`/api/taxonomy/subcategories/${subcatID}/venues`, { credentials: "include" })
      .then((r) => (r.ok ? r.json() : []))
      .then((data: AcademicVenue[]) => setVenues(data))
      .catch(() => {})
      .finally(() => setLoadingVenues(false));
  }, [subcatID]);

  /**
   * Records what a field or subfield change is about to discard.
   *
   * Only when there is something to lose: a change made before any venue was
   * picked needs no notice, and an undo bar that appears for every selection
   * teaches people to ignore it.
   */
  const rememberForUndo = (label: string) => {
    if (venueIDs.size === 0) {
      setUndoable(null);
      return;
    }
    setUndoable({ label, fieldID, fieldName, subcatID, subcatName, venueIDs: new Set(venueIDs) });
  };

  const undoLastChange = () => {
    if (!undoable) return;
    setFieldID(undoable.fieldID);
    setFieldName(undoable.fieldName);
    setSubcatID(undoable.subcatID);
    setSubcatName(undoable.subcatName);
    setVenueIDs(new Set(undoable.venueIDs));
    setUndoable(null);
  };

  // Everything the reader has changed but not saved. The shell asks before
  // navigating away from it, and clearing the flag is the parent's job once a
  // save lands — the form has no way to know the write succeeded.
  const dirty =
    // Trimmed as a save trims them, so a trailing space is not a change.
    displayName.trim() !== initialValues.display_name.trim() ||
    institution.trim() !== initialValues.institution.trim() ||
    fieldID !== initialValues.academic_field_id ||
    subcatID !== initialValues.field_subcategory_id ||
    !sameIDs(venueIDs, initialValues.followed_venue_ids);

  useEffect(() => { onDirtyChange?.(dirty); }, [dirty, onDirtyChange]);

  const toggleVenue = (id: number) => {
    setVenueIDs((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id); else next.add(id);
      return next;
    });
  };

  const handleSubmit = (e: { preventDefault(): void }) => {
    e.preventDefault();
    onSave({
      display_name: displayName.trim(),
      institution: institution.trim(),
      academic_field_id: fieldID,
      field_subcategory_id: subcatID,
      followed_venue_ids: Array.from(venueIDs),
      onboarding_completed: true,
      // Sent for the shape of the type only. The server keeps whatever
      // PATCH /api/user/integrations last wrote, so a form opened before a
      // privacy switch was flipped cannot put the old value back.
      disable_opencitations: initialValues.disable_opencitations,
      disable_dblp: initialValues.disable_dblp,
      disable_crossref: initialValues.disable_crossref,
      disable_openalex: initialValues.disable_openalex,
    });
  };

  return (
    <form className="profile-form" onSubmit={handleSubmit}>
      <div className="form-row">
        <label htmlFor="profile-display-name">
          Display name <span className="profile-form-required">*</span>
        </label>
        <input
          id="profile-display-name"
          type="text"
          className="settings-input"
          value={displayName}
          onChange={(e) => setDisplayName(e.target.value)}
          placeholder="How you appear to collaborators"
          maxLength={120}
          required
          autoComplete="off"
        />
      </div>

      {!compact && (
        <div className="form-row">
          <label htmlFor="profile-institution">Institution <span className="profile-form-optional">(optional)</span></label>
          <input
            id="profile-institution"
            type="text"
            className="settings-input"
            value={institution}
            onChange={(e) => setInstitution(e.target.value)}
            placeholder="University, company, or organization"
            maxLength={200}
            autoComplete="off"
          />
        </div>
      )}

      <Combobox
        label={compact ? "Academic field (optional)" : "Academic field"}
        value={fieldName}
        options={fields}
        loading={loadingFields}
        placeholder="Select a field…"
        onSelect={(id, name) => {
          if (id === fieldID) return;
          rememberForUndo("Field changed");
          setFieldID(id);
          setFieldName(name);
          setSubcatID(null);
          setSubcatName("");
          setVenues([]);
          setVenueIDs(new Set());
        }}
        onClear={() => {
          rememberForUndo("Field cleared");
          setFieldID(null);
          setFieldName("");
          setSubcatID(null);
          setSubcatName("");
          setVenues([]);
          setVenueIDs(new Set());
        }}
      />

      {!compact && (
        <Combobox
          label="Subfield"
          value={subcatName}
          options={subcats}
          loading={loadingSubcats}
          disabled={!fieldID}
          placeholder={fieldID ? "Select a subfield…" : "Choose a field first"}
          onSelect={(id, name) => {
            if (id === subcatID) return;
            // The venues chosen here belong to the previous subfield and do not
            // appear under the new one, so the selection goes with it.
            rememberForUndo("Subfield changed");
            setSubcatID(id);
            setSubcatName(name);
            setVenueIDs(new Set());
          }}
          onClear={() => {
            rememberForUndo("Subfield cleared");
            setSubcatID(null);
            setSubcatName("");
            setVenues([]);
            setVenueIDs(new Set());
          }}
        />
      )}

      {!compact && subcatID && (
        <div className="form-row">
          <label>Conferences &amp; journals</label>
          {loadingVenues ? (
            <div className="profile-venues-loading">Loading venues…</div>
          ) : (
            <>
              {venues.length > 0 && (
                <div className="profile-venues-grid">
                  {venues.map((v) => (
                    <button
                      key={v.id}
                      type="button"
                      className={`lib-tag-pill profile-venue-pill${venueIDs.has(v.id) ? " lib-tag-pill--active" : ""}`}
                      onClick={() => toggleVenue(v.id)}
                      title={`${v.name} (${v.venue_type === "journal" ? "journal" : "conference"})`}
                      aria-pressed={venueIDs.has(v.id)}
                      aria-label={`${v.name} (${v.venue_type === "journal" ? "Journal" : "Conference"})`}
                    >
                      <span className="profile-venue-pill-abbr">{v.abbreviation || v.name}</span>
                      <span
                        className={`profile-venue-pill-type profile-venue-pill-type--${v.venue_type}`}
                        aria-hidden="true"
                      >
                        {v.venue_type === "journal" ? "J" : "C"}
                      </span>
                    </button>
                  ))}
                </div>
              )}
            </>
          )}
        </div>
      )}

      {!compact && undoable && (
        <div className="profile-undo" role="status">
          <span className="profile-undo__text">
            {undoable.label}: {undoable.venueIDs.size} venue
            {undoable.venueIDs.size === 1 ? "" : "s"} no longer followed.
          </span>
          <button type="button" className="profile-undo__btn" onClick={undoLastChange}>
            Undo
          </button>
        </div>
      )}

      {error && <p className="profile-form-error" role="alert">{error}</p>}

      <div className="profile-form-actions">
        {onSkip && (
          <button type="button" className="profile-skip-btn" onClick={onSkip} disabled={saving}>
            Skip for now
          </button>
        )}
        <button
          type="submit"
          className="settings-btn settings-btn--primary"
          disabled={saving || !displayName.trim() || !(dirty || unsaved)}
        >
          {saving ? (
            <>
              <svg className="settings-spinner" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M21 12a9 9 0 1 1-6.219-8.56" />
              </svg>
              Saving…
            </>
          ) : (
            saveLabel
          )}
        </button>
      </div>
    </form>
  );
}
