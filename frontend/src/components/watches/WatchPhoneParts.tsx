import type { CSSProperties, KeyboardEvent, MouseEvent, ReactNode } from "react";
import { shortAuthors } from "../../lib/authors";
import { getCollectionColor } from "../../lib/collectionColors";
import { collectionOwnLabel } from "../../lib/discovery";
import { statusOf } from "../../lib/watchColumns";
import type { WatchView, WatchlistAuthor, WatchlistItem, WatchlistSource, WatchlistWatch } from "../../lib/watchlist";
import { IconMoreHorizontal, IconPlus, IconX } from "../library/icons";
import { IconPerson, IconTopic } from "./watchParts";

/**
 * Watching, in the shape a phone holds it.
 *
 * The desktop page is a table: one-line rows under column heads, the
 * columns that do not fit leaving as the window narrows. At 390px that left
 * a title cut off after twenty characters and nothing else, so the phone
 * gets discovery's cards instead — the two lists answer the same question
 * ("what new papers are there for me?") and should read the same way:
 * title over two lines, who and where, why it is here.
 *
 * Swipes, the menu and the open paper are the page's; these are only the
 * pieces, so the page keeps one copy of every handler.
 */

// ── The three views ────────────────────────────────────────────────

export function WatchViewTabs({ view, counts, onChange }: {
  view: WatchView;
  /** What each tab says beside its name: papers waiting, topics, authors. */
  counts: Record<WatchView, { total: number; fresh: number }>;
  onChange: (view: WatchView) => void;
}) {
  const tabs: { id: WatchView; label: string }[] = [
    { id: "new", label: "Papers" },
    { id: "topics", label: "Topics" },
    { id: "authors", label: "Authors" },
  ];
  return (
    <div className="wch-ptabs" role="tablist" aria-label="Show">
      {tabs.map((t) => {
        const on = t.id === view;
        const c = counts[t.id];
        return (
          <button
            key={t.id}
            type="button"
            role="tab"
            aria-selected={on}
            className={`wch-ptabs__tab${on ? " wch-ptabs__tab--on" : ""}`}
            onClick={() => { if (!on) onChange(t.id); }}
          >
            <span className="wch-ptabs__label">{t.label}</span>
            {c.fresh > 0 ? (
              <span className="wch-ptabs__fresh" aria-label={`${c.fresh} new`}>{c.fresh}</span>
            ) : c.total > 0 ? (
              <span className="wch-ptabs__count">{c.total}</span>
            ) : null}
          </button>
        );
      })}
    </div>
  );
}

// ── Where the papers come from ─────────────────────────────────────

export interface SourceChip {
  /** `t:<id>` for a topic, `a:<id>` for an author. */
  id: string;
  label: string;
  kind: "topic" | "author";
  /** Found since the previous visit. */
  fresh: number;
  /** A topic's collection colour. */
  color?: string;
  paused?: boolean;
}

/**
 * Every topic and author as a chip in one sideways-scrolling row, so
 * narrowing to one of them is a tap rather than a menu — the job the
 * sidebar's list does on a desktop, which a phone does not have.
 */
export function SourceChips({ chips, selected, onPick, onAdd }: {
  chips: SourceChip[];
  selected: string | null;
  onPick: (id: string | null) => void;
  onAdd: () => void;
}) {
  return (
    <div className="wch-chips" role="group" aria-label="From" data-sheet-nodrag>
      <button
        type="button"
        className={`wch-chip${selected === null ? " wch-chip--on" : ""}`}
        aria-pressed={selected === null}
        onClick={() => onPick(null)}
      >
        All
      </button>
      {chips.map((c) => {
        const on = selected === c.id;
        return (
          <button
            key={c.id}
            type="button"
            className={`wch-chip wch-chip--${c.kind}${on ? " wch-chip--on" : ""}${c.paused ? " wch-chip--paused" : ""}`}
            aria-pressed={on}
            onClick={() => onPick(on ? null : c.id)}
            style={c.color ? ({ "--wch-col": c.color } as CSSProperties) : undefined}
            title={c.label}
          >
            <span className="wch-chip__icon" aria-hidden="true">{c.kind === "topic" ? <IconTopic /> : <IconPerson />}</span>
            <span className="wch-chip__label">{c.label}</span>
            {c.fresh > 0 && <span className="wch-chip__fresh" aria-label={`${c.fresh} new`}>{c.fresh}</span>}
          </button>
        );
      })}
      <button type="button" className="wch-chip wch-chip--add" onClick={onAdd} aria-label="Watch a topic or follow an author">
        <IconPlus />
      </button>
    </div>
  );
}

