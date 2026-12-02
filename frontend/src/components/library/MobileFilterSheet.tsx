import { useEffect, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useMobileSheet } from "../../hooks/useMobileSheet";
import { IconX } from "./icons";
import type { FacetOption } from "./FilterMenu";

export interface SheetFacetGroup {
  key: string;
  label: string;
  /** "single" swaps the value on pick; "multi" accumulates. */
  mode?: "multi" | "single";
  /** The chip that returns a single-mode group to "no filter". */
  anyLabel?: string;
  options: FacetOption[];
  /** Ids of the selected options. */
  selected: string[];
  onToggle: (id: string) => void;
  onClear: () => void;
  /** Chips shown before the group collapses behind "Show all". */
  previewCount?: number;
}

interface MobileFilterSheetProps {
  open: boolean;
  onClose: () => void;
  /** Sorting, when this sheet also offers it. The library leaves it out: its
   *  order has one control of its own (the sort label over the list). */
  sortOptions?: { value: string; label: string }[];
  sortValue?: string;
  onSort?: (value: string) => void;
  /** The collection scope tree. It sits after sort, folded behind one row
   *  that names the current scope, so a sheet titled "Sort & filter" opens
   *  on sorting rather than on a navigation tree. */
  scope?: ReactNode;
  /** The current scope's name, shown on the folded scope row. */
  scopeLabel?: string;
  groups: SheetFacetGroup[];
  /** Metadata completeness: one on/off filter rather than a list of values. */
  metadata?: { incomplete: number; on: boolean; onToggle: (on: boolean) => void };
  /** Facets currently narrowing the list — drives the Reset control. */
  activeCount: number;
  onReset: () => void;
  /** How many documents the current filters leave. */
  resultCount: number;
  /** What the footer counts, where it is not documents — discovery shows the
   *  same sheet over a list of papers. */
  resultNoun?: { one: string; many: string };
  /** A last section of the surface's own, after the facets: discovery puts
   *  the papers already answered for here, behind one row. */
  extra?: ReactNode;
}

const DEFAULT_PREVIEW = 10;

// Sort values shaped "field:dir" are shown as one chip per field plus a
// direction switch, rather than one chip per field × direction: nine
// wrapping pills read as nine unrelated choices. Values without a ":"
// (discovery's) keep a chip each.
const FIELD_LABELS: Record<string, string> = {
  relevance: "Best match",
  created: "Date added",
  title: "Title",
  authors: "Authors",
  year: "Year",
  venue: "Venue",
  collection: "Collection",
  citations: "Citations",
};
const DIR_LABELS: Record<string, string> = {
  "created:desc": "Newest first",
  "created:asc": "Oldest first",
  "title:asc": "A–Z",
  "title:desc": "Z–A",
  "authors:asc": "A–Z",
  "authors:desc": "Z–A",
  "year:desc": "Newest first",
  "year:asc": "Oldest first",
  "venue:asc": "A–Z",
  "venue:desc": "Z–A",
  "citations:desc": "Most first",
  "citations:asc": "Fewest first",
};

function sortFieldsOf(options: { value: string; label: string }[]) {
  const fields: { key: string; label: string; options: { value: string; label: string }[] }[] = [];
  for (const opt of options) {
    const key = opt.value.includes(":") ? opt.value.split(":")[0] : opt.value;
    let f = fields.find((x) => x.key === key);
    if (!f) {
      f = { key, label: opt.value.includes(":") ? (FIELD_LABELS[key] ?? opt.label) : opt.label, options: [] };
      fields.push(f);
    }
    f.options.push(opt);
  }
  return fields;
}

/**
 * Sort and filter on a phone, as one bottom sheet.
 *
 * The desktop toolbar can afford a pill per facet and a sort menu beside
 * them. A phone cannot: those six controls became a clipped sideways-scrolling
 * strip that cost a third row of chrome and still hid half of itself. Here
 * every facet is a section of one sheet, opened from one trigger, with the
 * values as wrapping chips — the whole filter state legible at once instead
 * of one dropdown at a time. The collection scope leads it, as the `scope`
 * section: on a phone it is a section of this sheet rather than a sticky row
 * of its own above the list.
 *
 * Choices apply immediately, so the footer button is a way out rather than a
 * commit: it says what the list will hold, and the count updates as you tap.
 */
