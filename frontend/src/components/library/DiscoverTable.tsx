import { shortAuthors } from "../../lib/authors";
import { getOpenAccessLabel } from "../../lib/openAccess";
import { shortVenueLabel } from "../../lib/venueShort";
import { LANE_LABELS, LANE_TAGS, compactCount, itemLane, laneTieText, similarityMeter, type DiscoveryItem, type DiscoverySort } from "../../lib/discovery";
import { RESIZABLE_DISCOVER_COLUMNS, discoverTrackList, type DiscoverColumn } from "../../lib/discoverColumns";
import type { ColumnWidths } from "../../lib/columnWidths";
import { ColumnResizeHandle } from "./ColumnResizeHandle";
import { QUEUED_HINT } from "../../lib/discoveredImport";

/**
 * The desktop discovery feed as a table, matching the library's list: one
 * line per paper, sortable heads, plus a "Ties" column (how many of the
 * collection's papers each is tied to).
 *
 * The assistant's reason is a "Pick" marker's tooltip beside the title, and
 * the first thing in the detail pane the row opens.
 */

/** "Hide this": the eye struck through, as the picks' menu draws it. */
function IconEyeOff() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M17.94 17.94A10.07 10.07 0 0 1 12 20c-7 0-11-8-11-8a18.45 18.45 0 0 1 5.06-5.94" />
      <path d="M9.9 4.24A9.12 9.12 0 0 1 12 4c7 0 11 8 11 8a18.5 18.5 0 0 1-2.16 3.19" />
      <line x1="1" y1="1" x2="23" y2="23" />
    </svg>
  );
}

// ── Column heads ───────────────────────────────────────────────────

const HEADS: Record<Exclude<DiscoverColumn, "actions">, { label: string; sort?: DiscoverySort; title?: string }> = {
  rank: { label: "#", sort: "relevance", title: "Best match first: the ranking this feed arrives in" },
  title: { label: "Title", sort: "title" },
  authors: { label: "Authors" },
  venue: { label: "Venue" },
  year: { label: "Year", sort: "year" },
  cited: { label: "Cited by", sort: "cited", title: "How many works cite this paper (OpenAlex)" },
  match: { label: "Match", sort: "similar", title: "Match: how close the paper is to this collection's subject, judged from its abstract. Click to sort by it" },
  overlap: { label: "Ties", sort: "overlap", title: "Ties: how many papers in this collection it is tied to (it cites them, is cited by them, shares references with them, or is related). Click to sort by it" },
};

export function DiscoverTableHead({ cols, widths, sortMode, onSort, onResize }: {
  cols: DiscoverColumn[];
  widths?: ColumnWidths;
  sortMode: DiscoverySort;
  onSort: (mode: DiscoverySort) => void;
  /** Present when the columns can be dragged to a width of the reader's own. */
  onResize?: (col: DiscoverColumn, px: number | null) => void;
}) {
  return (
    <div className="dsc-thead" role="group" aria-label="Sort by column" style={discoverTrackList(cols, widths)}>
      {cols.map((col) => {
        if (col === "actions") return <div key={col} className="dsc-th dsc-th--actions" />;
        const head = HEADS[col];
        const active = head.sort === sortMode;
        return (
          <div key={col} className={`dsc-th dsc-th--${col}${onResize && RESIZABLE_DISCOVER_COLUMNS.has(col) ? " dsc-th--resizable" : ""}`}>
            {onResize && RESIZABLE_DISCOVER_COLUMNS.has(col) && (
              <ColumnResizeHandle label={head.label} onResize={(px) => onResize(col, px)} />
            )}
            {head.sort ? (
              <button
                type="button"
                className={`lib-th__btn${active ? " lib-th__btn--active" : ""}`}
                // A second click on the sorted column goes back to the order
                // the feed arrived in, which has a column of its own to light.
                onClick={() => onSort(active ? "relevance" : head.sort!)}
                aria-pressed={active}
                title={head.title ?? `Sort by ${head.label.toLowerCase()}`}
              >
                <span className="lib-th__label">{head.label}</span>
                <svg className="lib-th__arrow" width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <polyline points="6 9 12 15 18 9" />
                </svg>
              </button>
            ) : (
              <span className="lib-th__label">{head.label}</span>
            )}
          </div>
        );
      })}
    </div>
  );
}

