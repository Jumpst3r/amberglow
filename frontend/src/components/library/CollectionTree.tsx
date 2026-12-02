import {
  useCallback, useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { useLocation, useNavigate } from "react-router-dom";
import { useLibraryScope } from "../../hooks/LibraryScopeContext";
import {
  COLLECTION_DRAG_TYPE, SCOPE_ALL, SCOPE_ARCHIVE, SCOPE_READ_LATER, SCOPE_TRASH, SCOPE_UNCATEGORIZED,
} from "../../lib/libraryScope";
import {
  buildCollectionTree, canMoveCollection, collectionLabel, collectionMatches,
  filterCollectionNodes, isInCollection, parentCollectionPath,
  visibleCollectionNodes, type CollectionNode,
} from "../../lib/collectionTree";
import { getCollectionColor } from "../../lib/collectionColors";
import { setReadLater } from "../../lib/readLater";
import {
  flattenSharedCollections, leaveSharedCollection, type CollectionFolder, type SharedCollection,
} from "../../lib/sharing";
import { createCollectionFolder, deleteCollectionFolder, renameCollectionFolder, setCollectionFolder, sharedDocumentTotal } from "../../lib/sharing";
import { useCollectionOps } from "./useCollectionOps";
import CollectionRowMenu, {
  CollectionMenuButton, anchorAtPointer, type MenuAnchor,
} from "./CollectionRowMenu";
import ShareCollectionDialog from "./ShareCollectionDialog";
import {
  IconArchive, IconCheck, IconFolder, IconLeave, IconLock, IconPencil, IconPlus, IconSearch, IconReadLater, IconTrash, IconX } from "./icons";

/**
 * The library's collections, as a tree in the app's sidebar.
 *
 * This used to be a strip of pills in the library's toolbar, which made nesting
 * something you read sideways: a child sat after its parent on the same scrolling
 * line, stepped in by a few pixels, and a library with twenty collections put
 * most of them off-screen. A rail is the shape the data already had — one row per
 * collection, children under their parent, folded up when you are not using them
 * — and it costs the list no vertical space at all.
 *
 * Everything a collection can do is here: fold, open, rename in place, make one
 * inside it, drag it somewhere else, export it, share it, delete it. Every one of
 * those is reachable three ways — the row's "⋯", a right-click on the row, and
 * the keyboard (arrows to walk, F2 to rename, Delete to remove, Shift+F10 for the
 * menu) — because a command that only exists under a glyph that only appears on
 * hover does not exist on a touch screen or under a keyboard.
 *
 * Papers come the other way: a row dragged out of the list drops onto a
 * collection and is filed into it, onto "Read later" and is queued, or onto
 * "Unfiled" and is taken out of its collection — one undo for the whole drop.
 *
 * The shelves above the collections — the whole library, the two queues, the
 * trash — are permanent. They used to come and go with their own counts, which
 * meant the way back to a paper you had just deleted or just queued disappeared
 * at exactly the moment it became empty, and the rail's rows moved under the
 * pointer whenever a count crossed zero.
 *
 * Two mount points share one instance of the state (in LibraryScopeContext): the
 * sidebar on a desktop, and the phone's sort-and-filter sheet, where a rail has
 * nowhere to live. Neither is a copy — they fold and select as one.
 */

interface Props {
  /** "sidebar" is the rail; "sheet" is the phone filter sheet, where the same
   *  rows are sized for a thumb. */
  variant?: "sidebar" | "sheet";
  /** Called once a row has been picked, so a drawer or a sheet can close behind
   *  the reader instead of leaving them to find the way out. */
  onPick?: () => void;
}

/** A shelf that is not a collection: the whole library, the two queues, and the
 *  papers filed nowhere. They sit in the same tree because they answer the same
 *  question — which papers am I looking at. */
interface Shelf {
  key: string;
  label: string;
  count: number;
  icon: ReactNode;
  title: string;
  /** What dropping the papers being dragged here would do, if anything. */
  drop?: "unfile" | "queue";
  /** The word for what the drop would do, shown on the row mid-drag. */
  dropHint?: string;
}

type Row =
  | { kind: "shelf"; key: string; shelf: Shelf }
  | { kind: "folder"; key: string; folder: CollectionFolder }
  | { kind: "collection"; key: string; node: CollectionNode; folderId?: string }
  | { kind: "shared"; key: string; shared: SharedCollection; depth: number };

/** How long a collection has to be hovered, mid-drag, before it unfolds so you
 *  can drop inside it. Long enough not to fire while passing over on the way
 *  somewhere else. */
const SPRING_OPEN_MS = 550;

/** How long an outcome stays on screen — long enough to read it and to take the
 *  undo, short enough not to become furniture. */
const STATUS_MS = 8000;

/** How many collections it takes before the rail offers to filter them. Below
 *  this the whole tree is on screen and a search box is one more thing to read
 *  past. */
const FILTER_FROM = 8;

/** A stack of papers — deliberately not the book that marks the "Library" link
 *  in the rail above. Two rows with the same glyph, one under the other, read as
 *  the same row drawn twice. */
function IconLibraryAll() {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M8 3h9a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z" />
      <path d="M16 21H6a2 2 0 0 1-2-2V7" />
    </svg>
  );
}

function IconInbox() {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="22 12 16 12 14 15 10 15 8 12 2 12" />
      <path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z" />
    </svg>
  );
}

function IconBin() {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="3 6 5 6 21 6" />
      <path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
    </svg>
  );
}

/** One glyph turned a quarter, rather than two glyphs swapped, so the fold
 *  can be seen to happen (styles/15-collection-tree.css, .ctree__chev). */
function IconChevron({ open }: { open: boolean }) {
  return (
    <svg className={`ctree__chev${open ? " ctree__chev--open" : ""}`} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="9 18 15 12 9 6" />
    </svg>
  );
}

const NO_KEYS: ReadonlySet<string> = new Set();

function IconPeople() {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" /><circle cx="9" cy="7" r="4" />
      <path d="M23 21v-2a4 4 0 0 0-3-3.87" /><path d="M16 3.13a4 4 0 0 1 0 7.75" />
    </svg>
  );
}

/** Fold-everything-up / unfold-everything. One glyph, two states. */
function IconFold({ folded }: { folded: boolean }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {folded ? (
        <><polyline points="7 13 12 18 17 13" /><polyline points="7 6 12 11 17 6" /></>
      ) : (
        <><polyline points="7 11 12 6 17 11" /><polyline points="7 18 12 13 17 18" /></>
      )}
    </svg>
  );
}

