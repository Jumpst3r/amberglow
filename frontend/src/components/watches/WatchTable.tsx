import type { CSSProperties, KeyboardEvent, MouseEvent, ReactNode } from "react";
import { shortAuthors } from "../../lib/authors";
import { getCollectionColor } from "../../lib/collectionColors";
import { collectionOwnLabel, compactCount } from "../../lib/discovery";
import { shortVenueLabel } from "../../lib/venueShort";
import { foundAgo, type WatchSort, type WatchlistAuthor, type WatchlistItem, type WatchlistSource, type WatchlistWatch } from "../../lib/watchlist";
import {
  formatDate, statusOf, trackList, type AuthorColumn, type PaperColumn, type TopicColumn,
} from "../../lib/watchColumns";
import { IconMoreHorizontal, IconX } from "../library/icons";
import { IconPerson, IconTopic } from "./watchParts";

/**
 * Watching as tables: the discovery feed's table (and so the library's),
 * asked about standing requests instead of one collection.
 *
 * Heads and rows share one track list, worked out from the table's measured
 * width, so the columns that matter least leave first as the window narrows
 * or a paper's sheet opens beside the list. Every row is one line; what a
 * row is for (open it, narrow to it, act on it) is its click, its chips and
 * its menu, which a right-click or the ⋯ opens.
 */

// ── Heads ──────────────────────────────────────────────────────────

const NUMERIC = new Set(["year", "cited", "papers", "new"]);

interface HeadSpec { label: string; sort?: WatchSort; title?: string }

const PAPER_HEADS: Record<Exclude<PaperColumn, "actions">, HeadSpec> = {
  title: { label: "Title" },
  authors: { label: "Authors" },
  venue: { label: "Venue" },
  year: { label: "Year", sort: "published", title: "Newest publication first" },
  cited: { label: "Cited by", sort: "cited", title: "Most cited first (OpenAlex)" },
  from: { label: "From", title: "The topic or author that found it" },
};

const TOPIC_HEADS: Record<Exclude<TopicColumn, "actions">, HeadSpec> = {
  title: { label: "Topic" },
  collection: { label: "Collection", title: "Where its papers are offered and filed" },
  status: { label: "Status" },
  papers: { label: "Papers" },
  new: { label: "New", title: "Found since your last visit" },
};

const AUTHOR_HEADS: Record<Exclude<AuthorColumn, "actions">, HeadSpec> = {
  title: { label: "Author" },
  affiliation: { label: "Affiliation" },
  papers: { label: "Papers", title: "Their recent papers not yet in your library" },
  new: { label: "New", title: "Found since your last visit" },
};

export function WatchTableHead<C extends string>({ kind, cols, sort, onSort }: {
  kind: "papers" | "topics" | "authors";
  cols: C[];
  sort?: WatchSort;
  onSort?: (s: WatchSort) => void;
}) {
  const heads = (kind === "papers" ? PAPER_HEADS : kind === "topics" ? TOPIC_HEADS : AUTHOR_HEADS) as Record<string, HeadSpec>;
  return (
    <div className="dsc-thead wch-thead" role="group" aria-label={onSort ? "Sort by column" : "Columns"} style={trackList(cols)}>
      {cols.map((col) => {
        if (col === "actions") return <div key={col} className="dsc-th dsc-th--actions" />;
        const head = heads[col];
        const active = !!head.sort && head.sort === sort;
        return (
          <div key={col} className={`dsc-th dsc-th--${col}${NUMERIC.has(col) ? " dsc-th--num" : ""}`}>
            {head.sort && onSort ? (
              <button
                type="button"
                className={`lib-th__btn${active ? " lib-th__btn--active" : ""}`}
                // A second click on the sorted column goes back to the
                // default order: newest finds first.
                onClick={() => onSort(active ? "found" : head.sort!)}
                aria-pressed={active}
                title={head.title ?? `Sort by ${head.label.toLowerCase()}`}
              >
                <span className="lib-th__label">{head.label}</span>
                <svg className="lib-th__arrow" width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <polyline points="6 9 12 15 18 9" />
                </svg>
              </button>
            ) : (
              <span className="lib-th__label" title={head.title}>{head.label}</span>
            )}
          </div>
        );
      })}
    </div>
  );
}

