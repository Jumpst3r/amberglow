import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { useLibraryScope } from "../../hooks/LibraryScopeContext";
import {
  SCOPE_ARCHIVE, SCOPE_READ_LATER, SCOPE_TRASH, SCOPE_UNCATEGORIZED, isOwnCollectionScope,
} from "../../lib/libraryScope";
import {
  ancestorPaths, buildCollectionTree, collectionLabel, isInCollection,
} from "../../lib/collectionTree";
import { findSharedCollection, flattenSharedCollections, sharedDocumentTotal } from "../../lib/sharing";
import { getCollectionColor } from "../../lib/collectionColors";
import { useCollectionOps } from "./useCollectionOps";
import CollectionRowMenu, { CollectionMenuButton, type MenuAnchor } from "./CollectionRowMenu";
import ShareCollectionDialog from "./ShareCollectionDialog";
import { IconCheck, IconX } from "./icons";

/**
 * Which shelf the list is showing, above the list.
 *
 * The collections moved to the sidebar, and with them went the lit pill that
 * used to answer "where am I" — a rail can be hovered shut, and on a phone it is
 * a drawer. So the scope names itself here, over the rows it is scoping, with
 * its ancestors as the way back up and its own actions to hand. One line, and
 * only the one: the toolbar below it owns the filters.
 */

interface Props {
  /** How many rows the filters left, so the line can say "12 of 40" rather than
   *  making the reader look for the count somewhere else. */
  filteredCount: number;
  /** Phone only: the list's sort order, as a button that opens the sort and
   *  filter sheet. A phone has no column heads, so without it the order the
   *  list is in was said nowhere on screen. */
  sortLabel?: string;
  /** Phone: the shelf's name is the screen's title on every shelf (Trash
   *  included), and the shelf's own menu lives in the header's ⋯. */
  phone?: boolean;
}