// ── Row ────────────────────────────────────────────────────────────

interface VenueTaxonomy {
  id: number;
  subcategory_id: number;
  name: string;
  abbreviation: string;
  venue_type: string;
  sort_order: number;
}

export function DiscoverTableRow({
  item, cols, widths, rank, imported, selected, focused, tabbable, taxonomyVenues, onSelect, onFocus, onHide, onPoint,
  showPick = true,
}: {
  item: DiscoveryItem;
  /** Mark the assistant's picks. Off when every row is one (the feed showing
   *  its top picks only), where the mark would say nothing. */
  showPick?: boolean;
  cols: DiscoverColumn[];
  /** Widths the reader dragged the heads to; shared with the head row. */
  widths?: ColumnWidths;
  /** Where the ranking put this paper, whatever order the list is in now. */
  rank: number;
  imported: boolean;
  selected: boolean;
  /** The keyboard cursor is standing here. */
  focused: boolean;
  /** This row is the list's single tab stop. */
  tabbable: boolean;
  taxonomyVenues: VenueTaxonomy[];
  onSelect: () => void;
  onFocus: () => void;
  onHide: () => void;
  /** The pointer entered (true) or left this row, to light its paper on the
   *  feed's map; absent where no map is drawn. */
  onPoint?: (over: boolean) => void;
}) {
  const title = item.title?.trim() || "Untitled paper";
  const untitled = !item.title?.trim();
  const reason = item.reason?.trim();
  const oaLabel = getOpenAccessLabel(item.doi);
  const has = (c: DiscoverColumn) => cols.includes(c);

  return (
    <div
      className={`dsc-row${selected ? " dsc-row--selected" : ""}${focused ? " dsc-row--focused" : ""}${imported ? " dsc-row--imported" : ""}`}
      style={discoverTrackList(cols, widths)}
      data-discover-doi={item.doi}
      role="button"
      // One tab stop for the whole list, as the library's has; arrows and j/k
      // move within it from there.
      tabIndex={tabbable ? 0 : -1}
      aria-label={title}
      aria-current={selected ? "true" : undefined}
      onClick={onSelect}
      onFocus={onFocus}
      onMouseEnter={onPoint ? () => onPoint(true) : undefined}
      onMouseLeave={onPoint ? () => onPoint(false) : undefined}
      onKeyDown={(e) => {
        // Only when the row itself has focus: the hide button inside it owns
        // its own keys, and a space pressed on that button must press it.
        if (e.target !== e.currentTarget) return;
        if (e.key !== "Enter" && e.key !== " ") return;
        e.preventDefault();
        e.stopPropagation();
        onSelect();
      }}
    >
      <div className="dsc-cell dsc-cell--rank" aria-hidden="true">{rank}</div>

      <div className="dsc-cell dsc-cell--title">
        <span
          className={`dsc-row__title${untitled ? " dsc-row__title--untitled" : ""}`}
          // Without the mark, its tooltip (the reason) moves to the title.
          title={reason && !showPick ? `${title}\n\nWhy it's a pick: ${reason}` : title}
        >
          {title}
        </span>
        {reason && showPick && (
          <span className="dsc-row__pick" title={`The assistant's pick: ${reason}`}>
            Pick
          </span>
        )}
        {LANE_TAGS[itemLane(item)] && (
          <span className="dsc-row__lane" title={LANE_LABELS[itemLane(item)]}>{LANE_TAGS[itemLane(item)]}</span>
        )}
        {item.is_new && (
          <span className="dsc-row__new" title="Arrived since your last visit">New</span>
        )}
        {oaLabel && <span className={`discover-oa-badge discover-oa-badge--${oaLabel.toLowerCase()}`}>{oaLabel}</span>}
        {imported && (
          <span className="dsc-row__queued" title={QUEUED_HINT}>Queued</span>
        )}
      </div>

      {has("authors") && (
        <div className="dsc-cell dsc-cell--authors">
          {item.authors
            ? <span className="dsc-row__clip" title={item.authors}>{shortAuthors(item.authors)}</span>
            : <span className="lib-cell__empty" aria-hidden="true">—</span>}
        </div>
      )}

      {has("venue") && (
        <div className="dsc-cell dsc-cell--venue">
          {item.venue
            ? <span className="dsc-row__clip" title={item.venue}>{shortVenueLabel(item.venue, taxonomyVenues)}</span>
            : <span className="lib-cell__empty" aria-hidden="true">—</span>}
        </div>
      )}

      {has("year") && (
        <div
          className="dsc-cell dsc-cell--year"
          title={item.issue_year ? `Out already; its journal dates it to the ${item.issue_year} issue` : undefined}
        >
          {item.pub_year || <span className="lib-cell__empty" aria-hidden="true">—</span>}
        </div>
      )}

      {has("cited") && (
        <div
          className="dsc-cell dsc-cell--cited"
          title={item.cited_by >= 0
            ? `Cited by ${item.cited_by.toLocaleString()} work${item.cited_by === 1 ? "" : "s"}${item.citations_per_year > 0 ? ` (about ${item.citations_per_year.toLocaleString()} a year)` : ""}`
            : "Citation count not looked up yet"}
        >
          {item.cited_by >= 0 ? compactCount(item.cited_by) : <span className="lib-cell__empty" aria-hidden="true">—</span>}
        </div>
      )}

      {has("match") && (
        <div className="dsc-cell dsc-cell--match" title={similarityMeter(item)?.label ?? "Not measured yet: no abstract known"}>
          {similarityMeter(item)
            ? (
              <span className="dsc-match" aria-label={`${Math.round((similarityMeter(item)?.value ?? 0) * 100)}% subject match`}>
                <span className="dsc-match__fill" style={{ width: `${Math.max(6, (similarityMeter(item)?.value ?? 0) * 100)}%` }} />
              </span>
            )
            : <span className="lib-cell__empty" aria-hidden="true">—</span>}
        </div>
      )}

      <div
        className="dsc-cell dsc-cell--overlap"
        title={laneTieText(item)}
      >
        {item.overlap > 0 ? item.overlap : <span className="lib-cell__empty" aria-hidden="true">—</span>}
      </div>

      <div className="dsc-cell dsc-cell--actions">
        {/* Hidden until hover/focus, but always holding its space. */}
        <button
          type="button"
          className="dsc-row__hide"
          title="Not relevant: hide it from this collection (x)"
          aria-label={`Not relevant: hide ${title} from this collection`}
          aria-keyshortcuts="x"
          onClick={(e) => { e.stopPropagation(); onHide(); }}
          onKeyDown={(e) => e.stopPropagation()}
        >
          {/* Not an ×: on the open row an × reads as "close this". */}
          <IconEyeOff />
        </button>
      </div>
    </div>
  );
}

// ── Loading ────────────────────────────────────────────────────────

/** Rows of the table's own geometry, so the papers replace them in place. */
export function DiscoverTableSkeleton({ cols, colWidths, count = 12 }: { cols: DiscoverColumn[]; colWidths?: ColumnWidths; count?: number }) {
  const widths = ["76%", "91%", "64%", "83%", "58%"];
  return (
    <div aria-busy="true" aria-label="Loading recommendations">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className="dsc-row dsc-row--skeleton" style={discoverTrackList(cols, colWidths)} aria-hidden="true">
          {cols.map((c) => (
            <div key={c} className={`dsc-cell dsc-cell--${c}`}>
              {c !== "actions" && (
                <span
                  className="skeleton-line"
                  style={{ width: c === "title" ? widths[i % widths.length] : c === "rank" ? "0.75rem" : c === "year" || c === "overlap" || c === "cited" ? "1.75rem" : "70%" }}
                />
              )}
            </div>
          ))}
        </div>
      ))}
    </div>
  );
}