/** A section line across the table: "New since your last visit 4". */
export function WatchTableSection({ label, count, fresh }: { label: string; count: number; fresh?: boolean }) {
  return (
    <div className={`wch-sect${fresh ? " wch-sect--new" : ""}`} role="heading" aria-level={2}>
      {fresh && <span className="wch-sect__dot" aria-hidden="true" />}
      {label}
      <span className="wch-sect__n">{count}</span>
    </div>
  );
}

const empty = <span className="lib-cell__empty" aria-hidden="true">—</span>;

/** The row's quiet tools: its menu, and (for papers) "not interested". */
function RowTools({ label, onMenu, onHide, hideLabel, hideTitle }: {
  label: string;
  onMenu: (e: MouseEvent<HTMLButtonElement>) => void;
  onHide?: () => void;
  hideLabel?: string;
  hideTitle?: string;
}) {
  return (
    <div className="dsc-cell dsc-cell--actions wch-cell--actions">
      <button
        type="button"
        className="dsc-row__hide wch-row__more"
        data-watch-menu-trigger
        title="More actions"
        aria-label={`More actions for ${label}`}
        aria-haspopup="menu"
        onClick={(e) => { e.stopPropagation(); onMenu(e); }}
        onKeyDown={(e) => e.stopPropagation()}
      >
        <IconMoreHorizontal />
      </button>
      {onHide && (
        <button
          type="button"
          className="dsc-row__hide"
          title={hideTitle}
          aria-label={hideLabel}
          onClick={(e) => { e.stopPropagation(); onHide(); }}
          onKeyDown={(e) => e.stopPropagation()}
        >
          <IconX />
        </button>
      )}
    </div>
  );
}

/** Row props every table shares: the open/cursor state and the menu. */
interface RowBase {
  /** The row's key for the cursor: a DOI, or `t:<id>` / `a:<id>`. */
  rowKey: string;
  selected?: boolean;
  focused?: boolean;
  tabbable: boolean;
  onOpen: () => void;
  onFocus: () => void;
  onMenu: (at: { x: number; y: number }) => void;
}

function rowProps({ rowKey, selected, focused, tabbable, onOpen, onFocus, onMenu }: RowBase, label: string, cls: string) {
  return {
    "data-watch-key": rowKey,
    className: `dsc-row ${cls}${selected ? " dsc-row--selected" : ""}${focused ? " dsc-row--focused" : ""}`,
    role: "button",
    tabIndex: tabbable ? 0 : -1,
    "aria-label": label,
    "aria-current": selected ? ("true" as const) : undefined,
    onClick: onOpen,
    onFocus,
    onContextMenu: (e: MouseEvent) => {
      e.preventDefault();
      e.stopPropagation();
      onFocus();
      onMenu({ x: e.clientX, y: e.clientY });
    },
    onKeyDown: (e: KeyboardEvent) => {
      if (e.target !== e.currentTarget) return;
      // The keyboard's right-click: Shift+F10 or the menu key.
      if (e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey)) {
        e.preventDefault();
        const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
        onMenu({ x: r.left + 48, y: r.top + r.height / 2 });
        return;
      }
      if (e.key !== "Enter" && e.key !== " ") return;
      e.preventDefault();
      e.stopPropagation();
      onOpen();
    },
  };
}

const fromButton = (e: MouseEvent<HTMLButtonElement>) => {
  const r = e.currentTarget.getBoundingClientRect();
  return { x: r.right - 220, y: r.bottom + 4 };
};

// ── Papers ─────────────────────────────────────────────────────────

interface VenueTaxonomy {
  id: number;
  subcategory_id: number;
  name: string;
  abbreviation: string;
  venue_type: string;
  sort_order: number;
}

