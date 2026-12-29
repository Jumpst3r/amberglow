import { useEffect, useRef } from "react";
import { createPortal } from "react-dom";
import { useIsPhone } from "../../hooks/useMediaQuery";
import { useSwipeDismiss } from "../../hooks/useSwipeDismiss";
import { pickShelfLabel, type LibraryPick } from "../../lib/libraryPicks";

interface PickMenuActions {
  onOpen: (pick: LibraryPick) => void;
  onAdd: (pick: LibraryPick) => void;
  onDismiss: (pick: LibraryPick) => void;
  onOpenInDiscover: (pick: LibraryPick) => void;
  onExclude: (collection: string) => void;
  onHideStrip: () => void;
}

interface Props extends PickMenuActions {
  /** Absent for the section header's menu, which is about the strip as a whole. */
  pick?: LibraryPick;
  /** The collection the reader has open; absent on "All papers". */
  shelf?: string;
  position: { x: number; y: number };
  onClose: () => void;
}

/**
 * The menu behind a pick's row (right-click, its ⋯, a long press) and behind
 * the section header's ⋯. Same shell and behaviour as the paper's own menu —
 * a box at the pointer on a desktop, a sheet on a phone — so a pick answers
 * the same gestures a paper does.
 */
export default function PickContextMenu({ pick, shelf, position, onClose, onOpen, onAdd, onDismiss, onOpenInDiscover, onExclude, onHideStrip }: Props) {
  const ref = useRef<HTMLDivElement | null>(null);
  const isPhone = useIsPhone();
  const sheetRef = useSwipeDismiss<HTMLDivElement>({ onDismiss: onClose, enabled: isPhone });

  useEffect(() => {
    let live = false;
    const arm = requestAnimationFrame(() => { live = true; });
    const onDown = (e: MouseEvent) => {
      if (!live || ref.current?.contains(e.target as Node)) return;
      // The ⋯ that opens this menu toggles it on click; closing here on the
      // press would let that click reopen it.
      if (e.target instanceof Element && e.target.closest("[data-pick-menu-trigger]")) return;
      onClose();
    };
    const onScroll = (e: Event) => {
      if (ref.current && e.target instanceof Node && ref.current.contains(e.target)) return;
      onClose();
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") { e.stopPropagation(); onClose(); } };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("scroll", onScroll, true);
    document.addEventListener("keydown", onKey, true);
    return () => {
      cancelAnimationFrame(arm);
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("scroll", onScroll, true);
      document.removeEventListener("keydown", onKey, true);
    };
  }, [onClose]);

  useEffect(() => {
    if (isPhone || !ref.current) return;
    const el = ref.current;
    const rect = el.getBoundingClientRect();
    let { x, y } = position;
    if (rect.right > window.innerWidth) x = window.innerWidth - rect.width - 8;
    if (rect.bottom > window.innerHeight) y = window.innerHeight - rect.height - 8;
    if (x !== position.x || y !== position.y) {
      el.style.left = `${x}px`;
      el.style.top = `${y}px`;
    }
    el.querySelector<HTMLElement>("[role=menuitem]")?.focus({ preventScroll: true });
  }, [position, isPhone]);

  const run = (fn: () => void) => () => { onClose(); fn(); };
  const title = pick ? (pick.title?.trim() || "Untitled paper") : "Picks for you";

  // The collection a "do not show" is about: the open one, or on "All papers"
  // the one this pick is for. Unfiled papers are in no collection.
  const excludable = shelf || pick?.collection;

  return createPortal(
    <>
      {isPhone && <div className="ctx-menu__backdrop" onClick={onClose} aria-hidden="true" />}
      <div
        ref={(node) => { ref.current = node; sheetRef.current = node; }}
        className={`lib-tab-menu lib-tab-menu--portal paper-context-menu ctree-menu lib-pick-menu${isPhone ? " ctree-menu--sheet" : ""}`}
        role="menu"
        aria-label={pick ? `Actions for ${title}` : "Discover picks"}
        style={isPhone ? undefined : { top: position.y, left: position.x }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="ctree-menu__title" title={title}>{title}</div>
        {pick && (
          <>
            <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={run(() => onOpen(pick))}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z" /><circle cx="12" cy="12" r="3" /></svg>
              View details
            </button>
            <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={run(() => onAdd(pick))}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="12" y1="5" x2="12" y2="19" /><line x1="5" y1="12" x2="19" y2="12" /></svg>
              Add to {pickShelfLabel(pick.collection)}
            </button>
            <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={run(() => onOpenInDiscover(pick))}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10" /><polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" /></svg>
              Open in Discover
            </button>
            <div className="paper-context-menu__sep" />
            <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={run(() => onDismiss(pick))}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" /></svg>
              Not interested
            </button>
          </>
        )}
        {excludable && (
          <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={run(() => onExclude(excludable))}>
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10" /><line x1="4.93" y1="4.93" x2="19.07" y2="19.07" /></svg>
            {shelf ? "Do not show discovery picks for this collection" : `Do not show discovery picks for ${pickShelfLabel(excludable)}`}
          </button>
        )}
        <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={run(onHideStrip)}>
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M17.94 17.94A10.07 10.07 0 0 1 12 20c-7 0-11-8-11-8a18.45 18.45 0 0 1 5.06-5.94" /><path d="M9.9 4.24A9.12 9.12 0 0 1 12 4c7 0 11 8 11 8a18.5 18.5 0 0 1-2.16 3.19" /><line x1="1" y1="1" x2="23" y2="23" /></svg>
          Hide picks in library
        </button>
      </div>
    </>,
    document.body,
  );
}