export default function CollectionTree({ variant = "sidebar", onPick }: Props) {
  const {
    scope, setScope, collections, collectionDetails, collectionFolders, sharedCollections,
    documents, trash, trashCount, collapsed, toggleCollapsed, refreshCollections,
    refreshDocuments, draggedDocIds,
  } = useLibraryScope();
  const ops = useCollectionOps();
  const navigate = useNavigate();
  const location = useLocation();

  // Roving focus: exactly one row is in the tab order, and the arrow keys move
  // it. Without this a library of forty collections is forty tab stops between
  // the sidebar and the page.
  const [focusKey, setFocusKey] = useState<string | null>(null);
  const rowRefs = useRef(new Map<string, HTMLDivElement>());
  const pendingFocus = useRef<string | null>(null);

  const [menu, setMenu] = useState<{ path: string; anchor: MenuAnchor; onDelete?: boolean } | null>(null);
  const [createMenu, setCreateMenu] = useState<MenuAnchor | null>(null);
  const [renamingFolder, setRenamingFolder] = useState<{ id: string; value: string } | null>(null);
  const [deletingFolder, setDeletingFolder] = useState<string | null>(null);
  const [renaming, setRenaming] = useState<{ path: string; value: string } | null>(null);
  const [composing, setComposing] = useState<{ parentPath: string; value: string } | null>(null);
  const [folderComposing, setFolderComposing] = useState(false);
  const [folderName, setFolderName] = useState("");
  const [formError, setFormError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [shareFor, setShareFor] = useState<CollectionNode | null>(null);
  const [confirmLeave, setConfirmLeave] = useState<string | null>(null);
  const [status, setStatus] = useState<{ text: string; undo?: () => void } | null>(null);
  const [query, setQuery] = useState("");
  // Folders are visual groups, not another kind of collection. Keep their
  // open state local to the tree so clicking a folder is an immediate,
  // reversible navigation gesture and does not change the library scope.
  const [collapsedFolders, setCollapsedFolders] = useState<ReadonlySet<string>>(() => new Set());
  const editRef = useRef<HTMLInputElement | null>(null);

  // Drag state. The path of the collection being dragged is kept here rather
  // than read from the drag payload because `getData` is deliberately blank
  // during a dragover — a drop target has to know what is coming before the
  // drop, or it cannot say whether the drop is allowed.
  const [dragPath, setDragPath] = useState<string | null>(null);
  // React state is useful for painting the drag affordance, but it is not a
  // reliable transport for the native drag lifecycle: the first dragover can
  // arrive before the state update has committed. Keep the source path
  // synchronously as well so folder rows can accept the drop on the first try.
  const dragPathRef = useRef<string | null>(null);
  const [dropKey, setDropKey] = useState<string | null>(null);
  const spring = useRef<{ key: string; timer: number } | null>(null);

  const draggingPapers = draggedDocIds.length > 0;

  // ── Rows ──────────────────────────────────────────────────────
  const tree = useMemo(
    () => buildCollectionTree(collections, documents, collectionDetails),
    [collections, documents, collectionDetails],
  );

  // While the reader is filtering, folds are ignored: a match three levels down
  // inside something folded up is exactly the row they are looking for.
  const filtering = query.trim().length > 0;
  const visible = useMemo(
    () => (filtering
      ? filterCollectionNodes(tree, query)
      : visibleCollectionNodes(tree, collapsed)),
    [tree, collapsed, filtering, query],
  );

  const readLaterCount = useMemo(() => documents.filter((d) => d.read_later).length, [documents]);
  const uncategorizedCount = useMemo(() => documents.filter((d) => !d.collection).length, [documents]);

  // The shelves are permanent, counts or no counts. A queue you cannot see is a
  // queue you forget you have, and a row that appears the first time it is used
  // is a row nobody discovers.
  const shelvesTop = useMemo<Shelf[]>(() => [
    {
      key: SCOPE_ALL, label: "All papers", count: documents.length + sharedDocumentTotal(sharedCollections),
      icon: <IconLibraryAll />,
      title: "Every paper in your library",
    },
    {
      key: SCOPE_READ_LATER, label: "Read later", count: readLaterCount,
      icon: <IconReadLater />, drop: "queue", dropHint: "Add to read later",
      title: "Papers you marked to read later. Drop papers here to queue them.",
    },
    {
      key: SCOPE_UNCATEGORIZED, label: "Unfiled", count: uncategorizedCount,
      icon: <IconInbox />, drop: "unfile", dropHint: "Take out of collection",
      title: "Papers not in any collection. Drop papers here to unfile them.",
    },
  ], [documents.length, sharedCollections, readLaterCount, uncategorizedCount]);

  const trashShelf = useMemo<Shelf>(() => ({
    key: SCOPE_TRASH, label: "Trash", count: trashCount, icon: <IconBin />,
    title: `Deleted papers, restorable for ${trash.retentionDays} days before they are removed for good`,
  }), [trashCount, trash.retentionDays]);

  const archiveCount = useMemo(
    () => tree.filter((node) => node.archived && node.detail).length,
    [tree],
  );
  const archiveShelf = useMemo<Shelf>(() => ({
    key: SCOPE_ARCHIVE, label: "Archive", count: archiveCount, icon: <IconArchive />,
    title: "Archived collections and their papers",
  }), [archiveCount]);

  /** The shelf rows, above the collections. The trash belongs with them rather
   *  than exiled to the foot of the rail: it is a view of the library, the same
   *  kind of thing as "Unfiled", and a bin that hides under whatever number of
   *  collections you happen to have is a bin nobody finds. */
  const shelfRows = useMemo<Row[]>(() => {
    // An account with nothing in it, nothing deleted and nothing archived has
    // four shelves that can only ever say "0", stacked beside a page whose one
    // job is getting the first paper in. Until that paper arrives, "All
    // papers" alone; every shelf appears with it, well before anyone needs one.
    const brandNew = documents.length === 0 && trashCount === 0 && archiveCount === 0;
    const shelves = brandNew ? [shelvesTop[0]] : [...shelvesTop, trashShelf, archiveShelf];
    return shelves.map((shelf) => ({ kind: "shelf", key: shelf.key, shelf }));
  }, [documents.length, trashCount, archiveCount, shelvesTop, trashShelf, archiveShelf]);

  /** The collections and the collections shared with the reader. */
  const collectionRows = useMemo<Row[]>(() => {
    // Keep the archive shelf open while an archived collection is selected;
    // otherwise selecting a row would immediately hide the row that was just
    // opened because its scope is a path rather than the archive sentinel.
    const archiveMode = scope === SCOPE_ARCHIVE || tree.some((node) => node.path === scope && node.archived);
    const ownVisible = visible.filter((node) => (archiveMode ? node.archived : !node.archived));
    const detailByPath = new Map(collectionDetails.map((detail) => [detail.name, detail]));
    // A nested collection inherits its nearest folder assignment. That keeps
    // a folder's contents as a real collection tree: creating "Methods" in a
    // foldered "Research" collection does not leak the child back into the
    // ungrouped list.
    const folderForPath = (path: string): string | undefined => {
      let current = path;
      while (current) {
        const folderId = detailByPath.get(current)?.folder_id;
        if (folderId) return folderId;
        current = parentCollectionPath(current);
      }
      return undefined;
    };
    const folders = collectionFolders.filter((folder) => {
      if (scope === SCOPE_ARCHIVE && !ownVisible.some((node) => node.detail?.folder_id === folder.id)) return false;
      return !filtering || ownVisible.some((node) => folderForPath(node.path) === folder.id);
    });
    const out: Row[] = [];
    for (const folder of folders) {
      out.push({ kind: "folder", key: `folder:${folder.id}`, folder });
      const isOpen = filtering || !collapsedFolders.has(folder.id);
      if (isOpen) {
        out.push(...ownVisible
          .filter((node) => folderForPath(node.path) === folder.id)
          .map((node) => ({ kind: "collection" as const, key: node.path, node, folderId: folder.id })));
      }
    }
    // A collection assigned to a folder (and every descendant it owns) is
    // deliberately absent here. It has exactly one home in the sidebar.
    out.push(...ownVisible
      .filter((node) => !folderForPath(node.path))
      .map((node) => ({ kind: "collection" as const, key: node.path, node })));
    const sharedNodes = archiveMode ? [] : flattenSharedCollections(sharedCollections);
    const needle = query.trim().toLowerCase();
    const keep = new Set<string>();
    if (filtering) {
      const byID = new Map(sharedNodes.map(({ shared }) => [shared.id, shared]));
      for (const { shared } of sharedNodes) {
        if (!shared.name.toLowerCase().includes(needle)) continue;
        let current: SharedCollection | undefined = shared;
        while (current) {
          keep.add(current.id);
          current = current.parent_id ? byID.get(current.parent_id) : undefined;
        }
      }
    }
    for (const { shared, depth } of sharedNodes) {
      if (filtering && !keep.has(shared.id)) continue;
      out.push({ kind: "shared", key: `shared:${shared.id}`, shared, depth });
    }
    return out;
  }, [visible, tree, collectionFolders, collectionDetails, scope, sharedCollections, filtering, query, collapsedFolders]);

  // One list for the arrow keys, in the order the rail draws them. The shelves
  // are about the whole library rather than about a collection, so a filter
  // aimed at collection names takes them off screen instead of leaving four
  // rows that ignore what was typed.
  const rows = useMemo<Row[]>(
    () => (filtering ? collectionRows : [...shelfRows, ...collectionRows]),
    [filtering, shelfRows, collectionRows],
  );

  // Rows that were not there on the last render — what an unfold revealed, or
  // a collection just made — ease in under their parent instead of popping.
  // Not while a filter is narrowing or widening the list: that is a search
  // result, and animating it on every keystroke would be noise.
  const seenRowKeys = useRef<Set<string> | null>(null);
  const seenFiltering = useRef(filtering);
  const revealKeys = useMemo<ReadonlySet<string>>(() => {
    const prev = seenRowKeys.current;
    if (!prev || filtering || seenFiltering.current !== filtering) return NO_KEYS;
    const fresh = collectionRows.filter((r) => !prev.has(r.key)).map((r) => r.key);
    return fresh.length ? new Set(fresh) : NO_KEYS;
  }, [collectionRows, filtering]);
  useEffect(() => {
    seenRowKeys.current = new Set(collectionRows.map((r) => r.key));
    seenFiltering.current = filtering;
  }, [collectionRows, filtering]);
  const revealOrder = useMemo(() => [...revealKeys], [revealKeys]);

  /** Every collection with something inside it, and whether they are all folded
   *  — which is what the fold-all control in the head toggles. */
  const foldable = useMemo(() => tree.filter((n) => n.hasChildren).map((n) => n.path), [tree]);
  const allFolded = foldable.length > 0 && foldable.every((p) => collapsed.has(p));

  // ── Focus plumbing ────────────────────────────────────────────
  const registerRow = useCallback((key: string, el: HTMLDivElement | null) => {
    if (el) rowRefs.current.set(key, el); else rowRefs.current.delete(key);
  }, []);

  // Moving focus has to wait for the row to exist: expanding a fold and stepping
  // into the child it revealed happen in one keystroke.
  useEffect(() => {
    const want = pendingFocus.current;
    if (!want) return;
    const el = rowRefs.current.get(want);
    if (!el) return;
    pendingFocus.current = null;
    el.focus();
  }, [rows]);

  const focusRow = useCallback((key: string) => {
    setFocusKey(key);
    const el = rowRefs.current.get(key);
    if (el) el.focus(); else pendingFocus.current = key;
  }, []);

  // The row in the tab order: the one last focused if it is still there, else
  // the open scope, else the first row.
  const tabKey = useMemo(() => {
    const keys = rows.map((r) => r.key);
    if (focusKey && keys.includes(focusKey)) return focusKey;
    if (keys.includes(scope)) return scope;
    return keys[0] ?? null;
  }, [rows, focusKey, scope]);

  // Select the initial value when an editor opens, but not after each draft
  // change. Depending on the whole draft object here re-selected the input on
  // every keystroke, so the next character replaced the previous one.
  const editorKey = renaming
    ? `rename:${renaming.path}`
    : composing
      ? `compose:${composing.parentPath}`
      : folderComposing ? "folder" : "";
  useEffect(() => {
    if (editorKey) editRef.current?.select();
  }, [editorKey]);

  // The rail scrolls, and the scope can change from outside it — a breadcrumb,
  // a collection named on a paper, a collection just created. Bringing the open
  // row into view is the difference between the rail answering "where am I" and
  // the reader having to look for the answer.
  // Once per scope: `rows` is a dependency only so a scope whose row appears
  // later (a collection just created) still gets scrolled to. Re-running on
  // every rows change forced a synchronous layout of the whole page each time
  // boot data landed (~130ms on a cold /library load).
  const scrolledScopeRef = useRef<string | null>(null);
  useEffect(() => {
    if (scrolledScopeRef.current === scope) return;
    const el = rowRefs.current.get(scope);
    if (!el) return;
    scrolledScopeRef.current = scope;
    el.scrollIntoView({ block: "nearest" });
  }, [scope, rows]);

  useEffect(() => {
    if (!status) return;
    const id = window.setTimeout(() => setStatus(null), STATUS_MS);
    return () => window.clearTimeout(id);
  }, [status]);

  useEffect(() => () => { if (spring.current) window.clearTimeout(spring.current.timer); }, []);

  // ── Selecting ─────────────────────────────────────────────────
  const open = useCallback((key: string) => {
    setScope(key);
    // The tree lives in the app's sidebar, which is on screen on every route.
    // Picking a collection from the discovery feed or a conversation means "show
    // me this", so it takes you to the list.
    if (location.pathname !== "/library") navigate("/library");
    onPick?.();
  }, [setScope, location.pathname, navigate, onPick]);

  // ── Editing ───────────────────────────────────────────────────
  const startRename = useCallback((path: string) => {
    setMenu(null);
    setComposing(null);
    setFormError(null);
    setRenaming({ path, value: collectionLabel(path) });
  }, []);

  const startCompose = useCallback((parentPath: string) => {
    setMenu(null);
    setRenaming(null);
    setFormError(null);
    // A new collection inside a folded-up one would be composed out of sight.
    if (parentPath && collapsed.has(parentPath)) toggleCollapsed(parentPath);
    // The composer is a row in the tree, and the filter hides rows: a name
    // being typed is not a name that matches yet.
    setQuery("");
    setComposing({ parentPath, value: "" });
  }, [collapsed, toggleCollapsed]);

  const closeEditing = useCallback(() => {
    setRenaming(null);
    setComposing(null);
    setFormError(null);
    setSaving(false);
  }, []);

  const submitRename = useCallback(async () => {
    if (!renaming) return;
    setSaving(true);
    const problem = await ops.rename(renaming.path, renaming.value);
    setSaving(false);
    if (problem) { setFormError(problem); return; }
    setStatus({ text: `Renamed to “${renaming.value.trim()}”.` });
    closeEditing();
  }, [renaming, ops, closeEditing]);

  const submitCompose = useCallback(async () => {
    if (!composing) return;
    setSaving(true);
    const problem = await ops.create(composing.value, composing.parentPath);
    setSaving(false);
    if (problem) { setFormError(problem); return; }
    setStatus({
      text: composing.parentPath
        ? `Created “${composing.value.trim()}” in ${collectionLabel(composing.parentPath)}.`
        : `Created “${composing.value.trim()}”.`,
    });
    closeEditing();
  }, [composing, ops, closeEditing]);

  const submitFolder = useCallback(async () => {
    const name = folderName.trim();
    if (!name) return;
    const result = await createCollectionFolder(name);
    if (!result.ok) { setFormError(result.error); return; }
    setFolderComposing(false);
    setFolderName("");
    setFormError(null);
    refreshCollections();
  }, [folderName, refreshCollections]);

  const openCreateMenu = useCallback((e: React.MouseEvent) => {
    if (e.target !== e.currentTarget) return;
    e.preventDefault();
    setMenu(null);
    setCreateMenu(anchorAtPointer(e));
  }, []);

  useEffect(() => {
    if (!createMenu) return;
    const close = (e: MouseEvent) => {
      if (!(e.target as HTMLElement).closest("[data-ctree-create-menu]")) setCreateMenu(null);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setCreateMenu(null);
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", onKey);
    };
  }, [createMenu]);

  const startFolderRename = useCallback((folder: CollectionFolder) => {
    setDeletingFolder(null);
    setFormError(null);
    setRenamingFolder({ id: folder.id, value: folder.name });
  }, []);

  const submitFolderRename = useCallback(async () => {
    if (!renamingFolder) return;
    const name = renamingFolder.value.trim();
    if (!name) return;
    const result = await renameCollectionFolder(renamingFolder.id, name);
    if (!result.ok) { setFormError(result.error); return; }
    setRenamingFolder(null);
    setFormError(null);
    refreshCollections();
  }, [renamingFolder, refreshCollections]);

  const removeFolder = useCallback(async (folder: CollectionFolder) => {
    const result = await deleteCollectionFolder(folder.id);
    if (!result.ok) { setFormError(result.error); return; }
    setDeletingFolder(null);
    setFormError(null);
    refreshCollections();
  }, [refreshCollections]);

  /** Folds every collection that has something inside it, or unfolds them all.
   *  A rail scrolled past its own bottom is a rail you cannot read; this is the
   *  one control that gets all of it back on screen. */
  const toggleFoldAll = useCallback(() => {
    for (const path of foldable) {
      if (allFolded === collapsed.has(path)) toggleCollapsed(path);
    }
  }, [foldable, allFolded, collapsed, toggleCollapsed]);

  const toggleFolder = useCallback((folderId: string) => {
    setCollapsedFolders((current) => {
      const next = new Set(current);
      if (next.has(folderId)) next.delete(folderId); else next.add(folderId);
      return next;
    });
  }, []);

  // ── Dropping ──────────────────────────────────────────────────
  /** What dropping what is currently being dragged onto this row would do, or
   *  null when it would do nothing — which is also how the row decides whether
   *  to accept the drop at all. */
  const dropAction = useCallback((row: Row): "file" | "unfile" | "queue" | "reparent" | "reorder" | "folder" | null => {
    const activeDragPath = dragPathRef.current ?? dragPath;
    if (activeDragPath) {
      if (row.kind === "folder") return "folder";
      if (row.kind === "collection") {
        if (!canMoveCollection(activeDragPath, row.node.path)) return null;
        return parentCollectionPath(activeDragPath) === parentCollectionPath(row.node.path)
          ? "reorder" : "reparent";
      }
      if (row.kind === "shelf" && row.key === SCOPE_ALL) return canMoveCollection(activeDragPath, null) ? "reparent" : null;
      return null;
    }
    if (draggingPapers) {
      if (row.kind === "collection") return "file";
      if (row.kind === "shelf") return row.shelf.drop ?? null;
      return null;
    }
    return null;
  }, [dragPath, draggingPapers]);

  const cancelSpring = useCallback(() => {
    if (spring.current) window.clearTimeout(spring.current.timer);
    spring.current = null;
  }, []);

  /** Unfolds a collection that is hovered long enough mid-drag, so a paper can
   *  be dropped into something nested without letting go first. */
  const armSpring = useCallback((row: Row) => {
    if (row.kind !== "collection" || !row.node.hasChildren || !collapsed.has(row.node.path)) {
      cancelSpring();
      return;
    }
    if (spring.current?.key === row.key) return;
    cancelSpring();
    const path = row.node.path;
    spring.current = {
      key: row.key,
      timer: window.setTimeout(() => { toggleCollapsed(path); spring.current = null; }, SPRING_OPEN_MS),
    };
  }, [collapsed, toggleCollapsed, cancelSpring]);

  const onRowDragOver = useCallback((row: Row) => (e: React.DragEvent) => {
    const action = dropAction(row);
    if (!action) return;
    e.preventDefault();
    e.stopPropagation();
    e.dataTransfer.dropEffect = "move";
    setDropKey(row.key);
    armSpring(row);
  }, [dropAction, armSpring]);

  const onRowDragLeave = useCallback((row: Row) => () => {
    setDropKey((current) => (current === row.key ? null : current));
    if (spring.current?.key === row.key) cancelSpring();
  }, [cancelSpring]);

  /** Files the dragged papers, and keeps enough to put them back. A drop is one
   *  gesture over a small target, so it is the one library action that most
   *  wants an undo. */
  const dropPapers = useCallback(async (targetPath: string, label: string) => {
    const ids = [...draggedDocIds];
    if (ids.length === 0) return;
    const before = new Map<string, string>();
    for (const id of ids) {
      before.set(id, documents.find((d) => d.id === id)?.collection ?? "");
    }
    const result = await ops.file(ids, targetPath);
    if ("error" in result) { setStatus({ text: result.error }); return; }
    const n = result.moved;
    const undo = async () => {
      setStatus({ text: "Putting them back…" });
      const byPrevious = new Map<string, string[]>();
      for (const [id, previous] of before) {
        byPrevious.set(previous, [...(byPrevious.get(previous) ?? []), id]);
      }
      for (const [previous, group] of byPrevious) await ops.file(group, previous);
      setStatus({ text: `Put ${n} paper${n !== 1 ? "s" : ""} back.` });
    };
    setStatus({
      text: targetPath
        ? `Moved ${n} paper${n !== 1 ? "s" : ""} to ${label}.`
        : `Took ${n} paper${n !== 1 ? "s" : ""} out of their collection.`,
      undo: () => { void undo(); },
    });
  }, [draggedDocIds, documents, ops]);

  /** Queues the dragged papers for later. The queue is a flag rather than a
   *  place, so this is the one drop that does not move anything: a paper stays
   *  in its collection and gains a mark. */
  const queuePapers = useCallback(async () => {
    const ids = draggedDocIds.filter((id) => !documents.find((d) => d.id === id)?.read_later);
    if (ids.length === 0) {
      setStatus({ text: "Already in Read later." });
      return;
    }
    const ok = await Promise.all(ids.map((id) => setReadLater(id, true)));
    const n = ok.filter(Boolean).length;
    refreshDocuments();
    if (n === 0) { setStatus({ text: "Couldn't add those to Read later." }); return; }
    setStatus({
      text: `Added ${n} paper${n !== 1 ? "s" : ""} to Read later.`,
      undo: () => {
        void Promise.all(ids.map((id) => setReadLater(id, false))).then(() => {
          refreshDocuments();
          setStatus({ text: `Took ${n} paper${n !== 1 ? "s" : ""} back out of Read later.` });
        });
      },
    });
  }, [draggedDocIds, documents, refreshDocuments]);

  const onRowDrop = useCallback((row: Row) => (e: React.DragEvent) => {
    // The payload is available at drop time even if a quick drag never gave
    // React a chance to commit the source state update. Prefer the synchronous
    // ref, then state, then the native payload as the final recovery path.
    const payloadPath = e.dataTransfer.getData(COLLECTION_DRAG_TYPE);
    const activeDragPath = dragPathRef.current ?? dragPath ?? (payloadPath || null);
    if (!dragPathRef.current && activeDragPath) dragPathRef.current = activeDragPath;
    const action = dropAction(row);
    if (!action) return;
    e.preventDefault();
    e.stopPropagation();
    setDropKey(null);
    cancelSpring();
    if ((action === "reparent" || action === "reorder") && activeDragPath) {
      if (action === "reorder" && row.kind === "collection") {
        const moving = tree.find((node) => node.path === activeDragPath);
        const target = row.node;
        if (!moving?.detail || !target.detail) return;
        const siblings = tree
          .filter((node) => parentCollectionPath(node.path) === parentCollectionPath(target.path) && node.detail)
          .map((node) => node.detail!.id)
          .filter((id) => id !== moving.detail!.id);
        const targetIndex = siblings.indexOf(target.detail.id);
        const box = e.currentTarget.getBoundingClientRect();
        const insertAt = e.clientY > box.top + box.height / 2 ? targetIndex + 1 : targetIndex;
        siblings.splice(Math.max(0, insertAt), 0, moving.detail.id);
        dragPathRef.current = null;
        setDragPath(null);
        void ops.reorder(siblings).then((problem) => setStatus({
          text: problem ?? `Moved “${moving.label}” in the collection order.`,
        }));
        return;
      }
      const target = row.kind === "collection" ? row.node.path : "";
      const moving = activeDragPath;
      dragPathRef.current = null;
      setDragPath(null);
      void ops.move(moving, target).then((problem) => {
        setStatus(problem
          ? { text: problem }
          : {
            text: target
              ? `Moved “${collectionLabel(moving)}” into ${collectionLabel(target)}.`
              : `Moved “${collectionLabel(moving)}” to the top level.`,
          });
      });
      return;
    }
    if (action === "file" && row.kind === "collection") {
      void dropPapers(row.node.path, row.node.label);
    } else if (action === "folder" && row.kind === "folder" && activeDragPath) {
      const moving = tree.find((node) => node.path === activeDragPath);
      if (!moving?.detail) return;
      const path = activeDragPath;
      dragPathRef.current = null;
      setDragPath(null);
      void setCollectionFolder(moving.detail.id, row.folder.id).then((result) => {
        if (!result.ok) { setStatus({ text: result.error }); return; }
        refreshCollections();
        setStatus({ text: `Put “${collectionLabel(path)}” in folder “${row.folder.name}”.` });
      });
    } else if (action === "unfile") {
      void dropPapers("", "");
    } else if (action === "queue") {
      void queuePapers();
    }
  }, [dropAction, dragPath, ops, dropPapers, queuePapers, cancelSpring, tree, refreshCollections]);

  // ── Menus ─────────────────────────────────────────────────────
  /** Opens the row's menu wherever it was asked for — under the "⋯", at the
   *  pointer for a right-click, or at the row itself for Shift+F10. */
  const openMenu = useCallback((path: string, anchor: MenuAnchor, onDelete = false) => {
    setRenaming(null);
    setComposing(null);
    setMenu({ path, anchor, onDelete });
  }, []);

  const menuForRow = useCallback((path: string, onDelete = false) => {
    const el = rowRefs.current.get(path);
    if (!el) return;
    const r = el.getBoundingClientRect();
    openMenu(path, { top: r.bottom + 4, left: r.left + 16, triggerHeight: r.height + 8 }, onDelete);
  }, [openMenu]);

  // ── Keys ──────────────────────────────────────────────────────
  const onRowKeyDown = useCallback((row: Row, index: number) => (e: React.KeyboardEvent) => {
    const step = (to: number) => {
      e.preventDefault();
      const next = rows[Math.max(0, Math.min(rows.length - 1, to))];
      if (next) focusRow(next.key);
    };
    const node = row.kind === "collection" ? row.node : null;
    const folded = node ? collapsed.has(node.path) : false;

    // Shift+F10 and the Menu key are what a tree is expected to answer with its
    // context menu; without them the row's commands are mouse-only.
    if ((e.key === "F10" && e.shiftKey) || e.key === "ContextMenu") {
      if (!node?.detail) return;
      e.preventDefault();
      menuForRow(node.path);
      return;
    }

    switch (e.key) {
      case "ArrowDown": step(index + 1); return;
      case "j": e.stopPropagation(); step(index + 1); return;
      case "ArrowUp": step(index - 1); return;
      case "k": e.stopPropagation(); step(index - 1); return;
      case "Home": step(0); return;
      case "End": step(rows.length - 1); return;
      case "ArrowRight":
        if (!node) return;
        e.preventDefault();
        if (node.hasChildren && folded) toggleCollapsed(node.path);
        else if (node.hasChildren) {
          const child = rows.find((r) => r.kind === "collection" && parentCollectionPath(r.node.path) === node.path);
          if (child) focusRow(child.key);
        }
        return;
      case "ArrowLeft": {
        if (!node) return;
        e.preventDefault();
        if (node.hasChildren && !folded) { toggleCollapsed(node.path); return; }
        const parent = parentCollectionPath(node.path);
        if (parent) focusRow(parent);
        return;
      }
      case "Enter":
      case " ":
        e.preventDefault();
        open(row.key);
        return;
      case "F2":
        if (!node?.detail) return;
        e.preventDefault();
        startRename(node.path);
        return;
      case "Delete":
      case "Backspace":
        if (!node?.detail) return;
        e.preventDefault();
        menuForRow(node.path, true);
        return;
      default:
        return;
    }
  }, [rows, collapsed, focusRow, toggleCollapsed, open, startRename, menuForRow]);

  // ── Rendering ─────────────────────────────────────────────────
  const paletteNames = useMemo(
    () => [...collections, ...flattenSharedCollections(sharedCollections).map(({ shared }) => shared.name)],
    [collections, sharedCollections],
  );

  const guides = (depth: number) =>
    Array.from({ length: depth }, (_, i) => (
      <span key={i} className="ctree__guide" aria-hidden="true" />
    ));

  const renderEditor = (
    value: string,
    onChange: (v: string) => void,
    onSubmit: () => void,
    label: string,
    placeholder: string,
    depth: number,
  ) => (
    <div className="ctree__editor" style={{ "--ctree-depth": depth } as CSSProperties}>
      <form
        className="ctree__editor-form"
        onSubmit={(e) => { e.preventDefault(); onSubmit(); }}
      >
        {guides(depth)}
        <input
          ref={editRef}
          className="ctree__editor-input"
          type="text"
          value={value}
          maxLength={100}
          placeholder={placeholder}
          aria-label={label}
          disabled={saving}
          autoFocus
          onChange={(e) => { onChange(e.target.value); setFormError(null); }}
          onKeyDown={(e) => { if (e.key === "Escape") { e.preventDefault(); closeEditing(); } }}
          onBlur={(e) => {
            // Losing the field to its own buttons is not leaving it.
            if (e.currentTarget.parentElement?.contains(e.relatedTarget as Node)) return;
            if (!value.trim()) closeEditing();
          }}
        />
        <button
          type="submit" className="ctree__editor-ok"
          disabled={saving || !value.trim()} aria-label="Save" title="Save"
        >
          <IconCheck />
        </button>
        <button
          type="button" className="ctree__editor-cancel"
          onClick={closeEditing} aria-label="Cancel" title="Cancel"
        >
          <IconX />
        </button>
      </form>
      {formError && <span className="ctree__error" role="alert">{formError}</span>}
    </div>
  );

  function renderShelf(row: Row & { kind: "shelf" }, index: number) {
    const { shelf } = row;
    const active = scope === shelf.key;
    const action = dropAction(row);
    return (
      <div
        key={shelf.key}
        ref={(el) => registerRow(shelf.key, el)}
        role="treeitem"
        aria-level={1}
        aria-selected={active}
        tabIndex={tabKey === shelf.key ? 0 : -1}
        className={`ctree__row ctree__row--shelf${active ? " ctree__row--active" : ""}${dropKey === shelf.key ? " ctree__row--drop" : ""}`}
        title={shelf.title}
        onClick={() => open(shelf.key)}
        onFocus={() => setFocusKey(shelf.key)}
        onKeyDown={onRowKeyDown(row, index)}
        onDragOver={onRowDragOver(row)}
        onDragEnter={onRowDragOver(row)}
        onDragLeave={onRowDragLeave(row)}
        onDrop={onRowDrop(row)}
      >
        <span className="ctree__twisty-spacer" aria-hidden="true" />
        <span className="ctree__icon">{shelf.icon}</span>
        <span className="ctree__label">{shelf.label}</span>
        {dropKey === shelf.key && action && shelf.dropHint ? (
          <span className="ctree__drop-hint">{shelf.dropHint}</span>
        ) : (
          <span className={`ctree__count${shelf.count === 0 ? " ctree__count--zero" : ""}`}>
            {shelf.count}
          </span>
        )}
      </div>
    );
  }

  function renderFolder(row: Row & { kind: "folder" }) {
    const { folder } = row;
    const action = dropAction(row);
    const memberCount = collectionDetails.filter((detail) => detail.folder_id === folder.id).length;
    const hasMembers = memberCount > 0;
    const expanded = hasMembers && (filtering || !collapsedFolders.has(folder.id));
    if (renamingFolder?.id === folder.id) {
      return (
        <div key={row.key} className="ctree__folder-edit" role="treeitem" aria-label={`Rename folder ${folder.name}`}>
          <form onSubmit={(e) => { e.preventDefault(); void submitFolderRename(); }}>
            <IconFolder />
            <input
              ref={editRef}
              value={renamingFolder.value}
              maxLength={100}
              aria-label={`Rename folder ${folder.name}`}
              autoFocus
              onChange={(e) => { setRenamingFolder({ id: folder.id, value: e.target.value }); setFormError(null); }}
              onKeyDown={(e) => { if (e.key === "Escape") { e.preventDefault(); setRenamingFolder(null); setFormError(null); } }}
            />
            <button type="submit" aria-label="Save folder"><IconCheck /></button>
            <button type="button" aria-label="Cancel" onClick={() => { setRenamingFolder(null); setFormError(null); }}><IconX /></button>
          </form>
          {formError && <span className="ctree__error" role="alert">{formError}</span>}
        </div>
      );
    }
    return (
      <div
        key={row.key}
        ref={(el) => registerRow(row.key, el)}
        role="treeitem"
        aria-level={1}
        aria-expanded={hasMembers ? expanded : undefined}
        tabIndex={tabKey === row.key ? 0 : -1}
        className={`ctree__folder-row${dropKey === row.key ? " ctree__row--drop" : ""}`}
        title={`Folder: ${folder.name}`}
        onClick={() => { if (hasMembers) toggleFolder(folder.id); }}
        onFocus={() => setFocusKey(row.key)}
        onKeyDown={(e) => {
          if (hasMembers && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); toggleFolder(folder.id); }
          if (hasMembers && e.key === "ArrowRight" && !expanded) { e.preventDefault(); toggleFolder(folder.id); }
          if (hasMembers && e.key === "ArrowLeft" && expanded) { e.preventDefault(); toggleFolder(folder.id); }
          if (e.key === "F2") { e.preventDefault(); startFolderRename(folder); }
          if (e.key === "Delete" || e.key === "Backspace") { e.preventDefault(); setDeletingFolder(folder.id); }
        }}
        onDragOver={onRowDragOver(row)}
        onDragEnter={onRowDragOver(row)}
        onDragLeave={onRowDragLeave(row)}
        onDrop={onRowDrop(row)}
      >
        {hasMembers ? (
          <span className="ctree__folder-twisty" aria-hidden="true"><IconChevron open={expanded} /></span>
        ) : (
          <span className="ctree__folder-twisty-spacer" aria-hidden="true" />
        )}
        <IconFolder />
        <span className="ctree__label">{folder.name}</span>
        {dropKey === row.key && action === "folder" ? (
          <span className="ctree__drop-hint">Put here</span>
        ) : (
          <span className={`ctree__count${memberCount === 0 ? " ctree__count--zero" : ""}`}>{memberCount}</span>
        )}
        {deletingFolder === folder.id ? (
          <span className="ctree__folder-confirm">
            <button type="button" className="ctree__folder-delete" onClick={(e) => { e.stopPropagation(); void removeFolder(folder); }}>Delete</button>
            <button type="button" onClick={(e) => { e.stopPropagation(); setDeletingFolder(null); }}>Cancel</button>
          </span>
        ) : (
          <span className="ctree__folder-actions">
            <button type="button" aria-label={`Rename folder ${folder.name}`} title="Rename folder" onClick={(e) => { e.stopPropagation(); startFolderRename(folder); }}><IconPencil /></button>
            <button type="button" aria-label={`Delete folder ${folder.name}`} title="Delete folder" onClick={(e) => { e.stopPropagation(); setDeletingFolder(folder.id); }}><IconTrash /></button>
          </span>
        )}
      </div>
    );
  }

  function renderCollection(row: Row & { kind: "collection" }, index: number) {
    const { node } = row;
    // Collections inside a visual folder get one extra level so the folder
    // row reads as their parent without changing the collection's real path.
    const displayDepth = row.folderId ? node.depth + 1 : node.depth;
    const active = scope === node.path;
    const folded = collapsed.has(node.path);
    const color = getCollectionColor(node.path, collections);
    const onPath = !active && isInCollection(scope, node.path);
    const sharedWith = node.detail?.member_count ?? 0;
    const action = dropAction(row);
    // Kept only to hold a matching child up: it is context, not an answer.
    const faded = filtering && !collectionMatches(node, query);

    if (renaming?.path === node.path) {
      return (
        <div key={node.path} role="presentation">
          {renderEditor(
            renaming.value,
            (v) => setRenaming({ path: node.path, value: v }),
            () => void submitRename(),
            `Rename ${node.label}`,
            "Collection name…",
            displayDepth,
          )}
        </div>
      );
    }

    return (
      <div
        key={node.path}
        ref={(el) => registerRow(node.path, el)}
        role="treeitem"
        aria-level={displayDepth + 1}
        aria-selected={active}
        aria-expanded={node.hasChildren ? !folded : undefined}
        tabIndex={tabKey === node.path ? 0 : -1}
        draggable={!!node.detail}
        className={[
          "ctree__row",
          node.archived && "ctree__row--archived",
          active && "ctree__row--active",
          onPath && "ctree__row--on-path",
          faded && "ctree__row--faded",
          dropKey === node.path && "ctree__row--drop",
          dragPath === node.path && "ctree__row--dragging",
          dragPath && !action && "ctree__row--no-drop",
          menu?.path === node.path && "ctree__row--menu-open",
        ].filter(Boolean).join(" ")}
        style={{ "--ctree-depth": displayDepth, "--ctree-col": color.solid } as CSSProperties}
        title={node.archived ? `${node.path} (archived)` : (node.depth > 0 ? node.path : node.label)}
        onClick={() => open(node.path)}
        onContextMenu={(e) => {
          if (!node.detail) return;
          // The rail's own menu, in place of the browser's — a right-click on a
          // collection is how half the applications that have ever had a
          // sidebar expect to be asked.
          e.preventDefault();
          e.stopPropagation();
          focusRow(node.path);
          openMenu(node.path, anchorAtPointer(e));
        }}
        onFocus={() => setFocusKey(node.path)}
        onKeyDown={onRowKeyDown(row, index)}
        onDragStart={(e) => {
          e.dataTransfer.setData(COLLECTION_DRAG_TYPE, node.path);
          e.dataTransfer.effectAllowed = "move";
          dragPathRef.current = node.path;
          setDragPath(node.path);
        }}
        onDragEnd={() => {
          dragPathRef.current = null;
          setDragPath(null);
          setDropKey(null);
          cancelSpring();
        }}
        onDragOver={onRowDragOver(row)}
        onDragEnter={onRowDragOver(row)}
        onDragLeave={onRowDragLeave(row)}
        onDrop={onRowDrop(row)}
      >
        {guides(displayDepth)}
        {node.hasChildren && !filtering ? (
          <button
            type="button"
            className="ctree__twisty"
            tabIndex={-1}
            aria-hidden="true"
            title={folded ? `Show what is inside ${node.label}` : `Hide what is inside ${node.label}`}
            onClick={(e) => { e.stopPropagation(); toggleCollapsed(node.path); }}
          >
            <IconChevron open={!folded} />
          </button>
        ) : (
          <span className="ctree__twisty-spacer" aria-hidden="true" />
        )}
        {node.archived ? (
          <span className="ctree__archive-icon" aria-hidden="true"><IconArchive /></span>
        ) : (
          <span className="ctree__dot" aria-hidden="true" />
        )}
        <span className="ctree__label">{node.label}</span>
        {sharedWith > 0 && (
          <span className="ctree__badge" title={`Shared with ${sharedWith} ${sharedWith === 1 ? "person" : "people"}`}>
            <IconPeople />
          </span>
        )}
        {dropKey === node.path && action === "file" ? (
          <span className="ctree__drop-hint">File here</span>
        ) : (
          <span className={`ctree__count${node.count === 0 ? " ctree__count--empty" : ""}`}>
            {node.count}
          </span>
        )}
        {node.detail && (
          <CollectionMenuButton
            label={node.label}
            open={menu?.path === node.path}
            onOpen={(anchor) => setMenu((m) => (m?.path === node.path ? null : { path: node.path, anchor }))}
          />
        )}
      </div>
    );
  }

  function renderShared(row: Row & { kind: "shared" }, index: number) {
    const { shared, depth } = row;
    const key = `shared:${shared.id}`;
    const active = scope === key;
    const color = getCollectionColor(shared.name, paletteNames);
    const leaving = confirmLeave === shared.id;
    return (
      <div
        key={key}
        ref={(el) => registerRow(key, el)}
        role="treeitem"
        aria-level={depth + 1}
        aria-expanded={shared.children?.length ? true : undefined}
        aria-selected={active}
        tabIndex={tabKey === key ? 0 : -1}
        className={`ctree__row ctree__row--shared${active ? " ctree__row--active" : ""}`}
        style={{ "--ctree-col": color.solid } as CSSProperties}
        title={`${shared.name}, shared by ${shared.owner_name} (${shared.permission === "write" ? "can edit" : "read only"})`}
        onClick={() => open(key)}
        onContextMenu={(e) => {
          e.preventDefault();
          e.stopPropagation();
          if (depth === 0) setConfirmLeave(shared.id);
        }}
        onFocus={() => setFocusKey(key)}
        onKeyDown={onRowKeyDown(row, index)}
      >
        {guides(depth)}
        <span className="ctree__twisty-spacer" aria-hidden="true" />
        <span className="ctree__dot" aria-hidden="true" />
        <span className="ctree__shared-icon" aria-label="Shared with me" title="Shared with me">
          <IconPeople />
        </span>
        <span className="ctree__label">{shared.name}</span>
        <span className="ctree__badge" aria-label={shared.permission === "write" ? "Can edit" : "Read only"}>
          {shared.permission === "write" ? <IconPencil /> : <IconLock />}
        </span>
        <span className={`ctree__count${shared.document_count === 0 ? " ctree__count--empty" : ""}`}>
          {shared.document_count}
        </span>
        {depth === 0 && leaving ? (
          <span className="ctree__leave">
            <button
              type="button" className="ctree__leave-yes" tabIndex={-1}
              onClick={(e) => {
                e.stopPropagation();
                setConfirmLeave(null);
                void leaveSharedCollection(shared.id).then((ok) => {
                  if (!ok) { setStatus({ text: `Couldn't leave “${shared.name}”.` }); return; }
                  if (scope === key) setScope("");
                  refreshCollections();
                  setStatus({ text: `Left “${shared.name}”.` });
                });
              }}
            >
              Leave
            </button>
            <button
              type="button" className="ctree__leave-no" tabIndex={-1}
              onClick={(e) => { e.stopPropagation(); setConfirmLeave(null); }}
            >
              Keep
            </button>
          </span>
        ) : depth === 0 ? (
          <button
            type="button"
            className="ctree__more"
            tabIndex={-1}
            aria-label={`Leave ${shared.name}`}
            title={`Leave ${shared.name}`}
            onClick={(e) => { e.stopPropagation(); setConfirmLeave(shared.id); }}
          >
            <IconLeave />
          </button>
        ) : null}
      </div>
    );
  }

  const menuNode = menu ? tree.find((n) => n.path === menu.path) : null;
  const nothingYet = collections.length === 0 && sharedCollections.length === 0;
  /** Where a row sits in the arrow keys' one list, whichever group draws it. */
  const indexOf = (row: Row) => rows.indexOf(row);

  return (
    <div
      className={`ctree ctree--${variant}${dragPath || draggingPapers ? " ctree--dragging" : ""}`}
      data-nav-zone="collection-sidebar"
    >
      {/* The shelves: the whole library, the two queues, the bin. Four rows that
          are always the same four rows, so the rail does not reshuffle itself
          under the pointer every time a count crosses zero. They are their own
          little tree because they are not collections — the heading below used
          to sit above them and call them one. */}
      {!filtering && (
        <div className="ctree__shelves" role="tree" aria-label="Library">
          {shelfRows.map((row) => (
            row.kind === "shelf" ? renderShelf(row, indexOf(row)) : null
          ))}
        </div>
      )}

      {/* One place to make a collection, and it is here. The row menus make one
          *inside* a collection, which is a different question asked of a
          different thing; what used to be a second, identical "New collection"
          at the foot of the rail is gone, and so is the third in the breadcrumb
          over the list. */}
      {variant === "sheet" ? (
        /* In the phone's collections screen the sheet is already titled
           "Collections"; the section is the reader's own shelves, and its two
           create actions are plain text rather than three desktop tiles. */
        <div className="ctree__head ctree__head--sheet">
          <span className="ctree__head-label">My collections</span>
          <span className="ctree__head-actions">
            <button type="button" className="ctree__head-text" onClick={() => startCompose("")}>
              <IconPlus /> Collection
            </button>
            <button type="button" className="ctree__head-text" onClick={() => { setFolderComposing(true); setFormError(null); }}>
              <IconPlus /> Folder
            </button>
          </span>
        </div>
      ) : (
      <div className="ctree__head">
        <span className="ctree__head-label">Collections</span>
        <span className="ctree__head-actions">
          {foldable.length > 0 && !filtering && (
            <button
              type="button"
              className="ctree__head-btn"
              aria-label={allFolded ? "Expand all collections" : "Collapse all collections"}
              title={allFolded ? "Expand all" : "Collapse all"}
              onClick={toggleFoldAll}
            >
              <IconFold folded={allFolded} />
            </button>
          )}
          <button
            type="button"
            className="ctree__head-btn ctree__head-btn--new"
            aria-label="New collection"
            title="New collection"
            onClick={() => startCompose("")}
          >
            <IconPlus />
          </button>
          <button type="button" className="ctree__head-btn" aria-label="New folder" title="New folder" onClick={() => { setFolderComposing(true); setFormError(null); }}>
            <IconFolder />
          </button>
        </span>
      </div>
      )}

      {folderComposing && (
        <form className="ctree__folder-editor" onSubmit={(e) => { e.preventDefault(); void submitFolder(); }}>
          <input ref={editRef} autoFocus value={folderName} maxLength={100} placeholder="Folder name…" aria-label="New folder name" onChange={(e) => { setFolderName(e.target.value); setFormError(null); }} />
          <button type="submit" aria-label="Save folder" disabled={!folderName.trim()}><IconCheck /></button>
          <button type="button" aria-label="Cancel" onClick={() => { setFolderComposing(false); setFolderName(""); setFormError(null); }}><IconX /></button>
        </form>
      )}

      {/* A rail is a column with a finite number of rows on it. Past a few
          dozen collections, finding one by eye costs more than typing it. */}
      {tree.length >= FILTER_FROM && (
        <div className="ctree__find">
          <IconSearch />
          <input
            className="ctree__find-input"
            type="text"
            value={query}
            placeholder="Find a collection…"
            aria-label="Find a collection"
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); setQuery(""); }
              if (e.key === "ArrowDown") {
                e.preventDefault();
                const first = rows[0];
                if (first) focusRow(first.key);
              }
            }}
          />
          {query && (
            <button
              type="button"
              className="ctree__find-clear"
              aria-label="Clear"
              title="Clear"
              onClick={() => setQuery("")}
            >
              <IconX />
            </button>
          )}
        </div>
      )}

      <div
        className="ctree__list"
        role="tree"
        aria-label="Collections"
        // The blank area is a useful, discoverable create target, but it must
        // behave like a context menu: a normal left click should never make a
        // submenu appear while someone is simply navigating the sidebar.
        onContextMenu={openCreateMenu}
      >
        {/* A new top-level collection is composed at the head of the list, where
            the reader just pressed "+", rather than at the foot of the list —
            which is neither where they asked for it nor where the row will land
            once it has a name. */}
        {composing && composing.parentPath === "" && renderEditor(
          composing.value,
          (v) => setComposing({ parentPath: "", value: v }),
          () => void submitCompose(),
          "New collection name",
          "Collection name…",
          0,
        )}

        {collectionRows.map((row) => (
          <div
            key={`g-${row.key}`}
            className={`ctree__slot${revealKeys.has(row.key) ? " ctree__slot--reveal" : ""}`}
            style={revealKeys.has(row.key) ? { "--reveal-i": Math.min(revealOrder.indexOf(row.key), 8) } as CSSProperties : undefined}
            role="presentation"
          >
            {row.kind === "folder" && renderFolder(row)}
            {row.kind === "collection" && renderCollection(row, indexOf(row))}
            {row.kind === "shared" && renderShared(row, indexOf(row))}
            {/* The composer opens under the collection it is making one inside,
                where the new row will appear. */}
            {composing && row.kind === "collection" && composing.parentPath === row.node.path && renderEditor(
              composing.value,
              (v) => setComposing({ parentPath: composing.parentPath, value: v }),
              () => void submitCompose(),
              `New collection inside ${row.node.label}`,
              "Name…",
              (row.folderId ? row.node.depth + 1 : row.node.depth) + 1,
            )}
          </div>
        ))}

        {filtering && collectionRows.length === 0 && (
          <p className="ctree__empty" role="status">
            No collection matches “{query.trim()}”.
          </p>
        )}
      </div>

      {/* With no papers, "drag papers onto it" has nothing to drag: the
          section's own + is enough until there is. */}
      {nothingYet && documents.length > 0 && !composing && (
        <div className="ctree__blank">
          <p className="ctree__empty">
            Collections group your papers. Make one, then drag papers onto it.
          </p>
          <button type="button" className="ctree__blank-cta" onClick={() => startCompose("")}>
            <IconPlus /> New collection
          </button>
        </div>
      )}

      {/* What just happened, and the way back from it. A drop is a small target
          hit once, so it says what it did and offers an undo rather than asking
          first. */}
      <div className="ctree__status" role="status" aria-live="polite">
        {status && (
          <>
            <span className="ctree__status-text">{status.text}</span>
            {status.undo && (
              <button type="button" className="ctree__status-undo" onClick={() => { const undo = status.undo; setStatus(null); undo?.(); }}>
                Undo
              </button>
            )}
          </>
        )}
      </div>

      {menu && menuNode && (
        <CollectionRowMenu
          node={menuNode}
          anchor={menu.anchor}
          openOnDelete={menu.onDelete}
          onClose={() => setMenu(null)}
          onReturnFocus={() => {
            const el = rowRefs.current.get(menu.path);
            el?.focus();
          }}
          onRename={() => startRename(menuNode.path)}
          onNewInside={() => { startCompose(menuNode.path); }}
          onShare={() => { setMenu(null); setShareFor(menuNode); }}
          onDone={(text) => setStatus({ text })}
        />
      )}

      {shareFor?.detail && (
        <ShareCollectionDialog
          collectionId={shareFor.detail.id}
          collectionName={shareFor.label}
          nestedCount={tree.filter((n) => n.path !== shareFor.path && isInCollection(n.path, shareFor.path)).length}
          onClose={() => { setShareFor(null); refreshCollections(); }}
        />
      )}

      {createMenu && createPortal(
        <div
          className="lib-tab-menu lib-tab-menu--portal ctree-create-menu"
          role="menu"
          aria-label="Create in library"
          data-ctree-create-menu
          style={{ position: "fixed", top: createMenu.top, left: createMenu.left }}
        >
          <span className="lib-tab-menu__submenu-label">Create</span>
          <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={() => { setCreateMenu(null); startCompose(""); }}><IconPlus /> New collection</button>
          <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={() => { setCreateMenu(null); setFolderComposing(true); setFolderName(""); setFormError(null); }}><IconFolder /> New folder</button>
        </div>,
        document.body,
      )}
    </div>
  );
}