export function PaperRow({
  item, cols, imported, taxonomyVenues, onHide, onSource, ...base
}: RowBase & {
  item: WatchlistItem;
  cols: PaperColumn[];
  imported: boolean;
  taxonomyVenues: VenueTaxonomy[];
  onHide: () => void;
  onSource: (s: WatchlistSource) => void;
}) {
  const title = item.title.trim() || "Untitled paper";
  const untitled = !item.title.trim();
  const has = (c: PaperColumn) => cols.includes(c);
  const published = item.pub_date ? formatDate(item.pub_date) : item.pub_year;

  return (
    <div
      {...rowProps(base, title, `wch-row${imported ? " dsc-row--imported" : ""}`)}
      style={trackList(cols)}
    >
      <div className="dsc-cell dsc-cell--title">
        <span className={`dsc-row__title${untitled ? " dsc-row__title--untitled" : ""}${item.is_new ? " wch-row__title--new" : ""}`} title={`${title}\n${foundAgo(item.first_seen_at)}`}>{title}</span>
        {item.is_new && <span className="dsc-row__new" title="Found since your last visit">New</span>}
        {imported && (
          <span className="dsc-row__queued" title="Import queued; the paper will appear in your library shortly">Queued</span>
        )}
      </div>

      {has("authors") && (
        <div className="dsc-cell dsc-cell--authors">
          {item.authors ? <span className="dsc-row__clip" title={item.authors}>{shortAuthors(item.authors)}</span> : empty}
        </div>
      )}

      {has("venue") && (
        <div className="dsc-cell dsc-cell--venue">
          {item.venue ? <span className="dsc-row__clip" title={item.venue}>{shortVenueLabel(item.venue, taxonomyVenues)}</span> : empty}
        </div>
      )}

      {has("year") && (
        <div className="dsc-cell dsc-cell--year" title={published || undefined}>{item.pub_year || empty}</div>
      )}

      {has("cited") && (
        <div
          className="dsc-cell dsc-cell--cited"
          title={item.cited_by >= 0 ? `Cited by ${item.cited_by.toLocaleString()}` : "Citation count not known yet"}
        >
          {item.cited_by >= 0 ? compactCount(item.cited_by) : empty}
        </div>
      )}

      {has("from") && (
        <div className="dsc-cell wch-cell--from">
          {item.sources.map((s) => (
            <SourceTag key={s.kind === "topic" ? `t${s.watch_id}` : `a${s.author_id}`} source={s} onClick={() => onSource(s)} />
          ))}
        </div>
      )}


      <RowTools
        label={title}
        onMenu={(e) => base.onMenu(fromButton(e))}
        onHide={onHide}
        hideLabel={`Not interested in ${title}`}
        hideTitle="Not interested (x)"
      />
    </div>
  );
}

/** Why a paper is here: the topic (in its collection's colour) or the author. */
function SourceTag({ source: s, onClick }: { source: WatchlistSource; onClick: () => void }) {
  const label = s.kind === "topic" ? s.query ?? "" : s.name ?? "";
  return (
    <button
      type="button"
      className={`wch-src wch-src--${s.kind}`}
      onClick={(e) => { e.stopPropagation(); onClick(); }}
      onKeyDown={(e) => e.stopPropagation()}
      tabIndex={-1}
      title={s.kind === "topic"
        ? `Matches your topic “${label}”${s.collection != null ? ` for ${s.collection || "Unfiled papers"}` : ""}. Show only its papers`
        : `By ${label}, whom you follow. Show only their papers`}
    >
      {s.kind === "topic" ? <IconTopic /> : <IconPerson />}
      <span className="wch-src__text">{label}</span>
    </button>
  );
}

// ── Topics ─────────────────────────────────────────────────────────

