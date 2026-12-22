import { useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { adminSend, useAdminData } from "./useAdminData";
import { ConfirmDialog, Empty, ErrorBanner, PageHeader, Panel } from "./ui";
import { IconPencil, IconTrash } from "../library/icons";

/**
 * The fields, subcategories and venues people pick from in their profile, as
 * three lists side by side: choosing a row in one fills the next.
 */

interface Field {
  id: number;
  name: string;
  sort_order: number;
}

interface Subcategory extends Field {
  field_id: number;
}

interface Venue extends Field {
  subcategory_id: number;
  abbreviation: string;
  venue_type: string;
}

type VenueInput = Pick<Venue, "name" | "abbreviation" | "venue_type">;

const API = "/api/admin/taxonomy";

/** A row's Edit and Delete buttons, named after the row for screen readers. */
function RowActions({ name, onEdit, onDelete }: { name: string; onEdit: () => void; onDelete: () => void }) {
  return (
    <span className="admin-row-actions">
      <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost admin-btn--icon" onClick={onEdit} aria-label={`Edit ${name}`} title="Edit">
        <IconPencil />
      </button>
      <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost admin-btn--icon admin-btn--quiet-danger" onClick={onDelete} aria-label={`Delete ${name}`} title="Delete…">
        <IconTrash />
      </button>
    </span>
  );
}

function NameForm({ initial = "", label, submit, busy, onSubmit, onCancel }: { initial?: string; label: string; submit: string; busy: boolean; onSubmit: (name: string) => Promise<boolean>; onCancel?: () => void }) {
  const [name, setName] = useState(initial);
  const send = (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim()) return;
    void onSubmit(name.trim()).then((ok) => ok && !onCancel && setName(""));
  };
  return (
    <form className="admin-tax__form" onSubmit={send} onKeyDown={(e) => e.key === "Escape" && onCancel?.()}>
      <input className="admin-input" value={name} onChange={(e) => setName(e.target.value)} placeholder={label} aria-label={label} autoFocus={!!onCancel} />
      <button type="submit" className="admin-btn admin-btn--sm" disabled={busy || !name.trim()}>
        {submit}
      </button>
      {onCancel && (
        <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={onCancel}>
          Cancel
        </button>
      )}
    </form>
  );
}

function VenueForm({ initial, submit, busy, onSubmit, onCancel }: { initial?: VenueInput; submit: string; busy: boolean; onSubmit: (v: VenueInput) => Promise<boolean>; onCancel?: () => void }) {
  const blank: VenueInput = { name: "", abbreviation: "", venue_type: "conference" };
  const [v, setV] = useState<VenueInput>(initial ?? blank);
  const send = (e: FormEvent) => {
    e.preventDefault();
    if (!v.name.trim()) return;
    void onSubmit({ name: v.name.trim(), abbreviation: v.abbreviation.trim(), venue_type: v.venue_type }).then((ok) => ok && !onCancel && setV(blank));
  };
  return (
    <form className="admin-tax__form admin-tax__form--venue" onSubmit={send} onKeyDown={(e) => e.key === "Escape" && onCancel?.()}>
      <input className="admin-input" value={v.name} onChange={(e) => setV({ ...v, name: e.target.value })} placeholder={initial ? "Venue name" : "Add a venue"} aria-label="Venue name" autoFocus={!!onCancel} />
      <input className="admin-input admin-tax__abbr" value={v.abbreviation} onChange={(e) => setV({ ...v, abbreviation: e.target.value })} placeholder="Abbreviation" aria-label="Abbreviation" />
      <select className="admin-input" value={v.venue_type} onChange={(e) => setV({ ...v, venue_type: e.target.value })} aria-label="Type">
        <option value="conference">Conference</option>
        <option value="journal">Journal</option>
      </select>
      <button type="submit" className="admin-btn admin-btn--sm" disabled={busy || !v.name.trim()}>
        {submit}
      </button>
      {onCancel && (
        <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={onCancel}>
          Cancel
        </button>
      )}
    </form>
  );
}

