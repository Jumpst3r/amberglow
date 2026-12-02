import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { CSSProperties, ReactNode } from "react";
import { createPortal } from "react-dom";
import { Link } from "react-router-dom";
import { useNotificationsState } from "../hooks/NotificationsContext";
import ErrorBoundary from "./ErrorBoundary";
import {
  SOURCE_LABEL,
  describeNotification,
  groupByDay,
  matchesFilter,
  notificationLink,
  notificationSource,
  relativeTime,
  type InboxFilter,
  type Notification,
  type NotificationGlyph,
} from "../lib/notifications";

/* The notification inbox.
 *
 * This replaces the Social tab. Collaboration activity was never a place you
 * went — it is something you want to be told about while you work, so it is a
 * badge on a bell that opens a panel over the current page instead of a
 * destination of its own.
 *
 * The trigger renders as a sidebar nav item so it collapses to an icon with
 * the rest of the rail; the panel is portalled to <body> so the sidebar's
 * overflow cannot clip it. The phone tab bar opens the same panel by
 * dispatching "notifications:open", the pattern the drawer and Settings
 * already use. */

const svg = (children: ReactNode) => (
  <svg
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="2"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    {children}
  </svg>
);

const DOC = (
  <>
    <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
    <polyline points="14 2 14 8 20 8" />
  </>
);

/** One glyph per kind of entry. Watching's two use the section's own marks
 *  (the eye for a topic, a person for an author), so an entry reads as
 *  Watching's even before its colour does. */
const GLYPHS: Record<NotificationGlyph, ReactNode> = {
  topic: (
    <>
      <path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7-10-7-10-7z" />
      <circle cx="12" cy="12" r="3" />
    </>
  ),
  author: (
    <>
      <path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2" />
      <circle cx="12" cy="7" r="4" />
    </>
  ),
  discovery: (
    <>
      <circle cx="12" cy="12" r="10" />
      <polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" />
    </>
  ),
  highlight: <path d="M12 2l3.09 6.26L22 9.27l-5 4.87 1.18 6.88L12 17.77l-6.18 3.25L7 14.14l-5-4.87 6.91-1.01L12 2" />,
  note: (
    <>
      {DOC}
      <line x1="16" y1="13" x2="8" y2="13" />
      <line x1="16" y1="17" x2="8" y2="17" />
    </>
  ),
  document: (
    <>
      {DOC}
      <line x1="12" y1="18" x2="12" y2="12" />
      <line x1="9" y1="15" x2="15" y2="15" />
    </>
  ),
  documentRemoved: (
    <>
      {DOC}
      <line x1="9" y1="15" x2="15" y2="15" />
    </>
  ),
  member: (
    <>
      <path d="M16 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" />
      <circle cx="8.5" cy="7" r="4" />
      <line x1="20" y1="8" x2="20" y2="14" />
      <line x1="23" y1="11" x2="17" y2="11" />
    </>
  ),
  share: (
    <>
      <circle cx="18" cy="5" r="3" />
      <circle cx="6" cy="12" r="3" />
      <circle cx="18" cy="19" r="3" />
      <line x1="8.59" y1="13.51" x2="15.42" y2="17.49" />
      <line x1="15.41" y1="6.51" x2="8.59" y2="10.49" />
    </>
  ),
  alert: (
    <>
      <path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
      <line x1="12" y1="9" x2="12" y2="13" />
      <line x1="12" y1="17" x2="12.01" y2="17" />
    </>
  ),
  account: (
    <>
      <circle cx="12" cy="12" r="10" />
      <polyline points="8 12 11 15 16 9" />
    </>
  ),
};

const IconBell = () => (
  <svg
    className="sidebar-rail__icon"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="2"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <path d="M18 8a6 6 0 0 0-12 0c0 7-3 9-3 9h18s-3-2-3-9" />
    <path d="M13.73 21a2 2 0 0 1-3.46 0" />
  </svg>
);

/** Where the panel hangs off its trigger. Kept as custom properties rather
 *  than inline left/top so the phone breakpoint can override the geometry
 *  wholesale and turn the panel into a bottom sheet.
 *
 *  The panel grows towards whichever side of the trigger has room: a trigger
 *  in the lower half of the screen (the bell lives at the foot of the rail)
 *  pins the panel's bottom edge to its own, so the panel rises from it however
 *  short the list is. Clamping a top edge against the panel's *tallest*
 *  height instead left a short inbox floating far above the bell. */
interface PanelAnchor {
  left: number;
  /** Set when the panel hangs down from the trigger. */
  top?: number;
  /** Set when the panel rises from the trigger. */
  bottom?: number;
  /** The room on that side, so the panel never runs off the screen. */
  maxHeight: number;
}

