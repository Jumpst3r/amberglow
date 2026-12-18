import {
  createContext, useCallback, useContext, useEffect, useMemo, useRef, useState,
  type ReactNode,
} from "react";
import {
  fetchCollapsedCollections, saveCollapsedCollections,
  type CollectionDetail, type CollectionFolder, type SharedCollection,
} from "../lib/sharing";
import { useLocation, useNavigate, useNavigationType } from "react-router-dom";
import { isInCollection } from "../lib/collectionTree";
import {
  SCOPE_ALL, isLibraryListPath, isOwnCollectionScope, scopeFromSearch, searchWithScope,
} from "../lib/libraryScope";
import { EMPTY_TRASH, fetchTrash, type TrashState } from "../lib/trash";
import type { UserDocument } from "../types/library";
import { afterBoot } from "../lib/afterBoot";

/**
 * The library's scope (which collection the list is showing) and everything
 * the collection tree needs to draw itself.
 *
 * It lives above the router because the tree and the list are in different
 * components: the tree is in the app's sidebar, beside the navigation, and
 * the list is a route. Clicking "Thesis" in the rail has to reach the library
 * page, and a paper dragged out of the list has to reach the rail, so the one
 * piece of state they share sits above both of them rather than being threaded
 * through the router.
 *
 * Collection names, ids and shares come from the app shell, which already
 * fetches them for the search bar. The document list comes from the library
 * page, which keeps a fresher copy than the shell does and publishes it here,
 * so a paper filed by dragging it moves the tree's counts in the same tick the
 * list re-renders. The trash is read here, because the rail shows it on every
 * route and the library page is mounted on only one of them.
 */

interface LibraryScopeValue {
  scope: string;
  /** Opens a shelf. On the library's list routes the shelf is part of the
   *  address (see lib/libraryScope), so this is a navigation: Back steps
   *  between shelves. `replace` is for corrections that are not a step of
   *  their own (a renamed or deleted collection, a restored view). */
  setScope: (next: string, options?: { replace?: boolean }) => void;
  /** Every collection path the reader owns, and the rows behind them. */
  collections: string[];
  collectionDetails: CollectionDetail[];
  collectionFolders: CollectionFolder[];
  sharedCollections: SharedCollection[];
  /** Re-reads the collection list after a create, rename, move or delete. */
  refreshCollections: () => void;
  /** The library as the library page currently has it; the tree's counts are
   *  over this, so they always agree with the list. Falls back to the shell's
   *  copy while the library page is not mounted. */
  documents: UserDocument[];
  /** Re-reads the document list after papers are filed by dragging them. */
  refreshDocuments: () => void;
  /** The trash, read here rather than on the library page: the shelf is a
   *  permanent row in the sidebar, which is on screen on every route, so its
   *  count has to be right when the library page is not mounted at all. */
  trash: TrashState;
  trashLoading: boolean;
  trashCount: number;
  refreshTrash: () => Promise<void>;
  /** Collections the reader has folded up, remembered per user. */
  collapsed: ReadonlySet<string>;
  toggleCollapsed: (path: string) => void;
  expandTo: (path: string) => void;
  /** Papers being dragged out of the library list right now, so the tree can
   *  say what a drop would do before the drop happens. */
  draggedDocIds: readonly string[];
  setDraggedDocIds: (ids: readonly string[]) => void;
  /** A collection somebody asked to organize, from wherever collections are
   *  handled: the tree in the rail, the breadcrumb above the list. The
   *  library page owns the organizer itself, so the ask travels here and is
   *  picked up there. The token makes asking twice for the same collection
   *  two asks rather than one. */
  organizeRequest: { collection: string; token: number } | null;
  requestOrganize: (collection: string) => void;
  clearOrganizeRequest: () => void;
}

const LibraryScopeContext = createContext<LibraryScopeValue | null>(null);

// eslint-disable-next-line react-refresh/only-export-components
export function useLibraryScope(): LibraryScopeValue {
  const value = useContext(LibraryScopeContext);
  if (!value) throw new Error("useLibraryScope must be used inside a LibraryScopeProvider");
  return value;
}

