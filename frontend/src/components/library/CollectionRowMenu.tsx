import { isSingleUser } from "../../lib/currentUser";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useLocation, useNavigate } from "react-router-dom";
import { useLibraryScope } from "../../hooks/LibraryScopeContext";
import { setCollectionFolder } from "../../lib/sharing";
import { useIsPhone } from "../../hooks/useMediaQuery";
import {
  ancestorPaths, buildCollectionTree, canMoveCollection, collectionLabel, type CollectionNode,
} from "../../lib/collectionTree";
import { useCollectionOps } from "./useCollectionOps";
import ExportMenu from "./ExportMenu";
import {
  IconArchive, IconFolder, IconFolderTree, IconMoreHorizontal, IconOrganize, IconPencil, IconPlus, IconShare,
  IconTrash,
} from "./icons";

/** Where the menu opens from: a point in the viewport, and which of its corners
 *  that point is. A "⋯" opens the menu under the button ("below"); a right-click
 *  opens it at the pointer ("point"), which is the same maths with a zero-height
 *  trigger. Either way the menu measures itself once it is up and moves to fit
 *  — the guess a caller makes before the menu exists is never better than the
 *  box's own size. */
export interface MenuAnchor {
  top: number;
  left: number;
  /** The trigger's height, so a menu that has to flip clears the trigger rather
   *  than landing on top of it. 0 for a pointer. */
  triggerHeight?: number;
}

/** The anchor for a menu opened from a button. */
// eslint-disable-next-line react-refresh/only-export-components
export function anchorFor(el: HTMLElement): MenuAnchor {
  const r = el.getBoundingClientRect();
  return { top: r.bottom + 6, left: r.left, triggerHeight: r.height + 12 };
}

/** The anchor for a menu opened by right-clicking a row. */
// eslint-disable-next-line react-refresh/only-export-components
export function anchorAtPointer(e: { clientX: number; clientY: number }): MenuAnchor {
  return { top: e.clientY, left: e.clientX, triggerHeight: 0 };
}

/** The gap kept between the menu and the edge of the window. */
const EDGE = 8;

interface Props {
  /** The collection the menu acts on. */
  node: CollectionNode;
  anchor: MenuAnchor;
  onClose: () => void;
  /** Hand rename and "new inside" back to the host: both are composed inline,
   *  in the row or the breadcrumb the reader clicked, not in this menu. */
  onRename: () => void;
  onNewInside: () => void;
  onShare: () => void;
  /** Said out loud by the host once a move or a delete lands, so the outcome is
   *  announced in one place rather than by whichever control did it. */
  onDone: (message: string) => void;
  /** Opens straight on the delete confirmation — how the Delete key on a row
   *  gets to the same question the menu asks. */
  openOnDelete?: boolean;
  /** Where the keyboard goes when the menu closes. Without it, dismissing a
   *  menu drops focus on <body> and the next Tab starts from the top of the
   *  page rather than from the row that was being worked on. */
  onReturnFocus?: () => void;
}

/**
 * Everything you can do to one collection, as a menu: share it, rename it, make
 * one inside it, move it somewhere else, export its bibliography, delete it.
 *
 * Shared by the tree in the sidebar and the breadcrumb above the list, so a
 * collection offers the same things wherever it is shown, and reachable three
 * ways: the row's "⋯", a right-click anywhere on the row, and Shift+F10 (or the
 * Menu key) from the keyboard.
 *
 * On a phone it is a bottom sheet instead — the same items, sized for a thumb,
 * behind a backdrop that dismisses it. That is a mode of this component rather
 * than a media query over the desktop menu: the desktop menu is positioned with
 * inline coordinates measured from its trigger, and a stylesheet cannot reach
 * past those to lay the same box out as a sheet.
 */
