import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { IconCheck, IconSearch } from "./icons";

export interface FacetOption {
  id: string;
  label: string;
  /** How many documents match this option. Rendered right-aligned, quiet. */
  count?: number;
  /** Optional swatch (tag colours) shown before the label. */
  color?: string;
  /** Secondary line under the label — the full venue name behind an acronym. */
  hint?: string;
}

interface FilterMenuProps {
  /** Resting label of the trigger ("Tags", "Year", "Venue"). */
  label: string;
  options: FacetOption[];
  /** Ids of the selected options. Single-mode facets carry 0 or 1. */
  selected: string[];
  onToggle: (id: string) => void;
  onClear: () => void;
  /** "single" closes on pick and swaps the value instead of accumulating. */
  mode?: "multi" | "single";
  /** Overrides the value shown on an active trigger (e.g. "Since 2019"). */
  summary?: string;
  /** Row offered above the list in single mode to return to "no filter". */
  anyLabel?: string;
  /** Kicker above the list, for rows that need a word of framing. */
  caption?: string;
  /** Shown when the list (or the query) yields nothing. */
  emptyLabel?: string;
  searchPlaceholder?: string;
  /** Below this many options the search field is pointless, so it is dropped. */
  searchThreshold?: number;
}

/**
 * One facet of the library filter bar: a pill that opens a listbox popover.
 *
 * Every filter — tags, year, venue — speaks this one language, so the bar has
 * a single shape instead of the slider / pill-row / disclosure-panel mix it
 * replaces. The trigger carries its own state: quiet at rest, accent-tinted
 * with the current value once the facet narrows the list.
 */
