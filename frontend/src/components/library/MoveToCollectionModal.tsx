import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useMobileSheet } from "../../hooks/useMobileSheet";
import { createPortal } from "react-dom";
import { setDocumentCollections } from "../../lib/sharing";
import { getCollectionColor } from "../../lib/collectionColors";
import { buildCollectionTree, collectionLabel } from "../../lib/collectionTree";
import {
  initialTicks, nextTick, planCollectionUpdates, unfiledTick, type Tick,
} from "../../lib/collectionMembership";
import { IconFolder, IconX } from "./icons";

interface MoveToCollectionModalProps {
  docId?: string;
  docIds?: string[];
  docTitle: string;
  /** The collections each paper is in now (see filingsOf), one entry per
   *  paper in the order of `docIds` (or just `docId`'s). */
  memberships: string[][];
  /** The paper's primary collection, for the shared-collection warning. */
  currentCollection?: string;
  collections: string[];
  /** Number of people the current collection is shared with, if any. Moving a
   *  paper out of a shared collection removes their access to it, and that is
   *  worth saying before it happens rather than after. */
  currentCollectionSharedWith?: number;
  onClose: () => void;
  onMoved: () => void;
}

const checkIcon = (
  <svg className="move-collection-dialog__item-check" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <polyline points="20 6 9 17 4 12" />
  </svg>
);
const mixedIcon = (
  <svg className="move-collection-dialog__item-check" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" aria-hidden="true">
    <line x1="6" y1="12" x2="18" y2="12" />
  </svg>
);

function ariaChecked(tick: Tick | undefined): boolean | "mixed" {
  return tick === "mixed" ? "mixed" : tick === "on";
}

/**
 * Which collections a paper, or a selection of papers, is in. Each row is a
 * checkbox; with several papers selected a row some of them are in shows a
 * partial tick, and leaving it alone leaves each paper as it was.
 */