/** Breathing room between the panel and the edge of the viewport. */
const VIEWPORT_MARGIN = 16;

function anchorTo(rect: DOMRect): PanelAnchor {
  const vh = window.innerHeight;
  const left = rect.right + 8;
  if (rect.top + rect.height / 2 > vh / 2) {
    const bottom = Math.max(VIEWPORT_MARGIN, vh - rect.bottom);
    return { left, bottom, maxHeight: vh - bottom - VIEWPORT_MARGIN };
  }
  const top = Math.max(VIEWPORT_MARGIN, rect.top);
  return { left, top, maxHeight: vh - top - VIEWPORT_MARGIN };
}

/**
 * The inbox's contents, without any chrome of its own.
 *
 * Two surfaces render it: the desktop panel below, anchored to the rail, and
 * the phone's full-screen inbox, which has no rail to anchor to. Keeping the
 * list here means a change to how an event reads lands on both.
 */
/** Empties the inbox. Shown only while there is something to clear. */
export function ClearNotificationsButton({ className = "" }: { className?: string }) {
  const { items, clearAll } = useNotificationsState();
  if (items.length === 0) return null;
  return (
    <button
      type="button"
      className={`inbox-panel__clear ${className}`.trim()}
      onClick={clearAll}
      title="Clear all notifications"
    >
      Clear all
    </button>
  );
}

const FILTERS: { id: InboxFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "watching", label: "Watching" },
  { id: "discovery", label: "Discovery" },
  { id: "activity", label: "Activity" },
];

function InboxRow({ n, onNavigate }: { n: Notification; onNavigate?: () => void }) {
  const v = describeNotification(n);
  const time = relativeTime(n.created_at);
  return (
    <Link
      to={notificationLink(n)}
      className={`inbox-item inbox-item--${v.source}${n.unread ? " inbox-item--unread" : ""}`}
      onClick={() => onNavigate?.()}
      aria-label={`${n.unread ? "Unread. " : ""}${SOURCE_LABEL[v.source]}${v.context ? `, ${v.context}` : ""}: ${v.headline}${v.detail ? `. ${v.detail}` : ""}. ${time}`}
    >
      <span className="inbox-item__icon">{svg(GLYPHS[v.glyph])}</span>
      <span className="inbox-item__body">
        <span className="inbox-item__eyebrow">
          <span className="inbox-item__source">{SOURCE_LABEL[v.source]}</span>
          {v.context && <span className="inbox-item__context">{v.context}</span>}
          <span className="inbox-item__time">{time}</span>
        </span>
        <span className={`inbox-item__headline${v.isTitle ? " inbox-item__headline--title" : ""}`}>
          {v.headline}
        </span>
        {v.detail && <span className="inbox-item__detail">{v.detail}</span>}
      </span>
      {n.unread && <span className="inbox-item__unread" aria-hidden="true" />}
    </Link>
  );
}

export function NotificationFeed({ onNavigate }: { onNavigate?: () => void }) {
  const { items, loading, error, refresh } = useNotificationsState();
  const [filter, setFilter] = useState<InboxFilter>("all");

  const sources = useMemo(() => items.map((n) => notificationSource(n.action)), [items]);
  // Filters are worth their row only when there is more than one kind of
  // news to tell apart; an inbox of nothing but watch hits needs none.
  const has = (f: InboxFilter) => sources.some((src) => matchesFilter(src, f));
  const kinds = FILTERS.filter((f) => f.id !== "all" && has(f.id));
  const showFilters = kinds.length > 1;
  const active = showFilters && has(filter) ? filter : "all";
  const visible = items.filter((_, i) => matchesFilter(sources[i], active));
  const groups = groupByDay(visible);

  return (
    <>
        {showFilters && (
          <div className="inbox-filters" role="tablist" aria-label="Show notifications from">
            {[FILTERS[0], ...kinds].map((f) => (
              <button
                key={f.id}
                type="button"
                role="tab"
                aria-selected={active === f.id}
                className={`inbox-filter inbox-filter--${f.id}${active === f.id ? " inbox-filter--on" : ""}`}
                onClick={() => setFilter(f.id)}
              >
                {f.label}
              </button>
            ))}
          </div>
        )}

        {loading && items.length === 0 && !error && (
          <div className="inbox-panel__state">
            <span className="spinner" />
          </div>
        )}

        {error && items.length === 0 && (
          <div className="inbox-panel__state">
            <p>Couldn't load notifications.</p>
            <button type="button" className="inbox-panel__retry" onClick={refresh}>
              Try again
            </button>
          </div>
        )}

        {!loading && !error && items.length === 0 && (
          <div className="inbox-panel__state">
            <p>You're all caught up.</p>
            <p className="inbox-panel__state-hint">
              New papers for topics and authors you watch, strong Discovery
              picks, and changes in collections you share all land here.
            </p>
          </div>
        )}

        {groups.map((group) => (
          <section key={group.label} className="inbox-group">
            <h3 className="inbox-group__label">{group.label}</h3>
            <div className="inbox-group__list">
              {group.items.map((n) => (
                <InboxRow key={n.id} n={n} onNavigate={onNavigate} />
              ))}
            </div>
          </section>
        ))}
    </>
  );
}

