import { useEffect, useId, useRef } from "react";
import type { SizeBy } from "../../lib/paperGraph";
import {
  CITATION_FLOORS,
  STATUS_KEYS,
  STATUS_LABELS,
  activeFilterCount,
  noMapFilters,
  type FilterBounds,
  type MapFilters,
  type StatusKey,
} from "../../lib/mapFilters";
import { IconSliders } from "./icons";

/**
 * The map's filters: one button, and the sheet it opens.
 *
 * Every control here is a question about the papers *outside* the library —
 * which are peer-reviewed, which are recent, which touch more than one of the
 * reader's papers, which the field has itself taken up — and each is offered
 * only when the map has the data to answer it. A status switch over a cloud
 * nobody has looked up, or a citation floor with no counts behind it, is a
 * control that greys everything and explains nothing.
 *
 * Nothing is applied on a button press: the map answers as each control
 * moves, which is what makes a slider worth having.
 */

interface Props {
  open: boolean;
  onOpen: (open: boolean) => void;
  filters: MapFilters;
  onFilters: (next: MapFilters) => void;
  sizeBy: SizeBy;
  onSizeBy: (next: SizeBy) => void;
  bounds: FilterBounds;
  /** Outside papers still lit, and how many there are, while narrowing. */
  matching: { lit: number; of: number } | null;
}