export default function FilterMenu({
  label, options, selected, onToggle, onClear,
  mode = "multi", summary, anyLabel, caption, emptyLabel = "Nothing to filter by",
  searchPlaceholder, searchThreshold = 8,
}: FilterMenuProps) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const listRef = useRef<HTMLUListElement | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);

  const searchable = options.length > searchThreshold;

  // Whether the list runs on below its fold. A list cut at a row boundary
  // ("2018" and then nothing) gave no sign there was more; the class fades
  // the last rows out until the end is reached.
  const [moreBelow, setMoreBelow] = useState(false);
  const checkMore = () => {
    const el = listRef.current;
    setMoreBelow(!!el && el.scrollTop + el.clientHeight < el.scrollHeight - 2);
  };

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return options;
    return options.filter((o) =>
      o.label.toLowerCase().includes(q) || (o.hint ?? "").toLowerCase().includes(q)
    );
  }, [options, query]);

  const close = (refocus = true) => {
    setOpen(false);
    setQuery("");
    if (refocus) triggerRef.current?.focus();
  };

  useEffect(() => {
    if (!open) return;
    const onClick = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) close();
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") { e.stopPropagation(); close(); } };
    document.addEventListener("click", onClick);
    document.addEventListener("keydown", onKey);
    return () => { document.removeEventListener("click", onClick); document.removeEventListener("keydown", onKey); };
  }, [open]);

  // The menu hangs from the trigger's left edge, which is wrong for a trigger
  // near the right of a narrow window: there it ran off the screen. Measured
  // before paint and nudged back inside, so it never shows clipped.
  useLayoutEffect(() => {
    const el = menuRef.current;
    if (!open || !el) return;
    el.style.left = "";
    const rect = el.getBoundingClientRect();
    const margin = 8;
    const over = rect.right - (window.innerWidth - margin);
    if (over > 0) el.style.left = `${-Math.min(over, Math.max(0, rect.left - margin))}px`;
  }, [open, visible.length]);

  // Re-measure when the list opens or its rows change (a search narrows it).
  useEffect(() => { if (open) checkMore(); }, [open, visible.length]);

  // Land where the keyboard user expects: in the search field when there is
  // one, otherwise on the current value (or the first row) so arrows move from
  // a real anchor instead of from nowhere.
  useEffect(() => {
    if (!open) return;
    if (searchable) { searchRef.current?.focus(); return; }
    const root = listRef.current;
    const target = root?.querySelector<HTMLElement>('[aria-selected="true"]') ?? root?.querySelector<HTMLElement>('[role="option"]');
    target?.focus();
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

  const pick = (id: string) => {
    onToggle(id);
    if (mode === "single") close();
  };

  const activeCount = selected.length;
  const valueLabel = summary
    ?? (activeCount === 0
      ? ""
      : (() => {
        const first = options.find((o) => o.id === selected[0])?.label ?? "";
        return activeCount > 1 ? `${first} +${activeCount - 1}` : first;
      })());

  return (
    <div className="lib-facet" ref={wrapRef}>
      <button
        ref={triggerRef}
        type="button"
        className={`lib-facet__trigger${activeCount > 0 ? " lib-facet__trigger--active" : ""}${open ? " lib-facet__trigger--open" : ""}`}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        title={activeCount > 0 ? `${label}: ${valueLabel}` : `Filter by ${label.toLowerCase()}`}
      >
        <span className="lib-facet__label">{label}</span>
        {activeCount > 0 && (
          <>
            <span className="lib-facet__sep" aria-hidden="true" />
            <span className="lib-facet__value">{valueLabel}</span>
          </>
        )}
        <svg className="lib-facet__chevron" width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <polyline points="6 9 12 15 18 9" />
        </svg>
      </button>

      {open && (
        <div className="lib-facet__menu" ref={menuRef}>
          {caption && <p className="lib-facet__caption">{caption}</p>}

          {searchable && (
            <div className="lib-facet__search">
              <IconSearch />
              <input
                ref={searchRef}
                type="text"
                value={query}
                placeholder={searchPlaceholder ?? `Filter ${label.toLowerCase()}…`}
                aria-label={`Search ${label.toLowerCase()}`}
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "ArrowDown") {
                    e.preventDefault();
                    listRef.current?.querySelector<HTMLElement>('[role="option"]')?.focus();
                  }
                }}
              />
            </div>
          )}

          <ul
            ref={listRef}
            className={`lib-facet__list${moreBelow ? " lib-facet__list--more" : ""}`}
            onScroll={checkMore}
            role="listbox"
            aria-label={label}
            aria-multiselectable={mode === "multi"}
            onKeyDown={(e) => {
              const target = e.target as HTMLElement;
              if (e.key === "ArrowDown") { e.preventDefault(); moveFocus(target, 1); }
              else if (e.key === "ArrowUp") { e.preventDefault(); moveFocus(target, -1); }
              else if (e.key === "Home") { e.preventDefault(); moveFocus(target, "first"); }
              else if (e.key === "End") { e.preventDefault(); moveFocus(target, "last"); }
              else if (e.key === "Enter" || e.key === " ") { e.preventDefault(); target.click(); }
            }}
          >
            {mode === "single" && anyLabel && (
              <li
                role="option"
                tabIndex={-1}
                aria-selected={activeCount === 0}
                className={`lib-facet__option${activeCount === 0 ? " lib-facet__option--selected" : ""}`}
                onClick={() => { onClear(); close(); }}
              >
                <span className="lib-facet__check" aria-hidden="true">{activeCount === 0 && <IconCheck />}</span>
                <span className="lib-facet__option-label">{anyLabel}</span>
              </li>
            )}

            {visible.map((opt) => {
              const isOn = selected.includes(opt.id);
              return (
                <li
                  key={opt.id}
                  role="option"
                  tabIndex={-1}
                  aria-selected={isOn}
                  className={`lib-facet__option${isOn ? " lib-facet__option--selected" : ""}${opt.count === 0 && !isOn ? " lib-facet__option--empty" : ""}`}
                  onClick={() => pick(opt.id)}
                  title={opt.hint || opt.label}
                >
                  <span className="lib-facet__check" aria-hidden="true">{isOn && <IconCheck />}</span>
                  {opt.color && <span className="lib-facet__dot" style={{ background: opt.color }} aria-hidden="true" />}
                  <span className="lib-facet__option-label">{opt.label}</span>
                  {opt.count !== undefined && <span className="lib-facet__count">{opt.count}</span>}
                </li>
              );
            })}

            {visible.length === 0 && (
              <li className="lib-facet__empty" role="presentation">{query ? "No matches" : emptyLabel}</li>
            )}
          </ul>

          {activeCount > 0 && mode === "multi" && (
            <div className="lib-facet__foot">
              <span className="lib-facet__foot-count">{activeCount} selected</span>
              <button type="button" className="lib-facet__foot-clear" onClick={() => { onClear(); close(); }}>
                Clear
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