export function TopicRow({ watch: w, cols, known, allCollections, ...base }: RowBase & {
  watch: WatchlistWatch;
  cols: TopicColumn[];
  known: ReadonlySet<string> | null;
  allCollections: string[];
}) {
  const has = (c: TopicColumn) => cols.includes(c);
  const status = statusOf(w, known);
  return (
    <div {...rowProps(base, w.query, `wch-row wch-row--topic${w.paused ? " wch-row--paused" : ""}`)} style={trackList(cols)}>
      <div className="dsc-cell dsc-cell--title">
        <span className="wch-row__icon" aria-hidden="true"><IconTopic /></span>
        <span className="dsc-row__title" title={w.query}>{w.query}</span>
        {!has("status") && status && <StatusTag status={status} />}
      </div>
      {has("collection") && (
        <div className="dsc-cell dsc-cell--venue">
          <CollectionLabel name={w.collection} all={allCollections} missing={status?.key === "orphaned"} />
        </div>
      )}
      {has("status") && <div className="dsc-cell wch-cell--status">{status ? <StatusTag status={status} /> : <span className="wch-ok">Active</span>}</div>}
      <div className="dsc-cell dsc-cell--cited wch-cell--figure">{w.paused ? empty : w.matches}</div>
      {has("new") && <div className="dsc-cell dsc-cell--cited wch-cell--new">{!w.paused && w.new > 0 ? w.new : empty}</div>}
      <RowTools label={w.query} onMenu={(e) => base.onMenu(fromButton(e))} />
    </div>
  );
}

function StatusTag({ status }: { status: { key: string; label: string; note: string; warn?: boolean } }) {
  return (
    <span className={`wch-status wch-status--${status.key}${status.warn ? " wch-status--warn" : ""}`} title={status.note}>
      {status.label}
    </span>
  );
}

/** A collection's name behind its own colour, as the sidebar's tree draws it. */
export function CollectionLabel({ name, all, missing }: { name: string | null; all: string[]; missing?: boolean }): ReactNode {
  if (name === null) return empty;
  return (
    <span
      className={`wch-coll${missing ? " wch-coll--missing" : ""}`}
      style={{ "--wch-col": getCollectionColor(name, all).solid } as CSSProperties}
      title={missing ? `${name || "Unfiled papers"} is no longer in your library` : name || "Unfiled papers"}
    >
      <span className="wch-coll__dot" aria-hidden="true" />
      <span className="dsc-row__clip">{name ? collectionOwnLabel(name) : "Unfiled"}</span>
    </span>
  );
}

// ── Authors ────────────────────────────────────────────────────────

export function AuthorRow({ author: a, cols, ...base }: RowBase & { author: WatchlistAuthor; cols: AuthorColumn[] }) {
  const has = (c: AuthorColumn) => cols.includes(c);
  return (
    <div {...rowProps(base, a.name, "wch-row wch-row--author")} style={trackList(cols)}>
      <div className="dsc-cell dsc-cell--title">
        <span className="wch-row__icon" aria-hidden="true"><IconPerson /></span>
        <span className="dsc-row__title" title={a.name}>{a.name}</span>
      </div>
      {has("affiliation") && (
        <div className="dsc-cell dsc-cell--authors">
          {a.affiliation ? <span className="dsc-row__clip" title={a.affiliation}>{a.affiliation}</span> : empty}
        </div>
      )}
      <div className="dsc-cell dsc-cell--cited wch-cell--figure">{a.works}</div>
      {has("new") && <div className="dsc-cell dsc-cell--cited wch-cell--new">{a.new > 0 ? a.new : empty}</div>}
      <RowTools label={a.name} onMenu={(e) => base.onMenu(fromButton(e))} />
    </div>
  );
}

// ── Loading ────────────────────────────────────────────────────────

export function WatchTableSkeleton({ cols, count = 10 }: { cols: readonly string[]; count?: number }) {
  const widths = ["76%", "91%", "64%", "83%", "58%"];
  return (
    <div aria-busy="true" aria-label="Loading">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className="dsc-row dsc-row--skeleton" style={trackList(cols)} aria-hidden="true">
          {cols.map((c) => (
            <div key={c} className={`dsc-cell dsc-cell--${c}`}>
              {c !== "actions" && (
                <span
                  className="skeleton-line"
                  style={{ width: c === "title" ? widths[i % widths.length] : NUMERIC.has(c) ? "1.75rem" : "70%", marginLeft: NUMERIC.has(c) ? "auto" : undefined }}
                />
              )}
            </div>
          ))}
        </div>
      ))}
    </div>
  );
}
