import React, { useEffect, useRef } from "react";
import AuthorLinks from "./AuthorLinks";
import { shortAuthors, splitAuthors } from "../../lib/authors";
import { shortVenueLabel } from "../../lib/venueShort";
import { LANE_LABELS, LANE_TAGS, itemLane } from "../../lib/discovery";
import { pickKey, pickNavId, pickShelfLabel, type LibraryPick } from "../../lib/libraryPicks";
import { LIBRARY_COLUMNS, type ColumnId } from "../../lib/libraryColumns";
import type { AcademicVenue } from "../../types/library";
import { usePickSlots, type PickSlot } from "../../hooks/usePickSlots";

/** What the list tells the strip about how it is laid out. */
export interface PinnedContext {
  isTable: boolean;
  isPhone: boolean;
  /** Rows are swipeable (phone, stacked rows, not selecting). */
  swipeEnabled: boolean;
  shows: (id: ColumnId) => boolean;
  density: "comfortable" | "compact";
  /** The row that holds the keyboard cursor, as a nav id. */
  cursorId: string | null;
  /** Close an open swipe tray after running its action. */
  closeSwipe: () => void;
  /** A click that is the tail end of a swipe must not open the pick. */
  isSuppressingClick: () => boolean;
}

interface Props {
  ctx: PinnedContext;
  picks: LibraryPick[];
  /** DOI → the shelf it was queued for. */
  queued: Map<string, string>;
  /** The pick open in the pane, as a nav id. */
  selectedId: string | null;
  collapsed: boolean;
  onToggleCollapsed: () => void;
  onOpen: (pick: LibraryPick) => void;
  onAdd: (pick: LibraryPick) => void;
  onDismiss: (pick: LibraryPick) => void;
  /** Row menu (pick) or the header's menu (no pick). */
  onMenu: (at: { x: number; y: number }, pick?: LibraryPick) => void;
  onSeeAll: () => void;
  /** The strip was on screen: these picks count a day shown. */
  onSeen: (picks: LibraryPick[]) => void;
  onOpenAuthor?: (name: string, doi?: string) => void;
  taxonomyVenues?: AcademicVenue[];
  /** Picks for one collection rather than all of them: the shelf chip says
   *  nothing a scoped strip does not already. */
  scoped: boolean;
  /** The picks are still on their way: hold this many placeholder rows. */
  loadingCount?: number;
  /** Which shelf's picks these are: a new shelf's are drawn without motion. */
  shelfKey?: string;
}

/** Discover's compass, so the strip names where its rows come from. */
function PickMark({ size = 13 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" className="lib-pick-mark">
      <circle cx="12" cy="12" r="10" />
      <polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" />
    </svg>
  );
}

function IconPlus() {
  return <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="12" y1="5" x2="12" y2="19" /><line x1="5" y1="12" x2="19" y2="12" /></svg>;
}

function IconDismiss() {
  return <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" /></svg>;
}

const menuAt = (e: React.MouseEvent<HTMLElement>) => {
  const r = e.currentTarget.getBoundingClientRect();
  return { x: r.left, y: r.bottom + 4 };
};

/**
 * Discovery's top picks, pinned above the reader's own papers.
 *
 * The rows are library rows: the same grid, the same columns, the same
 * gestures (click opens the pane, the keyboard cursor walks into them, a
 * right-click or ⋯ opens their menu, a phone swipes them). What marks them as
 * discovery's is a light teal (a faint wash and Discover's mark) and the two
 * things a pick can do that a paper cannot: be added, or be turned down.
 */