export default function NotificationInbox({ onOpenChange }: { onOpenChange?: (open: boolean) => void }) {
  const [open, setOpen] = useState(false);
  const [anchor, setAnchor] = useState<PanelAnchor>({ left: 0, top: 0, maxHeight: 460 });
  const { items, unread, refresh, markAllSeen } = useNotificationsState();
  // The badge clears the moment the panel opens, but the entries keep their
  // unread flag until the next fetch — so the header counts those.
  const freshOnScreen = items.filter((n) => n.unread).length;
  const triggerRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);

  // Opening the inbox is what marks it read — that is the moment the user has
  // actually seen what is in it. The entries keep their unread styling until
  // the next fetch, so the panel still shows what was new when it opened.
  const toggle = useCallback(() => {
    if (open) {
      setOpen(false);
      return;
    }
    const rect = triggerRef.current?.getBoundingClientRect();
    if (rect) setAnchor(anchorTo(rect));
    setOpen(true);
    refresh();
    markAllSeen();
  }, [open, refresh, markAllSeen]);

  // The phone tab bar has no room for a panel of its own, so it asks for this
  // one by event rather than the open state being lifted into App.
  useEffect(() => {
    window.addEventListener("notifications:open", toggle);
    return () => window.removeEventListener("notifications:open", toggle);
  }, [toggle]);

  // The sidebar holds itself open while the panel is up: the panel lives in a
  // portal, so a pointer inside it reads as one that has left the rail.
  useEffect(() => {
    onOpenChange?.(open);
  }, [open, onOpenChange]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    const onClick = (e: MouseEvent) => {
      const target = e.target as Node;
      if (panelRef.current?.contains(target) || triggerRef.current?.contains(target)) return;
      setOpen(false);
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("mousedown", onClick);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("mousedown", onClick);
    };
  }, [open]);

  return (
    <>
      {/* The inbox sits on the app's icon rail, so its name lives in the
          tooltip and the unread count in the label a screen reader gets: a
          two-digit badge on a 36px square is unreadable, and the dot already
          says there is something to read. */}
      <button
        ref={triggerRef}
        type="button"
        className={`sidebar-rail__btn${open ? " active" : ""}`}
        onClick={toggle}
        title={unread > 0 ? `Notifications (${unread} unread)` : "Notifications"}
        aria-label={unread > 0 ? `Notifications, ${unread} unread` : "Notifications"}
        aria-haspopup="dialog"
        aria-expanded={open}
      >
        <span className="inbox-trigger__icon">
          <IconBell />
          {unread > 0 && <span className="inbox-dot" aria-hidden="true" />}
        </span>
      </button>

      {open &&
        createPortal(
          <div className="inbox-panel-layer">
            <div
              className="inbox-panel"
              ref={panelRef}
              role="dialog"
              aria-label="Notifications"
              style={{
                "--inbox-left": `${anchor.left}px`,
                "--inbox-top": anchor.top === undefined ? "auto" : `${anchor.top}px`,
                "--inbox-bottom": anchor.bottom === undefined ? "auto" : `${anchor.bottom}px`,
                "--inbox-max-h": `${anchor.maxHeight}px`,
              } as CSSProperties}
            >
              <header className="inbox-panel__header">
                <h2 className="inbox-panel__title">
                  Notifications
                  {freshOnScreen > 0 && <span className="inbox-panel__badge">{freshOnScreen} new</span>}
                </h2>
                <ClearNotificationsButton />
                <button
                  type="button"
                  className="inbox-panel__close"
                  onClick={() => setOpen(false)}
                  aria-label="Close notifications"
                >
                  <svg
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="2"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    aria-hidden="true"
                  >
                    <line x1="18" y1="6" x2="6" y2="18" />
                    <line x1="6" y1="6" x2="18" y2="18" />
                  </svg>
                </button>
              </header>

              <div className="inbox-panel__body">
                <ErrorBoundary label="Inbox" variant="inline">
                  <NotificationFeed onNavigate={() => setOpen(false)} />
                </ErrorBoundary>
              </div>
            </div>
          </div>,
          document.body,
        )}
    </>
  );
}