interface ProviderProps {
  /** Whether there is a signed-in, approved reader to read a library for. The
   *  provider wraps the whole app, signed-out pages included, and the endpoints
   *  below answer 401 to anyone else, which `authFetch` turns into the
   *  session-expired modal. So nothing is fetched until there is somebody to
   *  fetch it for. */
  enabled: boolean;
  collections: string[];
  collectionDetails: CollectionDetail[];
  collectionFolders: CollectionFolder[];
  sharedCollections: SharedCollection[];
  /** The shell's document list, standing in for the library page's until it
   *  mounts; otherwise the tree would read "0" beside every collection for
   *  anyone who opens the app somewhere other than the library. */
  documents: UserDocument[];
  onCollectionsChange: () => void;
  children: ReactNode;
}

export function LibraryScopeProvider({
  enabled, collections, collectionDetails, collectionFolders, sharedCollections, documents,
  onCollectionsChange, children,
}: ProviderProps) {
  const [scope, setScopeState] = useState(SCOPE_ALL);
  const [organizeRequest, setOrganizeRequest] = useState<{ collection: string; token: number } | null>(null);
  const [draggedDocIds, setDraggedDocIds] = useState<readonly string[]>([]);
  const [published, setPublished] = useState<PublishedLibrary | null>(null);

  // The trash. One copy for the whole app: the sidebar's row, the shelf the
  // library page renders and the count above it are all this.
  const [trash, setTrash] = useState<TrashState>(EMPTY_TRASH);
  const [trashLoading, setTrashLoading] = useState(true);

  const refreshTrash = useCallback(async () => {
    if (!enabled) return;
    setTrashLoading(true);
    try {
      setTrash(await fetchTrash());
    } catch {
      // A shelf that failed to load reads as empty rather than as an error:
      // nothing else on screen depends on it, and the papers are not lost.
      setTrash(EMPTY_TRASH);
    } finally {
      setTrashLoading(false);
    }
  }, [enabled]);

  useEffect(() => {
    if (!enabled) { setTrashLoading(false); return; }
    // The shelf is a row in the rail, not part of the first screen.
    return afterBoot(() => { void refreshTrash(); });
  }, [enabled, refreshTrash]);

  // Folded-up collections. Fetched once for the whole app rather than per tree:
  // the rail and the phone sheet both draw the same tree, and two copies of
  // this would fold out of step and race each other's saves.
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(() => new Set());
  useEffect(() => {
    if (!enabled) return;
    let live = true;
    fetchCollapsedCollections()
      .then((paths) => { if (live) setCollapsed(new Set(paths)); })
      .catch(() => {});
    return () => { live = false; };
  }, [enabled]);

  const toggleCollapsed = useCallback((path: string) => {
    setCollapsed((current) => {
      const next = new Set(current);
      if (next.has(path)) next.delete(path); else next.add(path);
      void saveCollapsedCollections([...next]);
      return next;
    });
  }, []);

  /** Unfolds the way down to a collection, so selecting one that is inside a
   *  fold does not leave it hidden. */
  const expandTo = useCallback((path: string) => {
    setCollapsed((current) => {
      const hiding = [...current].filter((p) => p !== path && isInCollection(path, p));
      if (hiding.length === 0) return current;
      const next = new Set(current);
      for (const p of hiding) next.delete(p);
      void saveCollapsedCollections([...next]);
      return next;
    });
  }, []);

  const requestOrganize = useCallback((collection: string) => {
    setOrganizeRequest({ collection, token: Date.now() });
  }, []);
  const clearOrganizeRequest = useCallback(() => setOrganizeRequest(null), []);

  // ── The shelf in the address ─────────────────────────────────
  // On /library and /library/doc/<id> the shelf is in the query string
  // (?shelf=unfiled, ?collection=Thesis), so every shelf can be linked to and
  // Back steps between them. Off those routes the scope is remembered here, so
  // the library opens on the shelf it was left on.
  //
  // Read from window.location rather than the rendered location: the library
  // page rewrites its own address in effects (a share-sheet link, a bootstrap
  // action) that run before this one, and a stale copy would put back what it
  // just took out.
  const navigate = useNavigate();
  const location = useLocation();
  const navigationType = useNavigationType();
  const scopeRef = useRef(scope);
  scopeRef.current = scope;

  const setScope = useCallback((next: string, options?: { replace?: boolean }) => {
    setScopeState(next);
    if (isOwnCollectionScope(next)) expandTo(next);
    const { pathname, search, hash } = window.location;
    if (!isLibraryListPath(pathname)) return;
    if ((scopeFromSearch(search) ?? SCOPE_ALL) === next) return;
    navigate(`${pathname}${searchWithScope(search, next)}${hash}`, { replace: options?.replace });
  }, [expandTo, navigate]);

  useEffect(() => {
    if (!isLibraryListPath(location.pathname)) return;
    const fromUrl = scopeFromSearch(location.search);
    if (fromUrl !== null) {
      setScopeState(fromUrl);
      if (isOwnCollectionScope(fromUrl)) expandTo(fromUrl);
      return;
    }
    // Back or Forward to an address with no shelf in it: the whole library.
    if (navigationType === "POP") { setScopeState(SCOPE_ALL); return; }
    // Anything else that arrives without one (the Library tab, a link to
    // /library, opening a paper) stays on the remembered shelf and writes it
    // into the address, so a reload or a Back lands on it too.
    const current = scopeRef.current;
    if (current === SCOPE_ALL) return;
    const { pathname, search, hash } = window.location;
    if (!isLibraryListPath(pathname) || scopeFromSearch(search) !== null) return;
    const state = (window.history.state as { usr?: unknown } | null)?.usr ?? null;
    navigate(`${pathname}${searchWithScope(search, current)}${hash}`, { replace: true, state });
  }, [location.key, location.pathname, location.search, navigationType, navigate, expandTo]);

  // The phone's tab bar is mounted outside this provider. A second tap on an
  // already-scrolled-to-top Library tab asks, by event, to go back to the root
  // of the tab, the way every phone app's tab bar pops to its first screen.
  useEffect(() => {
    const toRoot = () => setScope(SCOPE_ALL);
    window.addEventListener("library:scope-root", toRoot);
    return () => window.removeEventListener("library:scope-root", toRoot);
  }, [setScope]);

  // The library page hands its list over on every change. Held in a ref as well
  // so the publish callback stays stable: it is a dependency of an effect on the
  // library page, and a new identity each render would re-run it forever.
  const publishedRef = useRef<PublishedLibrary | null>(null);
  const publishLibrary = useCallback((next: PublishedLibrary | null) => {
    const previous = publishedRef.current;
    if (previous && next
      && previous.documents === next.documents
      && previous.refreshDocuments === next.refreshDocuments) return;
    publishedRef.current = next;
    setPublished(next);
  }, []);

  const value = useMemo<LibraryScopeValue>(() => ({
    scope, setScope,
    collections, collectionDetails, collectionFolders, sharedCollections,
    refreshCollections: onCollectionsChange,
    documents: published?.documents ?? documents,
    refreshDocuments: published?.refreshDocuments ?? onCollectionsChange,
    trash, trashLoading, trashCount: trash.documents.length, refreshTrash,
    collapsed, toggleCollapsed, expandTo,
    draggedDocIds, setDraggedDocIds,
    organizeRequest, requestOrganize, clearOrganizeRequest,
  }), [
    scope, setScope, collections, collectionDetails, collectionFolders, sharedCollections,
    onCollectionsChange, documents, published, trash, trashLoading, refreshTrash,
    collapsed, toggleCollapsed, expandTo, draggedDocIds,
    organizeRequest, requestOrganize, clearOrganizeRequest,
  ]);

  return (
    <LibraryScopeContext.Provider value={value}>
      <PublishContext.Provider value={publishLibrary}>
        {children}
      </PublishContext.Provider>
    </LibraryScopeContext.Provider>
  );
}

interface PublishedLibrary {
  documents: UserDocument[];
  refreshDocuments: () => void;
}

const PublishContext = createContext<((next: PublishedLibrary | null) => void) | null>(null);

/**
 * Publishes the library page's own view of the library (its document list and
 * how to re-read it) to the collection tree in the sidebar, for as long as the
 * page is mounted. Unpublished on unmount, so the tree falls back to the shell's
 * copy rather than freezing on a list nothing refreshes.
 */
// eslint-disable-next-line react-refresh/only-export-components
export function usePublishLibrary(data: PublishedLibrary): void {
  const publish = useContext(PublishContext);
  const { documents, refreshDocuments } = data;
  useEffect(() => {
    publish?.({ documents, refreshDocuments });
  }, [publish, documents, refreshDocuments]);
  useEffect(() => () => publish?.(null), [publish]);
}