export default function MobileFilterSheet({
  open, onClose, sortOptions, sortValue, onSort,
  scope, scopeLabel, groups, metadata, activeCount, onReset, resultCount,
  resultNoun = { one: "paper", many: "papers" }, extra,
}: MobileFilterSheetProps) {
  const sheetHandles = useMobileSheet({ onClose, active: open });
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [scopeOpen, setScopeOpen] = useState(false);

  // Escape closes, and the page behind stops scrolling while the sheet is up.
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      // A collection's "..." menu opens over the sheet from the scope section
      // and portals to <body>, so its own Escape handler is a sibling of this
      // one rather than a child — stopPropagation cannot hold it back. While
      // one is up, Escape belongs to it: closing the sheet out from under an
      // open menu takes away more than was asked for.
      if (document.querySelector(".lib-tab-menu")) return;
      e.stopPropagation();
      onClose();
    };
    document.addEventListener("keydown", onKey);
    document.documentElement.classList.add("scroll-locked");
    return () => {
      document.removeEventListener("keydown", onKey);
      document.documentElement.classList.remove("scroll-locked");
    };
  }, [open, onClose]);

  // Long groups reopen collapsed: the sheet is a summary of the whole filter
  // state, and it can only be that if no one section runs off the screen.
  useEffect(() => { if (!open) { setExpanded({}); setScopeOpen(false); } }, [open]);

  if (!open) return null;

  const sortFields = onSort && sortOptions && sortValue ? sortFieldsOf(sortOptions) : [];
  const activeField = sortFields.find((f) => f.options.some((o) => o.value === sortValue));

  const sheet = (
    <div className="lib-fsheet-backdrop" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <div
        className="lib-fsheet"
        role="dialog"
        aria-modal="true"
        aria-label={onSort ? "Sort and filter" : "Filter"}
        ref={sheetHandles.ref}
      >
        <span className="lib-fsheet__grab" data-sheet-handle aria-hidden="true" />

        <header className="lib-fsheet__head">
          <h2 className="lib-fsheet__title">{onSort ? <>Sort &amp; filter</> : "Filter"}</h2>
          {activeCount > 0 && (
            <button type="button" className="lib-fsheet__reset" onClick={onReset}>
              Reset
            </button>
          )}
          <button type="button" className="lib-fsheet__close" onClick={onClose} aria-label="Close">
            <IconX />
          </button>
        </header>

        <div className="lib-fsheet__body">
          {onSort && sortValue && (
          <section className="lib-fsheet__group">
            <h3 className="lib-fsheet__group-title" id="fsheet-sort">Sort by</h3>
            <div className="lib-fsheet__chips" role="radiogroup" aria-labelledby="fsheet-sort">
              {sortFields.map((f) => {
                const on = f.options.some((o) => o.value === sortValue);
                return (
                  <button
                    key={f.key}
                    type="button"
                    role="radio"
                    aria-checked={on}
                    className={`lib-fchip${on ? " lib-fchip--on" : ""}`}
                    onClick={() => {
                      if (on) return;
                      // Keep the direction the reader had, where the new
                      // field offers it; otherwise its natural first order.
                      const dir = sortValue.split(":")[1];
                      const keep = f.options.find((o) => o.value.split(":")[1] === dir);
                      onSort((keep ?? f.options[0]).value);
                    }}
                  >
                    {f.label}
                  </button>
                );
              })}
            </div>
            {activeField && activeField.options.length > 1 && (
              <div className="lib-fsheet__segmented" role="radiogroup" aria-label="Order">
                {activeField.options.map((o) => {
                  const on = o.value === sortValue;
                  return (
                    <button
                      key={o.value}
                      type="button"
                      role="radio"
                      aria-checked={on}
                      className={`lib-fsheet__segment${on ? " lib-fsheet__segment--on" : ""}`}
                      onClick={() => onSort(o.value)}
                    >
                      {DIR_LABELS[o.value] ?? o.label}
                    </button>
                  );
                })}
              </div>
            )}
          </section>
          )}

          {/* Scope, folded to one row that names where the list is. The tree
              behind it carries each collection's own actions (rename, share,
              delete, "new collection"), which a phone has nowhere else to
              reach — so it stays here, one tap away, instead of being the
              first thing a sheet called "Sort & filter" shows. */}
          {scope && (
            <section className="lib-fsheet__group">
              <h3 className="lib-fsheet__group-title" id="fsheet-scope">Collection</h3>
              <button
                type="button"
                className={`lib-fsheet__scope-row${scopeOpen ? " lib-fsheet__scope-row--open" : ""}`}
                aria-expanded={scopeOpen}
                aria-controls="fsheet-scope-tree"
                onClick={() => setScopeOpen((v) => !v)}
              >
                <span className="lib-fsheet__scope-label">{scopeLabel ?? "All papers"}</span>
                <span className="lib-fsheet__scope-hint">{scopeOpen ? "Hide" : "Change"}</span>
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
              </button>
              {scopeOpen && <div className="lib-fsheet__scope" id="fsheet-scope-tree">{scope}</div>}
            </section>
          )}

          {groups.map((g) => {
            const preview = g.previewCount ?? DEFAULT_PREVIEW;
            const isOpen = expanded[g.key] ?? false;
            // A selected value never hides behind "Show all" — the sheet has
            // to show what is filtering the list, wherever it sits in the list.
            const shown = isOpen
              ? g.options
              : g.options.filter((o, i) => i < preview || g.selected.includes(o.id));
            const hidden = g.options.length - shown.length;
            const single = g.mode === "single";
            const titleId = `fsheet-${g.key}`;


            return (
              <section className="lib-fsheet__group" key={g.key}>
                <h3 className="lib-fsheet__group-title" id={titleId}>
                  {g.label}
                  {g.selected.length > 0 && (
                    <button type="button" className="lib-fsheet__group-clear" onClick={g.onClear}>
                      Clear
                    </button>
                  )}
                </h3>
                {/* A plain group of toggles rather than a radiogroup, even
                    where the facet takes one value: "Show all" belongs at the
                    end of the chips, where it is found, and a radiogroup is
                    meant to own nothing but radios. */}
                <div className="lib-fsheet__chips" role="group" aria-labelledby={titleId}>
                  {single && g.anyLabel && (
                    <button
                      type="button"
                      aria-pressed={g.selected.length === 0}
                      className={`lib-fchip${g.selected.length === 0 ? " lib-fchip--on" : ""}`}
                      onClick={g.onClear}
                    >
                      {g.anyLabel}
                    </button>
                  )}
                  {shown.map((opt) => {
                    const on = g.selected.includes(opt.id);
                    return (
                      <button
                        key={opt.id}
                        type="button"
                        aria-pressed={on}
                        className={`lib-fchip${on ? " lib-fchip--on" : ""}${opt.count === 0 && !on ? " lib-fchip--empty" : ""}`}
                        onClick={() => g.onToggle(opt.id)}
                        /* A choice that would empty the list is not one: it
                           stays visible (so the set of options reads the
                           same every time) but cannot be picked. */
                        disabled={opt.count === 0 && !on}
                        title={opt.hint || opt.label}
                      >
                        {opt.color && <span className="lib-fchip__dot" style={{ background: opt.color }} aria-hidden="true" />}
                        <span className="lib-fchip__label">{opt.label}</span>
                        {opt.count !== undefined && <span className="lib-fchip__count">{opt.count}</span>}
                      </button>
                    );
                  })}
                  {hidden > 0 && (
                    <button
                      type="button"
                      className="lib-fsheet__more"
                      onClick={() => setExpanded((p) => ({ ...p, [g.key]: true }))}
                    >
                      Show all {g.options.length}
                    </button>
                  )}
                </div>
              </section>
            );
          })}

          {metadata && metadata.incomplete > 0 && (
            <section className="lib-fsheet__group">
              <h3 className="lib-fsheet__group-title" id="fsheet-meta">Metadata</h3>
              <div className="lib-fsheet__chips" role="group" aria-labelledby="fsheet-meta">
                <button
                  type="button"
                  aria-pressed={metadata.on}
                  className={`lib-fchip${metadata.on ? " lib-fchip--on" : ""}`}
                  onClick={() => metadata.onToggle(!metadata.on)}
                >
                  <span className="lib-fchip__label">Incomplete only</span>
                  <span className="lib-fchip__count">{metadata.incomplete}</span>
                </button>
              </div>
            </section>
          )}

          {extra}
        </div>

        <footer className="lib-fsheet__foot">
          <button type="button" className="lib-fsheet__apply" onClick={onClose}>
            Show {resultCount} {resultCount === 1 ? resultNoun.one : resultNoun.many}
          </button>
        </footer>
      </div>
    </div>
  );

  // Portalled to <body>: inside the sticky toolbar the sheet would paint in
  // that stacking context, under the bottom tab bar.
  return createPortal(sheet, document.body);
}