export default function CitationMapFilters({
  open, onOpen, filters, onFilters, sizeBy, onSizeBy, bounds, matching,
}: Props) {
  const rootRef = useRef<HTMLDivElement | null>(null);
  const id = useId();
  const active = activeFilterCount(filters);
  const outside = bounds.citers + bounds.foundations;

  // A press anywhere else puts the sheet away, the way a menu behaves.
  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) onOpen(false);
    };
    // Escape is listened for on the document, not the sheet: pressing Reset
    // removes the Reset button, and focus goes with it.
    const escape = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.stopPropagation();
      onOpen(false);
    };
    document.addEventListener("mousedown", away);
    document.addEventListener("keydown", escape, true);
    return () => {
      document.removeEventListener("mousedown", away);
      document.removeEventListener("keydown", escape, true);
    };
  }, [open, onOpen]);

  const set = (patch: Partial<MapFilters>) => onFilters({ ...filters, ...patch });

  const toggleStatus = (key: StatusKey) => {
    const has = filters.status.includes(key);
    const next = has ? filters.status.filter((s) => s !== key) : [...filters.status, key];
    // All three on is the same question as none on.
    set({ status: next.length === STATUS_KEYS.length ? [] : next });
  };

  const [minYear, maxYear] = bounds.years ?? [0, 0];
  const from = Math.max(minYear, Math.min(filters.yearFrom ?? minYear, maxYear));
  const to = Math.min(maxYear, Math.max(filters.yearTo ?? maxYear, minYear));
  // Whether anything in the sheet is away from rest, size included.
  const dirty = active > 0 || sizeBy !== "reach";
  const reachCeiling = Math.min(bounds.maxReach, 12);

  return (
    <div className="dsc-mapfilter" ref={rootRef}>
      <button
        type="button"
        className={`dsc-map__text-btn${active > 0 ? " is-active" : ""}`}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => onOpen(!open)}
      >
        <IconSliders />
        Filter
        {active > 0 && <span className="dsc-map__chip-n">{active}</span>}
      </button>

      {open && (
        <div className="dsc-mapfilter__pop" id={id} role="dialog" aria-label="Filter the map">
          {outside > 0 && (
            <fieldset className="dsc-mapfilter__group">
              <legend>Publication status</legend>
              <div className="dsc-mapfilter__chips">
                {STATUS_KEYS.map((key) => (
                  <button
                    key={key}
                    type="button"
                    className="dsc-map__chip"
                    aria-pressed={filters.status.includes(key)}
                    disabled={bounds.status[key] === 0}
                    title={key === "unknown" ? "Papers whose venue has not been looked up yet" : undefined}
                    onClick={() => toggleStatus(key)}
                  >
                    {STATUS_LABELS[key]}
                    <span className="dsc-map__chip-n">{bounds.status[key].toLocaleString()}</span>
                  </button>
                ))}
              </div>
            </fieldset>
          )}

          {bounds.years && maxYear > minYear && (
            <fieldset className="dsc-mapfilter__group">
              <legend>
                Published
                <output>{from === minYear && to === maxYear ? "any year" : from === to ? String(from) : `${from}–${to}`}</output>
              </legend>
              <label className="dsc-mapfilter__range">
                <span>From</span>
                <input
                  type="range" min={minYear} max={maxYear} step={1} value={from}
                  aria-valuetext={String(from)}
                  onChange={(e) => {
                    const v = Number(e.target.value);
                    set({ yearFrom: v <= minYear ? null : v, yearTo: filters.yearTo !== null && filters.yearTo < v ? v : filters.yearTo });
                  }}
                />
              </label>
              <label className="dsc-mapfilter__range">
                <span>To</span>
                <input
                  type="range" min={minYear} max={maxYear} step={1} value={to}
                  aria-valuetext={String(to)}
                  onChange={(e) => {
                    const v = Number(e.target.value);
                    set({ yearTo: v >= maxYear ? null : v, yearFrom: filters.yearFrom !== null && filters.yearFrom > v ? v : filters.yearFrom });
                  }}
                />
              </label>
            </fieldset>
          )}

          {reachCeiling > 1 && (
            <fieldset className="dsc-mapfilter__group">
              <legend>
                Tied to your papers
                <output>{filters.minReach > 1 ? `${filters.minReach} or more` : "any number"}</output>
              </legend>
              <label className="dsc-mapfilter__range">
                <span className="sr-only">Fewest of your papers an outside paper must cite or be cited by</span>
                <input
                  type="range" min={1} max={reachCeiling} step={1}
                  value={Math.min(filters.minReach, reachCeiling)}
                  aria-valuetext={`${filters.minReach} or more of your papers`}
                  onChange={(e) => set({ minReach: Number(e.target.value) })}
                />
              </label>
            </fieldset>
          )}

          {bounds.hasCitations && (
            <fieldset className="dsc-mapfilter__group">
              <legend>Cited at least</legend>
              <div className="dsc-mapfilter__chips">
                {CITATION_FLOORS.map((n) => (
                  <button
                    key={n}
                    type="button"
                    className="dsc-map__chip"
                    aria-pressed={filters.minCitations === n}
                    onClick={() => set({ minCitations: n })}
                  >
                    {n === 0 ? "Any" : `${n.toLocaleString()}×`}
                  </button>
                ))}
              </div>
              {filters.minCitations > 0 && (
                <p className="dsc-mapfilter__note">Papers with no citation count yet are greyed too.</p>
              )}
            </fieldset>
          )}

          {outside > 0 && (
            <fieldset className="dsc-mapfilter__group">
              <legend>Show</legend>
              {bounds.citers > 0 && (
                <label className="dsc-mapfilter__check">
                  <input type="checkbox" checked={!filters.hideCiters} onChange={(e) => set({ hideCiters: !e.target.checked })} />
                  Papers citing your library
                  <span className="dsc-map__chip-n">{bounds.citers.toLocaleString()}</span>
                </label>
              )}
              {bounds.foundations > 0 && (
                <label className="dsc-mapfilter__check">
                  <input type="checkbox" checked={!filters.hideFoundations} onChange={(e) => set({ hideFoundations: !e.target.checked })} />
                  References your library leans on
                  <span className="dsc-map__chip-n">{bounds.foundations.toLocaleString()}</span>
                </label>
              )}
            </fieldset>
          )}

          <fieldset className="dsc-mapfilter__group">
            <legend>Size shows</legend>
            <div className="dsc-map__seg" role="group" aria-label="What a paper's size shows">
              <button
                type="button" className="dsc-map__seg-btn" aria-pressed={sizeBy === "reach"}
                title="How many of your papers an outside paper cites"
                onClick={() => onSizeBy("reach")}
              >
                Ties to yours
              </button>
              <button
                type="button" className="dsc-map__seg-btn" aria-pressed={sizeBy === "citations"}
                title="How often a paper is itself cited"
                onClick={() => onSizeBy("citations")}
              >
                Citations
              </button>
            </div>
          </fieldset>

          <footer className="dsc-mapfilter__foot">
            <span role="status">
              {matching
                ? `${matching.lit.toLocaleString()} of ${matching.of.toLocaleString()} outside papers match`
                : "Papers that do not match are greyed, not removed."}
            </span>
            {dirty && (
              <button
                type="button"
                className="discover-import-retry"
                onClick={() => { onFilters(noMapFilters); onSizeBy("reach"); }}
              >
                Reset
              </button>
            )}
          </footer>
        </div>
      )}
    </div>
  );
}