// ── A paper ────────────────────────────────────────────────────────

/** Tap opens, Enter/Space too; a long press (or a right-click) is the menu. */
function cardHandlers(onOpen: () => void, onMenu: (at: { x: number; y: number }) => void) {
  return {
    role: "button" as const,
    tabIndex: 0,
    onClick: onOpen,
    onContextMenu: (e: MouseEvent) => {
      e.preventDefault();
      onMenu({ x: e.clientX, y: e.clientY });
    },
    onKeyDown: (e: KeyboardEvent) => {
      if (e.target !== e.currentTarget) return;
      if (e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey)) {
        e.preventDefault();
        const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
        onMenu({ x: r.left + 48, y: r.top + r.height / 2 });
        return;
      }
      if (e.key !== "Enter" && e.key !== " ") return;
      e.preventDefault();
      onOpen();
    },
  };
}

export function WatchCard({ item, imported, adding = false, selected, narrowedTo, onOpen, onHide, onMenu, onSource, longPress }: {
  item: WatchlistItem;
  imported: boolean;
  /** Its import is being asked for right now (a swipe, or the menu). */
  adding?: boolean;
  selected: boolean;
  /** The source the list is already narrowed to: its chip would say nothing. */
  narrowedTo: string | null;
  onOpen: () => void;
  onHide: () => void;
  onMenu: (at: { x: number; y: number }) => void;
  onSource: (s: WatchlistSource) => void;
  longPress?: Record<string, unknown>;
}) {
  const title = item.title.trim() || "Untitled paper";
  const byline = [item.authors ? shortAuthors(item.authors) : "", [item.venue, item.pub_year].filter(Boolean).join(" ")]
    .filter(Boolean)
    .join(" · ");
  const sources = item.sources.filter((s) => (s.kind === "topic" ? `t:${s.watch_id}` : `a:${s.author_id}`) !== narrowedTo);

  return (
    <article
      className={`dsc-card wch-card${selected ? " dsc-card--selected" : ""}${imported ? " dsc-card--imported" : ""}${item.is_new ? " wch-card--new" : ""}`}
      data-watch-key={item.doi}
      aria-label={title}
      aria-current={selected ? "true" : undefined}
      {...cardHandlers(onOpen, onMenu)}
      {...longPress}
    >
      <div className="dsc-card__body">
        <h3 className={`dsc-card__title${item.title.trim() ? "" : " dsc-card__title--untitled"}`}>
          {item.is_new && <span className="wch-card__dot" aria-label="New" />}
          {title}
        </h3>
        {byline && <p className="dsc-card__byline">{byline}</p>}
        {(sources.length > 0 || imported || adding) && (
          <p className="dsc-card__tags">
            {sources.map((s) => (
              <button
                key={s.kind === "topic" ? `t${s.watch_id}` : `a${s.author_id}`}
                type="button"
                className={`wch-src wch-src--${s.kind}`}
                onClick={(e) => { e.stopPropagation(); onSource(s); }}
                onKeyDown={(e) => e.stopPropagation()}
                aria-label={s.kind === "topic" ? `Only papers for “${s.query}”` : `Only papers by ${s.name}`}
              >
                {s.kind === "topic" ? <IconTopic /> : <IconPerson />}
                <span className="wch-src__text">{s.kind === "topic" ? s.query : s.name}</span>
              </button>
            ))}
            {imported && <span className="dsc-row__queued">Queued</span>}
            {adding && !imported && <span className="dsc-row__queued dsc-card__adding">Adding…</span>}
          </p>
        )}
      </div>
      <button
        type="button"
        className="dsc-card__hide"
        aria-label={`Not interested in ${title}`}
        onClick={(e) => { e.stopPropagation(); onHide(); }}
        onKeyDown={(e) => e.stopPropagation()}
      >
        <IconX />
      </button>
    </article>
  );
}

