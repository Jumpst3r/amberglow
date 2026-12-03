import { useState, useEffect } from "react";
import { authFetch } from "../lib/authFetch";

interface AcademicField {
  id: number;
  name: string;
  sort_order: number;
}

interface AcademicSubcategory {
  id: number;
  field_id: number;
  name: string;
  sort_order: number;
}

interface AcademicVenue {
  id: number;
  subcategory_id: number;
  name: string;
  abbreviation: string;
  venue_type: string;
  sort_order: number;
}

interface EditState {
  id: number;
  name: string;
  sort_order: number;
  abbreviation?: string;
  venue_type?: string;
}

export default function TaxonomyAdmin() {
  const [fields, setFields] = useState<AcademicField[]>([]);
  const [subcats, setSubcats] = useState<AcademicSubcategory[]>([]);
  const [venues, setVenues] = useState<AcademicVenue[]>([]);
  const [selectedField, setSelectedField] = useState<AcademicField | null>(null);
  const [selectedSubcat, setSelectedSubcat] = useState<AcademicSubcategory | null>(null);
  const [editingField, setEditingField] = useState<EditState | null>(null);
  const [editingSubcat, setEditingSubcat] = useState<EditState | null>(null);
  const [editingVenue, setEditingVenue] = useState<EditState | null>(null);
  const [newFieldName, setNewFieldName] = useState("");
  const [newSubcatName, setNewSubcatName] = useState("");
  const [newVenueName, setNewVenueName] = useState("");
  const [newVenueAbbr, setNewVenueAbbr] = useState("");
  const [newVenueType, setNewVenueType] = useState<"conference" | "journal">("conference");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadFields = () => {
    authFetch("/api/admin/taxonomy/fields", { credentials: "include" })
      .then((r) => { if (!r.ok) throw new Error(`Couldn’t load fields (HTTP ${r.status})`); return r.json(); })
      .then((data: AcademicField[]) => setFields(data))
      .catch((e: Error) => setError(e.message));
  };

  const loadSubcats = (fieldID: number) => {
    authFetch(`/api/admin/taxonomy/fields/${fieldID}/subcategories`, { credentials: "include" })
      .then((r) => { if (!r.ok) throw new Error(`Couldn’t load subcategories (HTTP ${r.status})`); return r.json(); })
      .then((data: AcademicSubcategory[]) => setSubcats(data))
      .catch((e: Error) => setError(e.message));
  };

  const loadVenues = (subcatID: number) => {
    authFetch(`/api/admin/taxonomy/subcategories/${subcatID}/venues`, { credentials: "include" })
      .then((r) => { if (!r.ok) throw new Error(`Couldn’t load venues (HTTP ${r.status})`); return r.json(); })
      .then((data: AcademicVenue[]) => setVenues(data))
      .catch((e: Error) => setError(e.message));
  };

  useEffect(() => { loadFields(); }, []);

  const selectField = (f: AcademicField) => {
    setSelectedField(f);
    setSelectedSubcat(null);
    setVenues([]);
    setEditingSubcat(null);
    setEditingVenue(null);
    loadSubcats(f.id);
  };

  const selectSubcat = (s: AcademicSubcategory) => {
    setSelectedSubcat(s);
    setEditingVenue(null);
    loadVenues(s.id);
  };

  const withSave = async (fn: () => Promise<void>) => {
    setSaving(true);
    setError(null);
    try {
      await fn();
    } catch {
      setError("Operation failed. Please try again.");
    } finally {
      setSaving(false);
    }
  };

  const handleAddField = () => withSave(async () => {
    const name = newFieldName.trim();
    if (!name) return;
    const res = await authFetch("/api/admin/taxonomy/fields", {
      method: "POST", credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, sort_order: fields.length }),
    });
    if (!res.ok) throw new Error();
    setNewFieldName("");
    loadFields();
  });

  const handleUpdateField = (f: EditState) => withSave(async () => {
    const res = await authFetch(`/api/admin/taxonomy/fields/${f.id}`, {
      method: "PUT", credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name: f.name, sort_order: f.sort_order }),
    });
    if (!res.ok) throw new Error();
    setEditingField(null);
    loadFields();
    if (selectedField?.id === f.id) setSelectedField({ ...selectedField, name: f.name, sort_order: f.sort_order });
  });

  const handleDeleteField = (id: number) => withSave(async () => {
    const res = await authFetch(`/api/admin/taxonomy/fields/${id}`, { method: "DELETE", credentials: "include" });
    if (!res.ok) throw new Error();
    if (selectedField?.id === id) { setSelectedField(null); setSubcats([]); setSelectedSubcat(null); setVenues([]); }
    loadFields();
  });

  const handleAddSubcat = () => withSave(async () => {
    if (!selectedField) return;
    const name = newSubcatName.trim();
    if (!name) return;
    const res = await authFetch(`/api/admin/taxonomy/fields/${selectedField.id}/subcategories`, {
      method: "POST", credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, sort_order: subcats.length }),
    });
    if (!res.ok) throw new Error();
    setNewSubcatName("");
    loadSubcats(selectedField.id);
  });

  const handleUpdateSubcat = (s: EditState) => withSave(async () => {
    const res = await authFetch(`/api/admin/taxonomy/subcategories/${s.id}`, {
      method: "PUT", credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name: s.name, sort_order: s.sort_order }),
    });
    if (!res.ok) throw new Error();
    setEditingSubcat(null);
    if (selectedField) loadSubcats(selectedField.id);
    if (selectedSubcat?.id === s.id) setSelectedSubcat({ ...selectedSubcat, name: s.name, sort_order: s.sort_order });
  });

  const handleDeleteSubcat = (id: number) => withSave(async () => {
    const res = await authFetch(`/api/admin/taxonomy/subcategories/${id}`, { method: "DELETE", credentials: "include" });
    if (!res.ok) throw new Error();
    if (selectedSubcat?.id === id) { setSelectedSubcat(null); setVenues([]); }
    if (selectedField) loadSubcats(selectedField.id);
  });

  const handleAddVenue = () => withSave(async () => {
    if (!selectedSubcat) return;
    const name = newVenueName.trim();
    if (!name) return;
    const res = await authFetch(`/api/admin/taxonomy/subcategories/${selectedSubcat.id}/venues`, {
      method: "POST", credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, abbreviation: newVenueAbbr.trim(), venue_type: newVenueType, sort_order: venues.length }),
    });
    if (!res.ok) throw new Error();
    setNewVenueName("");
    setNewVenueAbbr("");
    setNewVenueType("conference");
    loadVenues(selectedSubcat.id);
  });

  const handleUpdateVenue = (v: EditState) => withSave(async () => {
    const res = await authFetch(`/api/admin/taxonomy/venues/${v.id}`, {
      method: "PUT", credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name: v.name, abbreviation: v.abbreviation ?? "", venue_type: v.venue_type ?? "conference", sort_order: v.sort_order }),
    });
    if (!res.ok) throw new Error();
    setEditingVenue(null);
    if (selectedSubcat) loadVenues(selectedSubcat.id);
  });

  const handleDeleteVenue = (id: number) => withSave(async () => {
    const res = await authFetch(`/api/admin/taxonomy/venues/${id}`, { method: "DELETE", credentials: "include" });
    if (!res.ok) throw new Error();
    if (selectedSubcat) loadVenues(selectedSubcat.id);
  });

  return (
    <div className="taxonomy-admin">
      <h1 className="taxonomy-admin__title">Taxonomy</h1>
      <p className="taxonomy-admin__desc">
        Manage fields, subcategories, and conferences / journals shown to users in their profile setup.
      </p>
      {error && <p className="taxonomy-admin__error" role="alert">{error}</p>}

      <div className="taxonomy-admin__panels">
        {/* Fields panel */}
        <div className="taxonomy-panel">
          <div className="taxonomy-panel__header">
            <span className="taxonomy-panel__title">Fields</span>
          </div>
          <div className="taxonomy-panel__list">
            {fields.map((f) => (
              <div key={f.id} className={`taxonomy-panel__item${selectedField?.id === f.id ? " taxonomy-panel__item--selected" : ""}`}>
                {editingField?.id === f.id ? (
                  <div className="taxonomy-panel__edit-row">
                    <input
                      className="taxonomy-panel__edit-input"
                      value={editingField.name}
                      onChange={(e) => setEditingField({ ...editingField, name: e.target.value })}
                      autoFocus
                      onKeyDown={(e) => { if (e.key === "Enter") handleUpdateField(editingField); if (e.key === "Escape") setEditingField(null); }}
                    />
                    <button className="taxonomy-panel__save-btn" onClick={() => handleUpdateField(editingField)} disabled={saving} aria-label="Save">✓</button>
                    <button className="taxonomy-panel__cancel-btn" onClick={() => setEditingField(null)} aria-label="Cancel">✕</button>
                  </div>
                ) : (
                  <>
                    <button
                      className="taxonomy-panel__item-name"
                      onClick={() => selectField(f)}
                    >
                      {f.name}
                    </button>
                    <div className="taxonomy-panel__item-actions">
                      <button className="taxonomy-panel__edit-btn" onClick={(e) => { e.stopPropagation(); setEditingField({ id: f.id, name: f.name, sort_order: f.sort_order }); }} title="Edit" aria-label="Edit field">
                        <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" /><path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" /></svg>
                      </button>
                      <button className="taxonomy-panel__delete-btn" onClick={(e) => { e.stopPropagation(); if (confirm(`Delete field "${f.name}" and all its subcategories/venues?`)) handleDeleteField(f.id); }} title="Delete" aria-label="Delete field">
                        <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><polyline points="3 6 5 6 21 6" /><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" /><path d="M10 11v6" /><path d="M14 11v6" /></svg>
                      </button>
                    </div>
                  </>
                )}
              </div>
            ))}
          </div>
          <div className="taxonomy-panel__add-row">
            <input
              className="taxonomy-panel__add-input"
              value={newFieldName}
              onChange={(e) => setNewFieldName(e.target.value)}
              placeholder="New field name…"
              onKeyDown={(e) => { if (e.key === "Enter") handleAddField(); }}
            />
            <button className="taxonomy-panel__add-btn" onClick={handleAddField} disabled={saving || !newFieldName.trim()}>Add</button>
          </div>
        </div>

        {/* Subcategories panel */}
        <div className="taxonomy-panel">
          <div className="taxonomy-panel__header">
            <span className="taxonomy-panel__title">
              {selectedField ? `Subcategories: ${selectedField.name}` : "Subcategories"}
            </span>
          </div>
          {!selectedField ? (
            <p className="taxonomy-panel__empty">Select a field to manage subcategories.</p>
          ) : (
            <>
              <div className="taxonomy-panel__list">
                {subcats.map((s) => (
                  <div key={s.id} className={`taxonomy-panel__item${selectedSubcat?.id === s.id ? " taxonomy-panel__item--selected" : ""}`}>
                    {editingSubcat?.id === s.id ? (
                      <div className="taxonomy-panel__edit-row">
                        <input
                          className="taxonomy-panel__edit-input"
                          value={editingSubcat.name}
                          onChange={(e) => setEditingSubcat({ ...editingSubcat, name: e.target.value })}
                          autoFocus
                          onKeyDown={(e) => { if (e.key === "Enter") handleUpdateSubcat(editingSubcat); if (e.key === "Escape") setEditingSubcat(null); }}
                        />
                        <button className="taxonomy-panel__save-btn" onClick={() => handleUpdateSubcat(editingSubcat)} disabled={saving} aria-label="Save">✓</button>
                        <button className="taxonomy-panel__cancel-btn" onClick={() => setEditingSubcat(null)} aria-label="Cancel">✕</button>
                      </div>
                    ) : (
                      <>
                        <button className="taxonomy-panel__item-name" onClick={() => selectSubcat(s)}>{s.name}</button>
                        <div className="taxonomy-panel__item-actions">
                          <button className="taxonomy-panel__edit-btn" onClick={(e) => { e.stopPropagation(); setEditingSubcat({ id: s.id, name: s.name, sort_order: s.sort_order }); }} title="Edit" aria-label="Edit subcategory">
                            <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" /><path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" /></svg>
                          </button>
                          <button className="taxonomy-panel__delete-btn" onClick={(e) => { e.stopPropagation(); if (confirm(`Delete subcategory "${s.name}" and all its venues?`)) handleDeleteSubcat(s.id); }} title="Delete" aria-label="Delete subcategory">
                            <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><polyline points="3 6 5 6 21 6" /><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" /><path d="M10 11v6" /><path d="M14 11v6" /></svg>
                          </button>
                        </div>
                      </>
                    )}
                  </div>
                ))}
              </div>
              <div className="taxonomy-panel__add-row">
                <input
                  className="taxonomy-panel__add-input"
                  value={newSubcatName}
                  onChange={(e) => setNewSubcatName(e.target.value)}
                  placeholder="New subcategory…"
                  onKeyDown={(e) => { if (e.key === "Enter") handleAddSubcat(); }}
                />
                <button className="taxonomy-panel__add-btn" onClick={handleAddSubcat} disabled={saving || !newSubcatName.trim()}>Add</button>
              </div>
            </>
          )}
        </div>

        {/* Venues panel */}
        <div className="taxonomy-panel taxonomy-panel--venues">
          <div className="taxonomy-panel__header">
            <span className="taxonomy-panel__title">
              {selectedSubcat ? `Venues: ${selectedSubcat.name}` : "Venues"}
            </span>
          </div>
          {!selectedSubcat ? (
            <p className="taxonomy-panel__empty">Select a subcategory to manage venues.</p>
          ) : (
            <>
              <div className="taxonomy-panel__list">
                {venues.map((v) => (
                  <div key={v.id} className="taxonomy-panel__item taxonomy-panel__item--venue">
                    {editingVenue?.id === v.id ? (
                      <div className="taxonomy-venue-edit">
                        <input className="taxonomy-panel__edit-input" value={editingVenue.name} onChange={(e) => setEditingVenue({ ...editingVenue, name: e.target.value })} placeholder="Full name" autoFocus />
                        <input className="taxonomy-panel__edit-input taxonomy-panel__edit-input--abbr" value={editingVenue.abbreviation ?? ""} onChange={(e) => setEditingVenue({ ...editingVenue, abbreviation: e.target.value })} placeholder="Abbreviation" />
                        <select className="taxonomy-panel__type-select" value={editingVenue.venue_type ?? "conference"} onChange={(e) => setEditingVenue({ ...editingVenue, venue_type: e.target.value })}>
                          <option value="conference">Conference</option>
                          <option value="journal">Journal</option>
                        </select>
                        <div className="taxonomy-panel__edit-row-actions">
                          <button className="taxonomy-panel__save-btn" onClick={() => handleUpdateVenue(editingVenue)} disabled={saving} aria-label="Save">✓</button>
                          <button className="taxonomy-panel__cancel-btn" onClick={() => setEditingVenue(null)} aria-label="Cancel">✕</button>
                        </div>
                      </div>
                    ) : (
                      <>
                        <div className="taxonomy-venue-info">
                          <span className="taxonomy-venue-abbr">{v.abbreviation || v.name}</span>
                          <span className="taxonomy-venue-name">{v.name}</span>
                          <span className={`taxonomy-venue-type taxonomy-venue-type--${v.venue_type}`}>
                            {v.venue_type === "journal" ? "Journal" : "Conference"}
                          </span>
                        </div>
                        <div className="taxonomy-panel__item-actions">
                          <button className="taxonomy-panel__edit-btn" onClick={() => setEditingVenue({ id: v.id, name: v.name, sort_order: v.sort_order, abbreviation: v.abbreviation, venue_type: v.venue_type })} title="Edit" aria-label="Edit venue">
                            <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" /><path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" /></svg>
                          </button>
                          <button className="taxonomy-panel__delete-btn" onClick={() => { if (confirm(`Delete venue "${v.name}"?`)) handleDeleteVenue(v.id); }} title="Delete" aria-label="Delete venue">
                            <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><polyline points="3 6 5 6 21 6" /><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" /><path d="M10 11v6" /><path d="M14 11v6" /></svg>
                          </button>
                        </div>
                      </>
                    )}
                  </div>
                ))}
              </div>
              <div className="taxonomy-venue-add">
                <input className="taxonomy-panel__add-input taxonomy-panel__add-input--wide" value={newVenueName} onChange={(e) => setNewVenueName(e.target.value)} placeholder="Full venue name…" />
                <input className="taxonomy-panel__add-input taxonomy-panel__add-input--abbr" value={newVenueAbbr} onChange={(e) => setNewVenueAbbr(e.target.value)} placeholder="Abbr." />
                <select className="taxonomy-panel__type-select" value={newVenueType} onChange={(e) => setNewVenueType(e.target.value as "conference" | "journal")}>
                  <option value="conference">Conference</option>
                  <option value="journal">Journal</option>
                </select>
                <button className="taxonomy-panel__add-btn" onClick={handleAddVenue} disabled={saving || !newVenueName.trim()}>Add</button>
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  );
}
