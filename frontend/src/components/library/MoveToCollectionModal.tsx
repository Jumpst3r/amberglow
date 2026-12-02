import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useMobileSheet } from "../../hooks/useMobileSheet";
import { createPortal } from "react-dom";
import { setDocumentCollections } from "../../lib/sharing";
import { getCollectionColor } from "../../lib/collectionColors";
import { buildCollectionTree, collectionLabel } from "../../lib/collectionTree";
import { IconFolder, IconX } from "./icons";

interface MoveToCollectionModalProps {
  docId?: string;
  docIds?: string[];
  docTitle: string;
  currentCollection: string;
  currentCollections?: string[];
  collections: string[];
  /** Number of people the current collection is shared with, if any. Moving a
   *  paper out of a shared collection removes their access to it, and that is
   *  worth saying before it happens rather than after. */
  currentCollectionSharedWith?: number;
  onClose: () => void;
  onMoved: () => void;
}

export default function MoveToCollectionModal({
  docId,
  docIds,
  docTitle,
  currentCollection,
  currentCollections = [],
  collections,
  currentCollectionSharedWith = 0,
  onClose,
  onMoved,
}: MoveToCollectionModalProps) {
  const initialCollections = currentCollections.length > 0 ? currentCollections : (currentCollection ? [currentCollection] : []);
  const [selected, setSelected] = useState<Set<string>>(() => new Set(initialCollections));
  const [newName, setNewName] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  // On a phone this is a bottom sheet: focus stays inside it, and a swipe
  // down throws it away.
  const sheet = useMobileSheet({ onClose });

  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key === "Escape") { e.preventDefault(); onClose(); }
    };
    // This modal is portalled to body, outside the paper pane. Capture Escape
    // here so the library-level shortcut cannot close the paper underneath it
    // in the same key event.
    document.addEventListener("keydown", handler, true);
    return () => document.removeEventListener("keydown", handler, true);
  }, [onClose]);

  const handleMove = useCallback(async () => {
    const paths = [...selected];
    if (newName.trim() && !paths.includes(newName.trim())) paths.push(newName.trim());
    if (paths.length === initialCollections.length && paths.every((path) => initialCollections.includes(path)) && !newName.trim()) { onClose(); return; }
    setSaving(true);
    setError(null);
    try {
      const ids = docIds ?? (docId ? [docId] : []);
      const result = await setDocumentCollections(ids, paths);
      if (!result.ok) { setError(result.error); return; }
      onMoved();
      onClose();
    } catch {
      setError("Couldn't reach the server. Check your connection.");
    } finally {
      setSaving(false);
    }
  }, [docId, docIds, selected, newName, initialCollections, onMoved, onClose]);

  // Collections to show, as a tree: every collection immediately followed by
  // the ones nested inside it, each stepped in from its parent. Existing
  // memberships stay visible so they can be toggled independently.
  const collectionNodes = useMemo(
    () => buildCollectionTree(collections, []),
    [collections],
  );

  // Pre-compute current collection color for the badge
  const canMove = !saving && (newName.trim() !== "" || selected.size > 0 || initialCollections.length > 0);

  return createPortal(
    <div className="move-collection-backdrop" onClick={onClose}>
      <div
        ref={sheet.ref}
        className="move-collection-dialog"
        onClick={(e) => e.stopPropagation()}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label="Add paper to collections"
      >
        {sheet.isPhone && <div className="sheet-grab" data-sheet-handle aria-hidden="true" />}
        {/* Header */}
        <div className="move-collection-dialog__header">
          <h3>Add to collections</h3>
          <button className="move-collection-dialog__close" onClick={onClose} aria-label="Close">
            <IconX />
          </button>
        </div>

        {/* Document title */}
        <p className="move-collection-dialog__doc-name" title={docTitle}>{docTitle}</p>

        {/* Current collection */}
        {initialCollections.length > 0 && (
          <div className="move-collection-dialog__current">
            <span className="move-collection-dialog__current-label">Currently in:</span>
            {initialCollections.map((path) => {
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

        {/* Collection list */}
        <div className="move-collection-dialog__list" role="listbox" aria-label="Available collections">
          {collectionNodes.map((node) => {
            const col = node.path;
            const cc = getCollectionColor(col, collections);
            const isSelected = selected.has(col) && newName.trim() === "";
            return (
              <button
                key={col}
                role="option"
                aria-selected={isSelected}
                className={`move-collection-dialog__item${isSelected ? " move-collection-dialog__item--selected" : ""}`}
                style={{
                  "--col": cc.solid,
                  "--col-bg": cc.muted,
                  paddingLeft: `${10 + node.depth * 16}px`,
                } as React.CSSProperties}
                title={col}
                onClick={() => { setSelected((current) => { const next = new Set(current); if (next.has(col)) next.delete(col); else next.add(col); return next; }); setNewName(""); setError(null); }}
              >
                <IconFolder />
                <span className="move-collection-dialog__item-name">{node.label}</span>
                {isSelected && (
                  <svg className="move-collection-dialog__item-check" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <polyline points="20 6 9 17 4 12" />
                  </svg>
                )}
              </button>
            );
          })}

          <button
            role="option"
            aria-selected={selected.size === 0 && newName.trim() === ""}
            className={`move-collection-dialog__item move-collection-dialog__item--uncategorized${selected.size === 0 && newName.trim() === "" ? " move-collection-dialog__item--selected" : ""}`}
            onClick={() => { setSelected(new Set()); setNewName(""); setError(null); }}
          >
            <IconFolder />
            <span className="move-collection-dialog__item-name">Uncategorized</span>
            {selected.size === 0 && !newName.trim() && <svg className="move-collection-dialog__item-check" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12" /></svg>}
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
            placeholder="New collection name, or Parent/Child…"
            value={newName}
            maxLength={100}
            onChange={(e) => { setNewName(e.target.value); setError(null); }}
            onKeyDown={(e) => { if (e.key === "Enter" && canMove) handleMove(); }}
            autoComplete="off"
          />
        </div>

        {error && <p className="move-collection-dialog__error" role="alert">{error}</p>}

        {/* Actions */}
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