export default function CollectionRowMenu({
  node, anchor, onClose, onRename, onNewInside, onShare, onDone,
  openOnDelete = false, onReturnFocus,
}: Props) {
  const {
    collections, collectionDetails, collectionFolders, documents, refreshCollections,
    setScope, requestOrganize,
  } = useLibraryScope();
  const navigate = useNavigate();
  const location = useLocation();
  const ops = useCollectionOps();
  const isPhone = useIsPhone();
  const [movingOpen, setMovingOpen] = useState(false);
  const [folderOpen, setFolderOpen] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [confirmingDelete, setConfirmingDelete] = useState(openOnDelete);
  const [busy, setBusy] = useState(false);
  const ref = useRef<HTMLDivElement | null>(null);
  const [placed, setPlaced] = useState(false);
  const [pos, setPos] = useState<{ top: number; left: number }>({ top: anchor.top, left: anchor.left });

  /** Closes, and puts the keyboard back where it came from. */
  const dismiss = useCallback(() => {
    onReturnFocus?.();
    onClose();
  }, [onClose, onReturnFocus]);

  // ── Placing ───────────────────────────────────────────────────
  // Measured rather than guessed. A menu whose "Move into…" list has thirty
  // collections in it is taller than a short window, and a height assumed
  // before the box exists is wrong by exactly that much: the old guess of
  // 260px put the bottom of a long menu below the fold with no way to reach it.
  useLayoutEffect(() => {
    if (isPhone) { setPlaced(true); return; }
    const el = ref.current;
    if (!el) return;
    const place = () => {
      const box = el.getBoundingClientRect();
      const left = Math.max(EDGE, Math.min(anchor.left, window.innerWidth - box.width - EDGE));
      const spaceBelow = window.innerHeight - anchor.top - EDGE;
      // Flip above the trigger only when that genuinely has more room — on a
      // short window both sides are cramped and the menu scrolls instead.
      const above = anchor.top - (anchor.triggerHeight ?? 0) - EDGE;
      const flip = box.height > spaceBelow && above > spaceBelow;
      const top = flip
        ? Math.max(EDGE, anchor.top - (anchor.triggerHeight ?? 0) - box.height)
        : Math.max(EDGE, Math.min(anchor.top, window.innerHeight - box.height - EDGE));
      setPos({ top, left });
      setPlaced(true);
    };
    place();
    // The submenu and the delete confirmation change the menu's height while it
    // is open, so it is re-placed whenever its content changes.
  }, [isPhone, anchor.top, anchor.left, anchor.triggerHeight, movingOpen, confirmingDelete, error]);

  // ── Dismissing ────────────────────────────────────────────────
  useEffect(() => {
    const onDown = (e: MouseEvent) => {
      if (!(e.target as HTMLElement).closest("[data-collection-menu]")) dismiss();
    };
    // A scroll under the menu takes the row it belongs to away from it, so the
    // menu goes too — but scrolling *inside* the menu, which a long "Move
    // into…" list needs, is not that.
    const onScroll = (e: Event) => {
      const el = ref.current;
      if (el && e.target instanceof Node && el.contains(e.target)) return;
      dismiss();
    };
    // Listening starts on the next frame, not this one. Opening the menu moves
    // the keyboard to the row it belongs to, and focusing a row that is partly
    // out of the rail scrolls it into view — which, listened for immediately,
    // is a scroll that closes the menu in the same gesture that opened it.
    // (Right-clicking a row near the bottom of the rail did exactly that: the
    // menu never appeared.)
    let live = false;
    const arm = requestAnimationFrame(() => { live = true; });
    const guard = (fn: (e: Event) => void) => (e: Event) => { if (live) fn(e); };
    const onDownGuarded = guard(onDown as (e: Event) => void);
    const onScrollGuarded = guard(onScroll);
    const onResizeGuarded = guard(() => dismiss());
    document.addEventListener("mousedown", onDownGuarded);
    document.addEventListener("scroll", onScrollGuarded, true);
    window.addEventListener("resize", onResizeGuarded);
    return () => {
      cancelAnimationFrame(arm);
      document.removeEventListener("mousedown", onDownGuarded);
      document.removeEventListener("scroll", onScrollGuarded, true);
      window.removeEventListener("resize", onResizeGuarded);
    };
  }, [dismiss]);

  // ── Keys ──────────────────────────────────────────────────────
  /** The menu's items, in the order the arrow keys walk them. Re-read from the
   *  DOM on each keystroke: the submenu and the confirmation add and remove
   *  items while the menu is open. */
  const items = useCallback((): HTMLElement[] => {
    const el = ref.current;
    if (!el) return [];
    return [...el.querySelectorAll<HTMLElement>("button:not(:disabled), [role='menuitem']:not([disabled])")];
  }, []);

  const onKeyDown = (e: React.KeyboardEvent) => {
    const list = items();
    const at = list.indexOf(document.activeElement as HTMLElement);
    const focus = (i: number) => {
      e.preventDefault();
      list[(i + list.length) % list.length]?.focus();
    };
    switch (e.key) {
      case "Escape": e.stopPropagation(); e.preventDefault(); dismiss(); return;
      case "ArrowDown": focus(at + 1); return;
      case "ArrowUp": focus(at - 1); return;
      case "Home": focus(0); return;
      case "End": focus(list.length - 1); return;
      case "Tab":
        // A menu is a modal little thing: tabbing out of it leaves it open over
        // a page the keyboard has moved on from.
        e.preventDefault();
        focus(at + (e.shiftKey ? -1 : 1));
        return;
      default:
    }
  };

  // Opens with the first item under the keyboard, so a menu opened with
  // Shift+F10 can be driven without reaching for the mouse.
  useEffect(() => {
    const first = items()[0];
    first?.focus();
    // Deliberately once, on open: re-focusing on every content change would
    // pull the keyboard out of the submenu the reader just opened.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const targets = useMemo(() => {
    const tree = buildCollectionTree(collections, documents, collectionDetails);
    return tree.filter((t) => canMoveCollection(node.path, t.path));
  }, [collections, documents, collectionDetails, node.path]);

  const canGoTopLevel = canMoveCollection(node.path, null);
  const sharedWith = node.detail?.member_count ?? 0;
  const archivedByParent = node.archived && ancestorPaths(node.path).some((path) =>
    collectionDetails.find((detail) => detail.name === path)?.archived,
  );

  const runMove = async (targetPath: string) => {
    setBusy(true);
    const problem = await ops.move(node.path, targetPath);
    setBusy(false);
    if (problem) { setError(problem); return; }
    onDone(targetPath
      ? `Moved “${node.label}” into ${collectionLabel(targetPath)}.`
      : `Moved “${node.label}” to the top level.`);
    dismiss();
  };

  const runDelete = async () => {
    setBusy(true);
    const problem = await ops.remove(node.path);
    setBusy(false);
    if (problem) { setError(problem); return; }
    onDone(`Deleted “${node.label}”.`);
    dismiss();
  };

  const runArchive = async () => {
    setBusy(true);
    const problem = await ops.archive(node.path, !node.archived);
    setBusy(false);
    if (problem) { setError(problem); return; }
    onDone(node.archived ? `Restored “${node.label}”.` : `Archived “${node.label}” and its nested collections.`);
    dismiss();
  };

  const runFolder = async (folderId: string) => {
    setBusy(true);
    const result = await setCollectionFolder(node.detail?.id ?? node.path, folderId || null);
    setBusy(false);
    if (!result.ok) { setError(result.error); return; }
    refreshCollections();
    dismiss();
  };

  const menu = (
    <div
      ref={ref}
      className={`lib-tab-menu lib-tab-menu--portal ctree-menu${isPhone ? " ctree-menu--sheet" : ""}`}
      role="menu"
      aria-label={`Actions for ${node.label}`}
      data-collection-menu
      onKeyDown={onKeyDown}
      style={isPhone ? undefined : {
        position: "fixed",
        top: pos.top,
        left: pos.left,
        // Placed before it is painted: a menu that appears at the anchor and
        // then jumps to where it fits reads as a glitch.
        visibility: placed ? "visible" : "hidden",
      }}
    >
      <span className="ctree-menu__title" role="presentation" title={node.path}>{node.label}</span>

      {/* Nobody to share with on a single-user install. */}
      {node.detail && !isSingleUser() && (
        <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={onShare}>
          <IconShare /> Share{sharedWith > 0 ? ` · ${sharedWith}` : ""}
        </button>
      )}
      <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={onRename}>
        <IconPencil /> Rename
        <kbd className="ctree-menu__kbd">F2</kbd>
      </button>
      {/* Structure is decided here, looking at the tree, more often than it is
          decided in the toolbar above the list. The organizer itself belongs
          to the library page, so this opens that collection and asks for it. */}
      {node.detail && (
        <button
          type="button" role="menuitem" className="lib-tab-menu__item"
          onClick={() => {
            setScope(node.path);
            requestOrganize(node.path);
            if (location.pathname !== "/library") navigate("/library");
            dismiss();
          }}
        >
          <IconOrganize /> Split into sub-collections…
        </button>
      )}
      {node.detail && (
        <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={onNewInside}>
          <IconPlus /> New collection inside
        </button>
      )}

      {node.detail && (movingOpen ? (
        <div className="lib-tab-menu__submenu">
          <span className="lib-tab-menu__submenu-label">Move “{node.label}” into…</span>
          {canGoTopLevel && (
            <button
              type="button" role="menuitem" className="lib-tab-menu__item"
              disabled={busy} onClick={() => void runMove("")}
            >
              Top level
            </button>
          )}
          {targets.map((target) => (
            <button
              key={target.path}
              type="button" role="menuitem" className="lib-tab-menu__item"
              style={{ paddingLeft: `${12 + target.depth * 10}px` }}
              disabled={busy}
              title={target.path}
              onClick={() => void runMove(target.path)}
            >
              {target.label}
            </button>
          ))}
          {!canGoTopLevel && targets.length === 0 && (
            <span className="lib-tab-menu__error">Nowhere else to put it yet.</span>
          )}
        </div>
      ) : (
        <button
          type="button" role="menuitem" className="lib-tab-menu__item"
          onClick={() => { setError(null); setMovingOpen(true); }}
        >
          <IconFolderTree /> Move into…
          <span className="ctree-menu__hint">or drag it</span>
        </button>
      ))}

      {node.detail && (folderOpen ? (
        <div className="lib-tab-menu__submenu">
          <span className="lib-tab-menu__submenu-label">Put in folder</span>
          <button type="button" role="menuitem" className="lib-tab-menu__item" disabled={busy} onClick={() => void runFolder("")}>No folder</button>
          {collectionFolders.map((folder) => (
            <button key={folder.id} type="button" role="menuitem" className="lib-tab-menu__item" disabled={busy} onClick={() => void runFolder(folder.id)}>{folder.name}</button>
          ))}
          {collectionFolders.length === 0 && <span className="lib-tab-menu__error">Create a folder from the Collections heading first.</span>}
        </div>
      ) : (
        <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={() => { setError(null); setFolderOpen(true); }}>
          <IconFolder /> Put in folder…
        </button>
      ))}

      {node.detail && (
        <button
          type="button" role="menuitem" className="lib-tab-menu__item"
          disabled={busy || archivedByParent} onClick={() => void runArchive()}
        >
          <IconArchive />
          {archivedByParent ? "Archived with parent" : (node.archived ? "Unarchive" : "Archive")}
          {!archivedByParent && <span className="ctree-menu__hint">{node.archived ? "show it again" : "hide from chat and discovery"}</span>}
        </button>
      )}

      <ExportMenu
        baseUrl={`/api/user/collections/${encodeURIComponent(node.detail?.id ?? node.path)}/bib`}
        label="Export"
        onExported={dismiss}
        feedScope={node.detail?.id}
      />

      {confirmingDelete ? (
        <div className="lib-tab-menu__confirm">
          <span className="lib-tab-menu__confirm-msg">
            Delete “{node.label}”
            {node.ownCount > 0 && ` and its ${node.ownCount} paper${node.ownCount !== 1 ? "s" : ""}`}?
            {node.ownCount > 0 && " The papers go to the trash, and can be restored from there."}
            {node.hasChildren && " The collections inside it are kept, and move up a level."}
            {sharedWith > 0 && ` ${sharedWith} ${sharedWith === 1 ? "person" : "people"} will lose access.`}
          </span>
          <div className="lib-tab-menu__confirm-row">
            <button type="button" className="lib-tab-menu__confirm-yes" disabled={busy} onClick={() => void runDelete()}>
              Delete
            </button>
            <button type="button" className="lib-tab-menu__confirm-cancel" onClick={() => setConfirmingDelete(false)}>
              Cancel
            </button>
          </div>
        </div>
      ) : (
        <button
          type="button" role="menuitem"
          className="lib-tab-menu__item lib-tab-menu__item--danger"
          onClick={() => { setError(null); setConfirmingDelete(true); }}
        >
          <IconTrash /> Delete
          <kbd className="ctree-menu__kbd">Del</kbd>
        </button>
      )}

      {error && <span className="lib-tab-menu__error" role="alert">{error}</span>}
    </div>
  );

  return createPortal(
    isPhone ? (
      <>
        <div className="ctree-menu__backdrop" onClick={dismiss} aria-hidden="true" />
        {menu}
      </>
    ) : menu,
    document.body,
  );
}

/** The "⋯" that opens the menu above. Its own component so the tree row and the
 *  breadcrumb open the menu the same way, from the same glyph. */
export function CollectionMenuButton({
  label, open, onOpen, tabIndex = -1,
}: {
  label: string;
  open: boolean;
  onOpen: (anchor: MenuAnchor) => void;
  tabIndex?: number;
}) {
  return (
    <button
      type="button"
      className="ctree__more"
      aria-haspopup="menu"
      aria-expanded={open}
      aria-label={`Actions for ${label}`}
      title={`Actions for ${label}`}
      tabIndex={tabIndex}
      data-collection-menu
      onClick={(e) => { e.stopPropagation(); e.preventDefault(); onOpen(anchorFor(e.currentTarget)); }}
    >
      <IconMoreHorizontal />
    </button>
  );
}