export default function LibraryPicksSection({
  ctx, picks, queued, selectedId, collapsed, onToggleCollapsed, onOpen, onAdd, onDismiss, onMenu,
  onSeeAll, onSeen, onOpenAuthor, taxonomyVenues, scoped, loadingCount = 0, shelfKey = "",
}: Props) {
  const sectionRef = useRef<HTMLDivElement | null>(null);
  const slots = usePickSlots(picks, shelfKey);
  const picksRef = useRef(picks);
  picksRef.current = picks;
  const onSeenRef = useRef(onSeen);
  onSeenRef.current = onSeen;

  // A pick counts as shown only when the rows were actually on screen — a
  // library opened and scrolled past at once has not shown them to anyone.
  const shownKey = collapsed ? "" : picks.map(pickKey).join(",");
  useEffect(() => {
    const el = sectionRef.current;
    if (!el || !shownKey) return;
    if (typeof IntersectionObserver === "undefined") { onSeenRef.current(picksRef.current); return; }
    let timer: number | null = null;
    const io = new IntersectionObserver(([entry]) => {
      if (entry.isIntersecting && timer === null) {
        // Half a second in view: a glance, not a scroll-through.
        timer = window.setTimeout(() => { onSeenRef.current(picksRef.current); io.disconnect(); }, 500);
      } else if (!entry.isIntersecting && timer !== null) {
        window.clearTimeout(timer);
        timer = null;
      }
    }, { threshold: 0.5 });
    io.observe(el);
    return () => { io.disconnect(); if (timer !== null) window.clearTimeout(timer); };
  }, [shownKey]);

  const loading = picks.length === 0 && slots.length === 0 && loadingCount > 0;
  if (slots.length === 0 && !loading) return null;
  const { isTable, isPhone, shows, cursorId } = ctx;

  const header = (
    <div className="lib-section-header lib-picks__header">
      <button
        type="button"
        className="lib-picks__toggle"
        onClick={onToggleCollapsed}
        aria-expanded={!collapsed}
        title={collapsed ? "Show picks" : "Collapse picks"}
      >
        <PickMark />
        <span className="lib-section-header__title">Picks for you</span>
        <span className="lib-section-header__count">{loading ? "from Discover" : `${picks.length} from Discover`}</span>
        <svg className="lib-picks__chevron" width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
      </button>
      <button type="button" className="lib-section-header__viewall lib-picks__seeall" onClick={(e) => { e.stopPropagation(); onSeeAll(); }}>
        See all in Discover
      </button>
      <button
        type="button"
        className="lib-picks__menu-btn"
        title="Discovery picks options"
        aria-label="Discovery picks options"
        aria-haspopup="menu"
        data-pick-menu-trigger
        onClick={(e) => { e.stopPropagation(); onMenu(menuAt(e)); }}
      >
        <svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="5" cy="12" r="1.6" /><circle cx="12" cy="12" r="1.6" /><circle cx="19" cy="12" r="1.6" /></svg>
      </button>
    </div>
  );

  // The library's own loading rows, in the picks' wash: the strip holds its
  // place so the papers below do not jump when it lands.
  function renderSkeleton(i: number) {
    return (
      <div key={`pick-skeleton-${i}`} className={`lib-card lib-card--skeleton lib-pick lib-pick--skeleton${isPhone && !isTable ? " lib-card--phone" : ""}`} aria-hidden="true">
        {isTable ? (
          <>
            <div className="lib-cell lib-cell--title">
              <span className={`skeleton-line skeleton-line--table-title skeleton-line--table-title-${i % 3}`} />
            </div>
            {LIBRARY_COLUMNS.filter((column) => shows(column.id)).map((column) => (
              <div key={column.id} className={`lib-cell lib-cell--${column.id}`}>
                <span className={`skeleton-line skeleton-line--table-${column.id}`} />
              </div>
            ))}
            <div className="lib-cell lib-cell--actions" />
          </>
        ) : (
          <div className="lib-card__body">
            <span className="skeleton-line skeleton-line--title" />
            <span className="skeleton-line skeleton-line--authors" />
          </div>
        )}
      </div>
    );
  }

  function renderPick({ pick, motion }: PickSlot) {
    const id = pickNavId(pick.doi);
    const leaving = motion === "leave";
    const motionClass = motion === "stay" ? "" : ` lib-pick--${motion}`;
    const isQueued = queued.has(pickKey(pick));
    const isSelected = selectedId === id;
    const isFocused = !isSelected && cursorId === id;
    const title = pick.title?.trim() || "Untitled paper";
    const shelf = pickShelfLabel(pick.collection);
    const lane = itemLane(pick);
    const tip = title;
    const authorsList = pick.authors ? splitAuthors(pick.authors) : [];

    const addBtn = !isQueued && (
      <button
        type="button"
        className="lib-pick__add"
        title={`Add to ${shelf}`}
        aria-label={`Add “${title}” to ${shelf}`}
        onClick={(e) => { e.stopPropagation(); onAdd(pick); }}
      >
        <IconPlus />
      </button>
    );
    const dismissBtn = !isQueued && (
      <button
        type="button"
        className="lib-pick__dismiss"
        title="Not interested"
        aria-label={`Not interested in “${title}”`}
        onClick={(e) => { e.stopPropagation(); onDismiss(pick); }}
      >
        <IconDismiss />
      </button>
    );
    const queuedBadge = isQueued && (
      <span className="lib-pick__queued" title={`Importing into ${queued.get(pickKey(pick)) || shelf}`}>
        <span className="spinner" aria-hidden="true" />Adding
      </span>
    );
    const shelfChip = (
      <span className="lib-pick__shelf" title={pick.collection ? `Picked for ${pick.collection}` : "Picked for your unfiled papers"}>
        {/* "for Unfiled" read as a collection called Unfiled; it is the
            papers that are on no shelf yet. */}
        {pick.collection ? <>for {shelf}</> : "for unfiled papers"}
      </span>
    );

    const row = (
      <div
        key={id}
        data-pick-id={leaving ? undefined : id}
        data-doc-id={leaving ? undefined : id}
        className={`lib-card lib-pick${isSelected ? " lib-card--selected" : ""}${isFocused ? " lib-card--focused" : ""}${isQueued ? " lib-pick--queued" : ""}${isPhone && !isTable ? " lib-card--phone" : ""}${ctx.swipeEnabled && !isQueued ? "" : motionClass}`}
        tabIndex={leaving ? -1 : cursorId === id ? 0 : -1}
        aria-hidden={leaving || undefined}
        inert={leaving || undefined}
        role="button"
        aria-label={`Discovery pick: ${title}`}
        onClick={(e) => {
          if (ctx.isSuppressingClick()) { e.preventDefault(); e.stopPropagation(); return; }
          onOpen(pick);
        }}
        onContextMenu={(e) => { e.preventDefault(); onMenu({ x: e.clientX, y: e.clientY }, pick); }}
        onKeyDown={(e) => {
          if (e.target !== e.currentTarget) return;
          if (e.key !== "Enter" && e.key !== " ") return;
          e.preventDefault();
          e.stopPropagation();
          onOpen(pick);
        }}
      >
        {isTable ? (
          <>
            <div className="lib-cell lib-cell--title">
              <span className="lib-card__title lib-pick__title" title={tip}>{title}</span>
              {queuedBadge}
              {pick.is_new && !isQueued && <span className="lib-card__needs-details lib-card__needs-details--quiet lib-pick__new" title="Discovery found it since your last visit">New</span>}
            </div>
            {shows("authors") && (
              <div className="lib-cell lib-cell--authors">
                {pick.authors
                  ? (
                    <span className="lib-card__authors" title={authorsList.join(", ")}>
                      <AuthorLinks authors={pick.authors} doi={pick.doi} max={authorsList.length === 2 ? 2 : 1} onAuthorClick={onOpenAuthor} familyOnly />
                    </span>
                  )
                  : <span className="lib-cell__empty" aria-hidden="true">—</span>}
              </div>
            )}
            {shows("venue") && (
              <div className="lib-cell lib-cell--venue">
                {pick.venue
                  ? <span className="lib-card__venue" title={pick.venue}>{shortVenueLabel(pick.venue, taxonomyVenues)}</span>
                  : <span className="lib-cell__empty" aria-hidden="true">—</span>}
              </div>
            )}
            {shows("year") && (
              <div className="lib-cell lib-cell--year">
                {pick.pub_year ? <span className="lib-card__year">{pick.pub_year}</span> : <span className="lib-cell__empty" aria-hidden="true">—</span>}
              </div>
            )}
            {shows("cites") && (
              <div className="lib-cell lib-cell--cites">
                {pick.cited_by > 0
                  ? <span className="lib-card__cites" title={`Cited by ${pick.cited_by.toLocaleString()} works (OpenAlex)`}>{pick.cited_by.toLocaleString()}</span>
                  : <span className="lib-cell__empty" aria-hidden="true">—</span>}
              </div>
            )}
            {shows("tags") && (
              <div className="lib-cell lib-cell--tags">
                {/* A pick has no tags of the reader's yet; what it has is the
                    way discovery found it. */}
                <span className="lib-card__tags">
                  <span className="lib-card__tag lib-pick__lane" title={LANE_LABELS[lane]}>{LANE_TAGS[lane]}</span>
                </span>
              </div>
            )}
            {shows("collection") && (
              <div className="lib-cell lib-cell--collection">
                {scoped ? <span className="lib-cell__empty" aria-hidden="true">—</span> : shelfChip}
              </div>
            )}
            {shows("added") && (
              <div className="lib-cell lib-cell--added">
                <span className="lib-pick__notadded" title="Not in your library yet">Suggested</span>
              </div>
            )}
            <div className="lib-cell lib-cell--actions">
              {addBtn}
              {dismissBtn}
            </div>
          </>
        ) : (
          <>
            <div className="lib-card__body">
              <div className={isPhone ? "lib-card__head" : undefined}>
                <div className="lib-card__title lib-pick__title" title={tip}>
                  {title}
                  {queuedBadge}
                </div>
              </div>
              {(pick.authors || pick.venue || pick.pub_year) && (
                <div className="lib-card__meta lib-card__byline">
                  <span className="lib-card__facts">
                    {pick.authors && <span className="lib-card__authors" title={pick.authors}>{shortAuthors(pick.authors)}</span>}
                    {pick.authors && (pick.venue || pick.pub_year) && <span className="lib-card__meta-dot" aria-hidden="true">·</span>}
                    {pick.venue && <span className="lib-card__venue">{shortVenueLabel(pick.venue, taxonomyVenues)}</span>}
                    {pick.venue && pick.pub_year && <span className="lib-card__meta-dot" aria-hidden="true">·</span>}
                    {pick.pub_year && <span className="lib-card__year">{pick.pub_year}</span>}
                  </span>
                </div>
              )}
              {!scoped && <div className="lib-card__chips">{shelfChip}</div>}
            </div>
            {!isPhone && (
              <div className="lib-card__rail">
                <div className="lib-card__rail-top">
                  {addBtn}
                  {dismissBtn}
                </div>
              </div>
            )}
          </>
        )}
      </div>
    );

    if (!ctx.swipeEnabled || isQueued) return row;

    // The phone's row gestures, mirrored from the paper rows: pull right to
    // add it (a full swipe commits, as flagging a paper does), pull left to
    // turn it down. Both trays are real buttons for anyone who reaches them.
    return (
      <div key={id} className={`lib-card-swipe-shell lib-pick-swipe${motionClass}`} data-swipe-row-id={leaving ? undefined : id} data-swipe-leading="true" aria-hidden={leaving || undefined} inert={leaving || undefined}>
        <div className="lib-card-swipe-track">
          <div className="lib-card-swipe-actions lib-card-swipe-actions--leading lib-pick-swipe__add" aria-hidden="true">
            <button
              type="button"
              tabIndex={-1}
              className="lib-card-swipe-hit"
              aria-label={`Add to ${shelf}`}
              onClick={() => { ctx.closeSwipe(); onAdd(pick); }}
            />
            <span className="lib-card-swipe-action" aria-hidden="true">
              <IconPlus />
              <span>Add</span>
            </span>
          </div>
          {row}
          <div className="lib-card-swipe-actions lib-card-swipe-actions--trailing lib-pick-swipe__dismiss" aria-hidden="true">
            <button
              type="button"
              tabIndex={-1}
              className="lib-card-swipe-hit"
              aria-label="Not interested"
              onClick={() => { ctx.closeSwipe(); onDismiss(pick); }}
            />
            <span className="lib-card-swipe-action" aria-hidden="true">
              <IconDismiss />
              <span>Not for me</span>
            </span>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div ref={sectionRef} className={`lib-section lib-picks${collapsed ? " lib-picks--collapsed" : ""}`} role="group" aria-label="Picks for you, from Discover" aria-busy={loading || undefined}>
      {header}
      {!collapsed && (loading
        ? Array.from({ length: loadingCount }, (_, i) => renderSkeleton(i))
        : slots.map(renderPick))}
    </div>
  );
}