/** One list: its rows, then the form that adds to it. */
function Column({ title, rows, loading, error, empty, prompt, children }: { title: string; rows: ReactNode[] | null; loading: boolean; error: string | null; empty: string; /** Shown instead of the list while nothing is chosen in the one before. */ prompt?: string; children: ReactNode }) {
  return (
    <Panel flush title={title}>
      {prompt ? (
        <Empty>{prompt}</Empty>
      ) : (
        <>
          {rows && rows.length > 0 ? <ul className="admin-tax__list">{rows}</ul> : <Empty>{rows ? empty : loading ? "Loading…" : error ? "Not loaded." : empty}</Empty>}
          {rows && children}
        </>
      )}
    </Panel>
  );
}

export default function AdminTaxonomy() {
  const [field, setField] = useState<Field | null>(null);
  const [subcat, setSubcat] = useState<Subcategory | null>(null);
  const fields = useAdminData<Field[]>(`${API}/fields`);
  const subcats = useAdminData<Subcategory[]>(field && `${API}/fields/${field.id}/subcategories`);
  const venues = useAdminData<Venue[]>(subcat && `${API}/subcategories/${subcat.id}/venues`);
  // The hook keeps the last list while the next one loads; a list belongs to
  // what is chosen now, so an old one counts as not loaded yet.
  const subcatRows = subcats.data?.every((s) => s.field_id === field?.id) && !(subcats.loading && subcats.data.length === 0) ? subcats.data : null;
  const venueRows = venues.data?.every((v) => v.subcategory_id === subcat?.id) && !(venues.loading && venues.data.length === 0) ? venues.data : null;

  const [editing, setEditing] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<{ title: string; text: string; run: () => void } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // On a phone the lists stack, so choosing a row moves on to the next one.
  const nextRef = useRef<HTMLDivElement>(null);
  const venuesRef = useRef<HTMLDivElement>(null);
  const reveal = (el: HTMLElement | null) => {
    if (el && el.getBoundingClientRect().top > window.innerHeight * 0.6) el.scrollIntoView({ block: "start", behavior: "smooth" });
  };
  useEffect(() => {
    if (field) reveal(nextRef.current);
  }, [field]);
  useEffect(() => {
    if (subcat) reveal(venuesRef.current);
  }, [subcat]);

  const save = (path: string, method: "POST" | "PUT" | "DELETE", body: unknown, reload: () => void): Promise<boolean> => {
    setBusy(true);
    setError(null);
    return adminSend(`${API}/${path}`, method, body)
      .then(() => {
        setEditing(null);
        reload();
        return true;
      })
      .catch((e: Error) => {
        setError(e.message);
        return false;
      })
      .finally(() => setBusy(false));
  };

  const row = (key: string, name: string, selected: boolean, choose: () => void, form: ReactNode, onDelete: () => void) => (
    <li key={key} className={`admin-tax__row${selected ? " is-selected" : ""}`}>
      {editing === key ? (
        form
      ) : (
        <>
          <button type="button" className="admin-tax__pick" onClick={choose} aria-pressed={selected}>
            {name}
          </button>
          <RowActions name={name} onEdit={() => setEditing(key)} onDelete={onDelete} />
        </>
      )}
    </li>
  );

  const loadErrors = [fields, subcats, venues].filter((d) => d.error);

  return (
    <>
      <PageHeader title="Taxonomy" description="The research fields, subcategories and venues people choose from in their profile." />
      {loadErrors.length > 0 && <ErrorBanner message={loadErrors[0].error!} onRetry={() => loadErrors.forEach((d) => d.reload())} />}
      {error && <ErrorBanner message={error} />}

      <div className="admin-tax">
        <Column
          title="Fields"
          loading={fields.loading}
          error={fields.error}
          empty="No fields yet."
          rows={
            fields.data &&
            fields.data.map((f) =>
              row(
                `f${f.id}`,
                f.name,
                field?.id === f.id,
                () => {
                  setField(f);
                  setSubcat(null);
                },
                <NameForm initial={f.name} label="Field name" submit="Save" busy={busy} onCancel={() => setEditing(null)} onSubmit={(name) => save(`fields/${f.id}`, "PUT", { name, sort_order: f.sort_order }, fields.reload)} />,
                () =>
                  setDeleting({
                    title: `Delete ${f.name}?`,
                    text: "Its subcategories and their venues are deleted too. This cannot be undone.",
                    run: () =>
                      void save(`fields/${f.id}`, "DELETE", undefined, fields.reload).then((ok) => {
                        if (ok && field?.id === f.id) {
                          setField(null);
                          setSubcat(null);
                        }
                      }),
                  }),
              ),
            )
          }
        >
          <NameForm label="Add a field" submit="Add" busy={busy} onSubmit={(name) => save("fields", "POST", { name, sort_order: fields.data?.length ?? 0 }, fields.reload)} />
        </Column>

        <div ref={nextRef} className={field ? undefined : "admin-tax__waiting"}>
          <Column
            title={field ? `Subcategories of ${fields.data?.find((f) => f.id === field.id)?.name ?? field.name}` : "Subcategories"}
            loading={subcats.loading}
            error={subcats.error}
            empty="No subcategories yet."
            prompt={field ? undefined : "Choose a field to see its subcategories."}
            rows={
              subcatRows &&
              subcatRows.map((s) =>
                row(
                  `s${s.id}`,
                  s.name,
                  subcat?.id === s.id,
                  () => setSubcat(s),
                  <NameForm initial={s.name} label="Subcategory name" submit="Save" busy={busy} onCancel={() => setEditing(null)} onSubmit={(name) => save(`subcategories/${s.id}`, "PUT", { name, sort_order: s.sort_order }, subcats.reload)} />,
                  () =>
                    setDeleting({
                      title: `Delete ${s.name}?`,
                      text: "Its venues are deleted too. This cannot be undone.",
                      run: () => void save(`subcategories/${s.id}`, "DELETE", undefined, subcats.reload).then((ok) => ok && subcat?.id === s.id && setSubcat(null)),
                    }),
                ),
              )
            }
          >
            <NameForm key={field?.id} label="Add a subcategory" submit="Add" busy={busy} onSubmit={(name) => save(`fields/${field!.id}/subcategories`, "POST", { name, sort_order: subcatRows?.length ?? 0 }, subcats.reload)} />
          </Column>
        </div>

        <div ref={venuesRef} className={subcat ? undefined : "admin-tax__waiting"}>
          <Column
            title={subcat ? `Venues in ${subcatRows?.find((s) => s.id === subcat.id)?.name ?? subcat.name}${venueRows ? ` (${venueRows.length})` : ""}` : "Venues"}
            loading={venues.loading}
            error={venues.error}
            empty="No venues yet."
            prompt={subcat ? undefined : "Choose a subcategory to see its venues."}
            rows={
              venueRows &&
              venueRows.map((v) => (
                <li key={v.id} className="admin-tax__row">
                  {editing === `v${v.id}` ? (
                    <VenueForm initial={v} submit="Save" busy={busy} onCancel={() => setEditing(null)} onSubmit={(b) => save(`venues/${v.id}`, "PUT", { ...b, sort_order: v.sort_order }, venues.reload)} />
                  ) : (
                    <>
                      <span className="admin-tax__venue">
                        <strong>{v.abbreviation || v.name}</strong>
                        <small>
                          {v.abbreviation && v.abbreviation !== v.name ? `${v.name} · ` : ""}
                          {v.venue_type === "journal" ? "Journal" : "Conference"}
                        </small>
                      </span>
                      <RowActions
                        name={v.abbreviation || v.name}
                        onEdit={() => setEditing(`v${v.id}`)}
                        onDelete={() => setDeleting({ title: `Delete ${v.abbreviation || v.name}?`, text: "This cannot be undone.", run: () => void save(`venues/${v.id}`, "DELETE", undefined, venues.reload) })}
                      />
                    </>
                  )}
                </li>
              ))
            }
          >
            <VenueForm key={subcat?.id} submit="Add" busy={busy} onSubmit={(b) => save(`subcategories/${subcat!.id}/venues`, "POST", { ...b, sort_order: venueRows?.length ?? 0 }, venues.reload)} />
          </Column>
        </div>
      </div>

      {deleting && (
        <ConfirmDialog
          title={deleting.title}
          confirmLabel="Delete"
          onCancel={() => setDeleting(null)}
          onConfirm={() => {
            deleting.run();
            setDeleting(null);
          }}
        >
          <p>{deleting.text}</p>
        </ConfirmDialog>
      )}
    </>
  );
}