export default function ScopeBreadcrumb({ filteredCount, sortLabel, phone = sortLabel !== undefined }: Props) {
  const {
    scope, setScope, collections, collectionDetails, sharedCollections, documents, trashCount,
    refreshCollections,
  } = useLibraryScope();
  const ops = useCollectionOps();
  const [menuAnchor, setMenuAnchor] = useState<MenuAnchor | null>(null);
  const [renaming, setRenaming] = useState<string | null>(null);
  // The draft name of a collection being made inside this one. Composed here
  // rather than handed to the sidebar: the reader asked for it from this line,
  // and the rail may be hovered shut or, on a phone, not on screen at all.
  const [composing, setComposing] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [sharing, setSharing] = useState(false);
  const inputRef = useRef<HTMLInputElement | null>(null);

  // Phone: the header's ⋯ asks for this shelf's menu (one ⋯ on screen, not
  // two stacked). The menu is a sheet there and needs no real anchor.
  useEffect(() => {
    if (!phone) return;
    const open = () => setMenuAnchor({ top: 0, left: 0 });
    window.addEventListener("library:collection-menu", open);
    return () => window.removeEventListener("library:collection-menu", open);
  }, [phone]);

  const tree = useMemo(
    () => buildCollectionTree(collections, documents, collectionDetails),
    [collections, documents, collectionDetails],
  );
  const node = useMemo(
    () => (isOwnCollectionScope(scope) ? tree.find((n) => n.path === scope) : undefined),
    [tree, scope],
  );

  const submitRename = useCallback(async () => {
    if (renaming === null || !node) return;
    setSaving(true);
    const problem = await ops.rename(node.path, renaming);
    setSaving(false);
    if (problem) { setError(problem); return; }
    setRenaming(null);
  }, [renaming, node, ops]);

  const submitCompose = useCallback(async () => {
    if (composing === null || !node) return;
    setSaving(true);
    const problem = await ops.create(composing, node.path);
    setSaving(false);
    if (problem) { setError(problem); return; }
    setComposing(null);
  }, [composing, node, ops]);

  // What the line says, and how many papers are behind it.
  const { label, total, color } = useMemo(() => {
    if (node) {
      return {
        label: node.label,
        total: node.count,
        color: getCollectionColor(node.path, collections).solid,
      };
    }
    if (scope === SCOPE_READ_LATER) {
      return { label: "Read later", total: documents.filter((d) => d.read_later).length, color: undefined };
    }
    if (scope === SCOPE_UNCATEGORIZED) {
      return { label: "Unfiled", total: documents.filter((d) => !d.collection).length, color: undefined };
    }
    if (scope === SCOPE_TRASH) {
      return { label: "Trash", total: trashCount, color: undefined };
    }
    if (scope === SCOPE_ARCHIVE) {
      // Papers, like every other scope's count: those filed in an archived collection.
      const archived = tree.filter((n) => n.archived).map((n) => n.path);
      const total = documents.filter((d) => (d.collections?.length ? d.collections : (d.collection ? [d.collection] : []))
        .some((path) => archived.some((a) => isInCollection(path, a)))).length;
      return { label: "Archive", total, color: undefined };
    }
    if (scope.startsWith("shared:")) {
      const shared = findSharedCollection(sharedCollections, scope.replace("shared:", ""));
      return {
        label: shared?.name ?? "Shared collection",
        total: shared?.document_count ?? 0,
        color: shared
          ? getCollectionColor(shared.name, [...collections, ...flattenSharedCollections(sharedCollections).map(({ shared: s }) => s.name)]).solid
          : undefined,
      };
    }
    // The list merges the papers shared with the reader into this view, so the
    // total does too — otherwise it reads "15 of 12" with no filter on.
    return { label: "All papers", total: documents.length + sharedDocumentTotal(sharedCollections), color: undefined };
  }, [node, scope, collections, sharedCollections, documents, trashCount, tree]);

  const sharedBy = scope.startsWith("shared:")
    ? findSharedCollection(sharedCollections, scope.replace("shared:", ""))
    : undefined;
  const sharedWith = node?.detail?.member_count ?? 0;
  const nested = node ? tree.filter((n) => n.path !== node.path && isInCollection(n.path, node.path)).length : 0;

  // "12 of 40" only while the filters are actually cutting the shelf down.
  // The trash is listed by its own panel, not through the library's filters, so
  // the library's filtered count says nothing about it.
  // The shelf's name sits right beside the count, so the count drops the
  // noun: "All papers · 12", not "All papers 12 papers".
  const countLine = filteredCount === total || scope === SCOPE_TRASH
    ? String(total)
    : `${filteredCount} of ${total}`;

  return (
    <div className="lib-scopebar" style={color ? ({ "--scope-col": color } as CSSProperties) : undefined}>
      {/* Phone: the shelf's name is the screen's title, and the way to another
          shelf — a tap opens the collections screen, the way a phone's mail
          app switches mailboxes from its title. The crumbs are a desktop
          affordance; on a phone the collections screen is the way back up. */}
      {phone && renaming === null && (
        <button
          type="button"
          className="lib-scopebar__title"
          onClick={() => window.dispatchEvent(new Event("mobilemenu:collections"))}
          aria-label={`${label}. Switch collection`}
          aria-haspopup="dialog"
        >
          {color && <span className="lib-scopebar__dot" aria-hidden="true" />}
          <span className="lib-scopebar__title-text">{label}</span>
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M6 9l6 6 6-6" /></svg>
        </button>
      )}
      <nav className={`lib-scopebar__crumbs${phone && renaming === null ? " lib-scopebar__crumbs--phone-hidden" : ""}`} aria-label="Collection">
        <button
          type="button"
          className="lib-scopebar__crumb lib-scopebar__crumb--root"
          onClick={() => setScope("")}
          disabled={scope === ""}
          aria-current={scope === "" ? "page" : undefined}
        >
          {/* At the root the sidebar's heading already says "Library"; the
              line names the shelf instead, the same words as its sidebar row. */}
          {scope === "" ? "All papers" : "Library"}
        </button>
        {node && ancestorPaths(node.path).map((path) => (
          <span key={path} className="lib-scopebar__crumb-wrap">
            <span className="lib-scopebar__sep" aria-hidden="true">/</span>
            <button
              type="button"
              className="lib-scopebar__crumb"
              onClick={() => setScope(path)}
              title={path}
            >
              {collectionLabel(path)}
            </button>
          </span>
        ))}
        {scope !== "" && (
          <span className="lib-scopebar__crumb-wrap">
            <span className="lib-scopebar__sep" aria-hidden="true">/</span>
            {renaming !== null && node ? (
              <form
                className="lib-scopebar__rename"
                onSubmit={(e) => { e.preventDefault(); void submitRename(); }}
              >
                <input
                  ref={inputRef}
                  className="lib-scopebar__rename-input"
                  value={renaming}
                  maxLength={100}
                  autoFocus
                  disabled={saving}
                  aria-label={`Rename ${node.label}`}
                  onChange={(e) => { setRenaming(e.target.value); setError(null); }}
                  onKeyDown={(e) => { if (e.key === "Escape") { e.preventDefault(); setRenaming(null); } }}
                />
                <button type="submit" className="lib-scopebar__rename-ok" disabled={saving || !renaming.trim()} aria-label="Save name">
                  <IconCheck />
                </button>
                <button type="button" className="lib-scopebar__rename-cancel" onClick={() => setRenaming(null)} aria-label="Cancel">
                  <IconX />
                </button>
                {error && <span className="lib-scopebar__error" role="alert">{error}</span>}
              </form>
            ) : (
              <h1 className="lib-scopebar__here" aria-current="page">
                {color && <span className="lib-scopebar__dot" aria-hidden="true" />}
                {label}
              </h1>
            )}
          </span>
        )}
      </nav>

      <span className="lib-scopebar__meta" aria-live="polite">
        {countLine}
        {/* The phone's line also carries the sort; the nested count and the
            sharing facts are said in the collections screen instead. */}
        {!phone && nested > 0 && ` · ${nested} nested`}
        {!phone && sharedWith > 0 && ` · shared with ${sharedWith}`}
        {!phone && sharedBy && ` · shared by ${sharedBy.owner_name}`}
      </span>

      {sortLabel && (
        <button
          type="button"
          className="lib-scopebar__sort"
          onClick={() => window.dispatchEvent(new Event("library:open-sort"))}
          aria-label={`Sorted by ${sortLabel}. Change sort order`}
        >
          {sortLabel}
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M7 15l5 5 5-5" /><path d="M7 9l5-5 5 5" /></svg>
        </button>
      )}

      {composing !== null && node && (
        <form
          className="lib-scopebar__compose"
          onSubmit={(e) => { e.preventDefault(); void submitCompose(); }}
        >
          <input
            className="lib-scopebar__rename-input"
            value={composing}
            maxLength={100}
            autoFocus
            disabled={saving}
            placeholder={`New collection in ${node.label}…`}
            aria-label={`New collection inside ${node.label}`}
            onChange={(e) => { setComposing(e.target.value); setError(null); }}
            onKeyDown={(e) => { if (e.key === "Escape") { e.preventDefault(); setComposing(null); } }}
          />
          <button type="submit" className="lib-scopebar__rename-ok" disabled={saving || !composing.trim()} aria-label="Create collection">
            <IconCheck />
          </button>
          <button type="button" className="lib-scopebar__rename-cancel" onClick={() => setComposing(null)} aria-label="Cancel">
            <IconX />
          </button>
          {error && <span className="lib-scopebar__error" role="alert">{error}</span>}
        </form>
      )}

      {node?.detail && !phone && (
        <div className="lib-scopebar__actions">
          {/* One control, not two. "New inside" used to sit here as well, which
              made three places on screen offer to create a collection — this
              menu, the rail's head, and that button — for a command a reader
              runs once in a session. The menu keeps it; the line keeps its
              menu. */}
          <CollectionMenuButton
            label={node.label}
            open={!!menuAnchor}
            onOpen={(anchor) => setMenuAnchor((current) => (current ? null : anchor))}
            tabIndex={0}
          />
        </div>
      )}

      {menuAnchor && node && (
        <CollectionRowMenu
          node={node}
          anchor={menuAnchor}
          onClose={() => setMenuAnchor(null)}
          onRename={() => { setMenuAnchor(null); setError(null); setRenaming(node.label); }}
          onNewInside={() => { setMenuAnchor(null); setError(null); setComposing(""); }}
          onShare={() => { setMenuAnchor(null); setSharing(true); }}
          onDone={() => {}}
        />
      )}

      {sharing && node?.detail && (
        <ShareCollectionDialog
          collectionId={node.detail.id}
          collectionName={node.label}
          nestedCount={nested}
          onClose={() => { setSharing(false); refreshCollections(); }}
        />
      )}
    </div>
  );
}