// ── A topic or an author ───────────────────────────────────────────

function ListRow({ rowKey, icon, title, meta, status, fresh, dim, onOpen, onMenu, longPress, style }: {
  rowKey: string;
  icon: ReactNode;
  title: string;
  meta: ReactNode;
  status?: ReactNode;
  fresh: number;
  dim?: boolean;
  onOpen: () => void;
  onMenu: (at: { x: number; y: number }) => void;
  longPress?: Record<string, unknown>;
  style?: CSSProperties;
}) {
  return (
    <div
      className={`wch-lrow${dim ? " wch-lrow--dim" : ""}`}
      data-watch-key={rowKey}
      aria-label={title}
      style={style}
      {...cardHandlers(onOpen, onMenu)}
      {...longPress}
    >
      <span className="wch-lrow__icon" aria-hidden="true">{icon}</span>
      <span className="wch-lrow__text">
        <span className="wch-lrow__title">{title}</span>
        <span className="wch-lrow__meta">{meta}{status}</span>
      </span>
      {fresh > 0 && <span className="wch-lrow__fresh" aria-label={`${fresh} new`}>{fresh}</span>}
      <button
        type="button"
        className="wch-lrow__more"
        data-watch-menu-trigger
        aria-haspopup="menu"
        aria-label={`More actions for ${title}`}
        onClick={(e) => {
          e.stopPropagation();
          const r = e.currentTarget.getBoundingClientRect();
          onMenu({ x: r.left, y: r.bottom + 4 });
        }}
        onKeyDown={(e) => e.stopPropagation()}
      >
        <IconMoreHorizontal />
      </button>
    </div>
  );
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

export function TopicListRow({ watch: w, known, allCollections, onOpen, onMenu, longPress }: {
  watch: WatchlistWatch;
  known: ReadonlySet<string> | null;
  allCollections: string[];
  onOpen: () => void;
  onMenu: (at: { x: number; y: number }) => void;
  longPress?: Record<string, unknown>;
}) {
  const status = statusOf(w, known);
  const shelf = w.collection ? collectionOwnLabel(w.collection) : "Unfiled papers";
  return (
    <ListRow
      rowKey={`t:${w.id}`}
      icon={<IconTopic />}
      title={w.query}
      dim={w.paused}
      style={{ "--wch-col": getCollectionColor(w.collection, allCollections).solid } as CSSProperties}
      meta={(
        <>
          <span className="wch-lrow__coll"><span className="wch-coll__dot" aria-hidden="true" />{shelf}</span>
          {!w.paused && <span>{plural(w.matches, "paper", "papers")}</span>}
        </>
      )}
      status={status ? <span className={`wch-status wch-status--${status.key}${status.warn ? " wch-status--warn" : ""}`}>{status.label}</span> : null}
      fresh={w.paused ? 0 : w.new}
      onOpen={onOpen}
      onMenu={onMenu}
      longPress={longPress}
    />
  );
}

export function AuthorListRow({ author: a, onOpen, onMenu, longPress }: {
  author: WatchlistAuthor;
  onOpen: () => void;
  onMenu: (at: { x: number; y: number }) => void;
  longPress?: Record<string, unknown>;
}) {
  return (
    <ListRow
      rowKey={`a:${a.author_id}`}
      icon={<IconPerson />}
      title={a.name}
      meta={(
        <>
          {a.affiliation && <span className="wch-lrow__aff">{a.affiliation}</span>}
          <span>{plural(a.works, "paper", "papers")}</span>
        </>
      )}
      fresh={a.new}
      onOpen={onOpen}
      onMenu={onMenu}
      longPress={longPress}
    />
  );
}
