import { useEffect, useId, useMemo, useRef, useState, type CSSProperties } from "react";
import { getCollectionColor } from "../../lib/collectionColors";
import { IconCheck, IconSearch } from "../library/icons";

interface Props {
  /** The collection picked; "" is the unfiled papers. */
  value: string;
  /** Every collection offered, in order. */
  options: string[];
  /** The collections still in the library; any other option is marked gone. */
  present: string[];
  onChange: (collection: string) => void;
  disabled?: boolean;
  /** Id of the visible label that names the field. */
  labelledBy: string;
}

/** Above this many collections the list gets a filter field. */
const SEARCH_THRESHOLD = 8;

/** "Robotics/Grasping" as "Robotics / Grasping", "" as the unfiled papers. */
function pathLabel(path: string): string {
  return path ? path.split("/").join(" / ") : "Unfiled papers";
}

/**
 * The collection a topic watch is kept for: a field-shaped button that opens
 * the library's own listbox (the filter menus' look and keys) in place of the
 * browser's native select, so this dialog's dropdown looks and behaves like
 * every other one in the app.
 */
export default function WatchCollectionPicker({ value, options, present, onChange, disabled, labelledBy }: Props) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const listRef = useRef<HTMLUListElement | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);
  const valueId = useId();
  const searchable = options.length > SEARCH_THRESHOLD;

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    return q ? options.filter((o) => pathLabel(o).toLowerCase().includes(q)) : options;
  }, [options, query]);

  const colorOf = (c: string) => (c && present.includes(c) ? getCollectionColor(c, present).solid : undefined);

  const close = (refocus = true) => {
    setOpen(false);
    setQuery("");
    if (refocus) triggerRef.current?.focus();
  };

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false);
        setQuery("");
      }
    };
    // On the document, so it runs before the dialog's own Escape (on the
    // window) and closes only the list.
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.stopPropagation();
      setOpen(false);
      setQuery("");
      triggerRef.current?.focus();
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  // Land in the filter field when there is one, otherwise on the current
  // value, so the arrows move from a real anchor.
  useEffect(() => {
    if (!open) return;
    if (searchable) { searchRef.current?.focus(); return; }
    const root = listRef.current;
    (root?.querySelector<HTMLElement>('[aria-selected="true"]') ?? root?.querySelector<HTMLElement>('[role="option"]'))?.focus();
  }, [open, searchable]);

  const moveFocus = (from: HTMLElement, delta: number | "first" | "last") => {
    const rows = Array.from(listRef.current?.querySelectorAll<HTMLElement>('[role="option"]') ?? []);
    if (rows.length === 0) return;
    if (delta === "first") { rows[0].focus(); return; }
    if (delta === "last") { rows[rows.length - 1].focus(); return; }
    const idx = rows.indexOf(from);
    if (idx === -1) { rows[delta > 0 ? 0 : rows.length - 1].focus(); return; }
    rows[(idx + delta + rows.length) % rows.length].focus();
  };

  const pick = (c: string) => {
    onChange(c);
    close();
  };

  const currentColor = colorOf(value);
  const currentGone = !present.includes(value);

  return (
    <div className="watch-picker" ref={wrapRef}>
      <button
        ref={triggerRef}
        type="button"
        className={`watch-dialog__input watch-picker__trigger${open ? " is-open" : ""}`}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-labelledby={`${labelledBy} ${valueId}`}
        disabled={disabled}
        onClick={() => (open ? close(false) : setOpen(true))}
        onKeyDown={(e) => {
          if (!open && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
            e.preventDefault();
            setOpen(true);
          }
        }}
      >
        <span
          className="watch-picker__dot"
          style={{ "--watch-picker-col": currentColor } as CSSProperties}
          aria-hidden="true"
        />
        <span id={valueId} className="watch-picker__value">
          {options.length === 0 ? "No collections yet" : pathLabel(value)}
          {currentGone && options.length > 0 && <span className="watch-picker__gone"> (no longer in your library)</span>}
        </span>
        <svg className="watch-picker__chevron" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <polyline points="6 9 12 15 18 9" />
        </svg>
      </button>

      {open && (
        <div className="lib-facet__menu watch-picker__menu">
          {searchable && (
            <div className="lib-facet__search">
              <IconSearch />
              <input
                ref={searchRef}
                type="text"
                value={query}
                placeholder="Find a collection…"
                aria-label="Find a collection"
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "ArrowDown") {
                    e.preventDefault();
                    listRef.current?.querySelector<HTMLElement>('[role="option"]')?.focus();
                  } else if (e.key === "Enter" && visible.length === 1) {
                    e.preventDefault();
                    pick(visible[0]);
                  }
                }}
              />
            </div>
          )}
          <ul
            ref={listRef}
            className="lib-facet__list"
            role="listbox"
            aria-labelledby={labelledBy}
            onKeyDown={(e) => {
              const target = e.target as HTMLElement;
              if (e.key === "ArrowDown") { e.preventDefault(); moveFocus(target, 1); }
              else if (e.key === "ArrowUp") { e.preventDefault(); moveFocus(target, -1); }
              else if (e.key === "Home") { e.preventDefault(); moveFocus(target, "first"); }
              else if (e.key === "End") { e.preventDefault(); moveFocus(target, "last"); }
              else if (e.key === "Enter" || e.key === " ") { e.preventDefault(); target.click(); }
              else if (e.key === "Tab") { setOpen(false); setQuery(""); }
            }}
          >
            {visible.map((c) => {
              const on = c === value;
              const color = colorOf(c);
              return (
                <li
                  key={c || "__unfiled"}
                  role="option"
                  tabIndex={-1}
                  aria-selected={on}
                  className={`lib-facet__option${on ? " lib-facet__option--selected" : ""}`}
                  onClick={() => pick(c)}
                  title={pathLabel(c)}
                >
                  <span className="lib-facet__check" aria-hidden="true">{on && <IconCheck />}</span>
                  {color && <span className="lib-facet__dot" style={{ background: color }} aria-hidden="true" />}
                  <span className="lib-facet__option-label">
                    {pathLabel(c)}
                    {!present.includes(c) && <span className="watch-picker__gone"> (no longer in your library)</span>}
                  </span>
                </li>
              );
            })}
            {visible.length === 0 && (
              <li className="lib-facet__empty" role="presentation">No matches</li>
            )}
          </ul>
        </div>
      )}
    </div>
  );
}
