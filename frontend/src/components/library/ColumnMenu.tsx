import { useEffect, useRef, useState } from "react";
import { IconCheck } from "./icons";
import { LIBRARY_COLUMNS, DEFAULT_COLUMNS, type ColumnId } from "../../lib/libraryColumns";

interface ColumnMenuProps {
  /** Columns the reader has chosen — not necessarily the ones on screen. */
  chosen: ColumnId[];
  /** Chosen but dropped for want of room, so the menu can say why. */
  hidden: ColumnId[];
  /** Chosen but dropped because it would say the same thing on every row. */
  redundant?: ColumnId[];
  onChange: (next: ColumnId[]) => void;
}

/**
 * The table's column chooser.
 *
 * Speaks the same listbox language as the filter facets, so the toolbar has
 * one popover shape rather than two. Title is not in the list: a row without
 * one is not a row.
 */
export default function ColumnMenu({ chosen, hidden, redundant = [], onChange }: ColumnMenuProps) {
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const listRef = useRef<HTMLUListElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const onClick = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") { e.stopPropagation(); setOpen(false); triggerRef.current?.focus(); }
    };
    document.addEventListener("click", onClick);
    document.addEventListener("keydown", onKey);
    return () => { document.removeEventListener("click", onClick); document.removeEventListener("keydown", onKey); };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    listRef.current?.querySelector<HTMLElement>('[role="option"]')?.focus();
  }, [open]);

  const moveFocus = (from: HTMLElement, delta: number | "first" | "last") => {
    const rows = Array.from(listRef.current?.querySelectorAll<HTMLElement>('[role="option"]') ?? []);
    if (rows.length === 0) return;
    if (delta === "first") { rows[0].focus(); return; }
    if (delta === "last") { rows[rows.length - 1].focus(); return; }
    const idx = rows.indexOf(from);
    rows[(idx + delta + rows.length) % rows.length].focus();
  };

  const toggle = (id: ColumnId) => {
    const next = chosen.includes(id) ? chosen.filter((c) => c !== id) : [...chosen, id];
    // Store in table order so the menu, the header strip and the rows agree.
    onChange(LIBRARY_COLUMNS.filter((c) => next.includes(c.id)).map((c) => c.id));
  };

  const isDefault =
    chosen.length === DEFAULT_COLUMNS.length && DEFAULT_COLUMNS.every((c) => chosen.includes(c));

  return (
    <div className="lib-facet lib-columns" ref={wrapRef}>
      <button
        ref={triggerRef}
        type="button"
        className={`lib-facet__trigger lib-columns__trigger${open ? " lib-facet__trigger--open" : ""}`}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        aria-label="Columns"
        title="Choose which columns the table shows"
      >
        {/* An icon button, like the overflow beside it. The word cost the row
            more than it told anyone: the glyph is a table, the menu it opens
            is headed "Columns", and the name is on the button for anything
            that reads it aloud. */}
        <span className="lib-facet__icon" aria-hidden="true">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
            <rect x="3" y="4" width="18" height="16" rx="1.5" />
            <line x1="9.5" y1="4" x2="9.5" y2="20" />
            <line x1="15.5" y1="4" x2="15.5" y2="20" />
          </svg>
        </span>
      </button>

      {open && (
        <div className="lib-facet__menu lib-facet__menu--right">
          <p className="lib-facet__caption">Columns</p>
          <ul
            ref={listRef}
            className="lib-facet__list"
            role="listbox"
            aria-label="Table columns"
            aria-multiselectable
            onKeyDown={(e) => {
              const target = e.target as HTMLElement;
              if (e.key === "ArrowDown") { e.preventDefault(); moveFocus(target, 1); }
              else if (e.key === "ArrowUp") { e.preventDefault(); moveFocus(target, -1); }
              else if (e.key === "Home") { e.preventDefault(); moveFocus(target, "first"); }
              else if (e.key === "End") { e.preventDefault(); moveFocus(target, "last"); }
              else if (e.key === "Enter" || e.key === " ") { e.preventDefault(); target.click(); }
            }}
          >
            <li className="lib-facet__option lib-facet__option--locked" role="presentation">
              <span className="lib-facet__check" aria-hidden="true"><IconCheck /></span>
              <span className="lib-facet__option-label">Title</span>
              <span className="lib-facet__count">always</span>
            </li>
            {LIBRARY_COLUMNS.map((col) => {
              const on = chosen.includes(col.id);
              const repeats = on && redundant.includes(col.id);
              const squeezed = on && !repeats && hidden.includes(col.id);
              return (
                <li
                  key={col.id}
                  role="option"
                  tabIndex={-1}
                  aria-selected={on}
                  className={`lib-facet__option${on ? " lib-facet__option--selected" : ""}`}
                  onClick={() => toggle(col.id)}
                  title={
                    repeats
                      ? "On, but every visible row would say the same thing"
                      : squeezed
                        ? "On, but there is no room for it at this width"
                        : col.hint ?? col.label
                  }
                >
                  <span className="lib-facet__check" aria-hidden="true">{on && <IconCheck />}</span>
                  <span className="lib-facet__option-label">{col.label}</span>
                  {repeats && <span className="lib-columns__squeezed">not here</span>}
                  {squeezed && <span className="lib-columns__squeezed">no room</span>}
                </li>
              );
            })}
          </ul>
          {hidden.length > 0 && (
            <p className="lib-columns__note">
              {hidden.length === 1 ? "One column is" : `${hidden.length} columns are`} hidden until the list
              has more room. Widen the window or close the detail pane.
            </p>
          )}
          {!isDefault && (
            <div className="lib-facet__foot">
              <span className="lib-facet__foot-count">{chosen.length + 1} shown</span>
              <button
                type="button"
                className="lib-facet__foot-clear"
                onClick={() => onChange([...DEFAULT_COLUMNS])}
              >
                Reset
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