export default function MoveToCollectionModal({
  docId,
  docIds,
  docTitle,
  memberships,
  currentCollection = "",
  collections,
  currentCollectionSharedWith = 0,
  onClose,
  onMoved,
}: MoveToCollectionModalProps) {
  const ids = useMemo(() => docIds ?? (docId ? [docId] : []), [docId, docIds]);
  const [ticks, setTicks] = useState<Map<string, Tick>>(() => initialTicks(memberships));
  const [newName, setNewName] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  // On a phone this is a bottom sheet: focus stays inside it, and a swipe
  // down throws it away.
  const sheet = useMobileSheet({ onClose });
  const single = memberships.length === 1 ? memberships[0] : null;

  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); onClose(); }
    };
    // This modal is portalled to body, outside the paper pane. Capture Escape
    // here so the library-level shortcut cannot close the paper underneath it
    // in the same key event.
    document.addEventListener("keydown", handler, true);
    return () => document.removeEventListener("keydown", handler, true);
  }, [onClose]);

  // Collections to show, as a tree: every collection immediately followed by
  // the ones nested inside it, each stepped in from its parent. Existing
  // memberships stay visible so they can be toggled independently.
  const collectionNodes = useMemo(
    () => buildCollectionTree(collections, []),
    [collections],
  );
  const order = useMemo(() => collectionNodes.map((n) => n.path), [collectionNodes]);
  const unfiled = unfiledTick(memberships, ticks, order, newName);

  const handleMove = useCallback(async () => {
    const updates = planCollectionUpdates(ids, memberships, ticks, order, newName);
    if (updates.length === 0) { onClose(); return; }
    setSaving(true);
    setError(null);
    try {
      for (const update of updates) {
        const result = await setDocumentCollections(update.ids, update.paths);
        if (!result.ok) { setError(result.error); onMoved(); return; }
      }
      onMoved();
      onClose();
    } catch {
      setError("Couldn't reach the server. Check your connection.");
    } finally {
      setSaving(false);
    }
  }, [ids, memberships, ticks, order, newName, onMoved, onClose]);

  const toggle = (path: string) => {
    setTicks((current) => new Map(current).set(path, nextTick(current.get(path))));
    setError(null);
  };
  const clearAll = () => {
    setTicks((current) => new Map([...current.keys()].map((path) => [path, "off" as Tick])));
    setNewName("");
    setError(null);
  };

  const canMove = !saving;

  return createPortal(
    <div className="move-collection-backdrop" onClick={onClose}>
      <div
        ref={sheet.ref}
        className="move-collection-dialog"
        onClick={(e) => e.stopPropagation()}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label={ids.length > 1 ? `Add ${ids.length} papers to collections` : "Add paper to collections"}
      >
        {sheet.isPhone && <div className="sheet-grab" data-sheet-handle aria-hidden="true" />}
        <div className="move-collection-dialog__header">
          <h3>Add to collections</h3>
          <button className="move-collection-dialog__close" onClick={onClose} aria-label="Close">
            <IconX />
          </button>
        </div>

        <p className="move-collection-dialog__doc-name" title={docTitle}>{docTitle}</p>

        {single && single.length > 0 && (
          <div className="move-collection-dialog__current">
            <span className="move-collection-dialog__current-label">Currently in:</span>
            {single.map((path) => {
              const color = getCollectionColor(path, collections);
              return <span key={path} className="move-collection-dialog__current-badge" style={{ "--col": color.solid, "--col-bg": color.muted } as React.CSSProperties} title={path}><IconFolder /> {path}</span>;
            })}
          </div>
        )}

        {/* Removing the last shared membership may revoke collaborator access. */}
        {currentCollection && currentCollectionSharedWith > 0 && (
          <p className="move-collection-dialog__warning" role="status">
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
              <line x1="12" y1="9" x2="12" y2="13" /><line x1="12" y1="17" x2="12.01" y2="17" />
            </svg>
            <span>
              “{collectionLabel(currentCollection)}” is shared with {currentCollectionSharedWith}{" "}
              {currentCollectionSharedWith === 1 ? "person" : "people"}. Moving this
            paper from that collection may remove their access to it.
            </span>
          </p>
        )}

        <div className="move-collection-dialog__list" role="group" aria-label="Collections">
          {collectionNodes.map((node) => {
            const col = node.path;
            const cc = getCollectionColor(col, collections);
            const tick = ticks.get(col);
            return (
              <button
                key={col}
                type="button"
                role="checkbox"
                aria-checked={ariaChecked(tick)}
                className={`move-collection-dialog__item${tick === "on" ? " move-collection-dialog__item--selected" : tick === "mixed" ? " move-collection-dialog__item--mixed" : ""}`}
                style={{
                  "--col": cc.solid,
                  "--col-bg": cc.muted,
                  paddingLeft: `${10 + node.depth * 16}px`,
                } as React.CSSProperties}
                title={tick === "mixed" ? `${col} (some of the selected papers)` : col}
                onClick={() => toggle(col)}
              >
                <IconFolder />
                <span className="move-collection-dialog__item-name">{node.label}</span>
                {tick === "on" ? checkIcon : tick === "mixed" ? mixedIcon : null}
              </button>
            );
          })}

          <button
            type="button"
            role="checkbox"
            aria-checked={ariaChecked(unfiled)}
            className={`move-collection-dialog__item move-collection-dialog__item--uncategorized${unfiled === "on" ? " move-collection-dialog__item--selected" : unfiled === "mixed" ? " move-collection-dialog__item--mixed" : ""}`}
            title="In no collection"
            onClick={clearAll}
          >
            <IconFolder />
            <span className="move-collection-dialog__item-name">Unfiled</span>
            {unfiled === "on" ? checkIcon : unfiled === "mixed" ? mixedIcon : null}
          </button>
        </div>

        {/* New collection name input */}
        <div className="move-collection-dialog__new">
          <label className="move-collection-dialog__new-label" htmlFor="move-collection-new-input">
            Or add a new collection:
          </label>
          {/* Typing a path files the paper into a nested collection, creating
              whichever levels do not exist yet — the same thing the library's
              "New collection inside" does, without leaving the dialog. */}
          <p className="move-collection-dialog__new-hint">
            Use “/” to nest, e.g. <code>Thesis/Related Work</code>.
          </p>
          <input
            ref={inputRef}
            id="move-collection-new-input"
            type="text"
            className="move-collection-dialog__input"
            placeholder="New collection name"
            value={newName}
            maxLength={100}
            onChange={(e) => { setNewName(e.target.value); setError(null); }}
            onKeyDown={(e) => { if (e.key === "Enter" && canMove) handleMove(); }}
            autoComplete="off"
          />
        </div>

        {error && <p className="move-collection-dialog__error" role="alert">{error}</p>}

        <div className="move-collection-dialog__actions">
          <button className="move-collection-dialog__btn move-collection-dialog__btn--cancel" onClick={onClose}>
            Cancel
          </button>
          <button
            className="move-collection-dialog__btn move-collection-dialog__btn--move"
            disabled={!canMove}
            onClick={handleMove}
          >
            {saving ? (
            <><span className="spinner spinner--sm" style={{ width: 11, height: 11 }} /> Saving…</>
            ) : "Save"}
          </button>
        </div>
      </div>
    </div>,
    document.body
  );
}
