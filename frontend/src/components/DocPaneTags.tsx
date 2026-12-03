import { useState, useRef, useEffect } from "react";
import { authFetch } from "../lib/authFetch";
import { IconTrash } from "./library/icons";

interface Tag {
  id: string;
  name: string;
  color: string;
}

interface Props {
  docId: string;
  tags: Tag[];
  allTags: Tag[];
  onChanged: () => void;
  onAllTagsChanged?: () => void;
}

export default function DocPaneTags({ docId, tags, allTags, onChanged, onAllTagsChanged }: Props) {
  const [showDropdown, setShowDropdown] = useState(false);
  const [newTagName, setNewTagName] = useState("");
  // Deleting a tag removes it from every paper, so it asks first — inline, in
  // the dropdown's own style, rather than with an OS-level window.confirm().
  const [pendingDelete, setPendingDelete] = useState<Tag | null>(null);
  const [deleting, setDeleting] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);
  const dropdownRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (showDropdown) inputRef.current?.focus();
  }, [showDropdown]);

  // Close dropdown on outside click
  useEffect(() => {
    if (!showDropdown) return;
    const handler = (e: MouseEvent) => {
      if (dropdownRef.current && !dropdownRef.current.contains(e.target as Node)) {
        setShowDropdown(false);
        setNewTagName("");
        setPendingDelete(null);
      }
    };
    document.addEventListener("mousedown", handler);
    return () => document.removeEventListener("mousedown", handler);
  }, [showDropdown]);

  const tagIds = tags.map((t) => t.id);
  const availableTags = allTags.filter((t) => !tagIds.includes(t.id));
  const filtered = newTagName
    ? availableTags.filter((t) => t.name.toLowerCase().includes(newTagName.toLowerCase()))
    : availableTags;
  const exactMatch = allTags.some((t) => t.name.toLowerCase() === newTagName.trim().toLowerCase());

  const setTags = async (newTagIds: string[]) => {
    await authFetch(`/api/user/documents/${docId}/tags`, {
      method: "PUT",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ tag_ids: newTagIds }),
    });
    onChanged();
  };

  const addExistingTag = (tagId: string) => {
    setTags([...tagIds, tagId]);
    setShowDropdown(false);
    setNewTagName("");
  };

  const removeTag = (tagId: string) => {
    setTags(tagIds.filter((id) => id !== tagId));
  };

  const deleteTag = async (tag: Tag) => {
    setDeleting(true);
    let ok = false;
    try {
      const res = await authFetch(`/api/user/tags/${encodeURIComponent(tag.id)}`, {
        method: "DELETE",
        credentials: "include",
      });
      ok = res.ok;
    } catch {
      ok = false;
    } finally {
      setDeleting(false);
    }
    if (!ok) return;
    setPendingDelete(null);
    setShowDropdown(false);
    setNewTagName("");
    onChanged();
    onAllTagsChanged?.();
  };

  const createAndAdd = async () => {
    const name = newTagName.trim();
    if (!name) return;
    const res = await authFetch("/api/user/tags", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, color: "" }),
    });
    if (!res.ok) return;
    const tag: Tag = await res.json();
    setTags([...tagIds, tag.id]);
    setShowDropdown(false);
    setNewTagName("");
  };

  return (
    <div className="doc-pane-tags">
      {tags.map((t) => (
        <span key={t.id} className="doc-pane-tag-chip">
          {t.name}
          <button
            className="doc-pane-tag-chip__remove"
            onClick={(e) => { e.stopPropagation(); removeTag(t.id); }}
            aria-label={`Remove tag ${t.name}`}
          >
            &times;
          </button>
        </span>
      ))}
      <div className="doc-pane-tag-add-wrapper" ref={dropdownRef}>
        <button
          className="doc-pane-tag-add-btn"
          onClick={() => { setShowDropdown((o) => !o); setPendingDelete(null); }}
          title="Add tag"
        >
          + Tag
        </button>
        {showDropdown && pendingDelete && (
          <div
            className="doc-pane-tag-dropdown doc-pane-tag-dropdown--confirm"
            role="alertdialog"
            aria-labelledby="doc-pane-tag-confirm-text"
            onKeyDown={(e) => {
              if (e.key === "Escape") { e.stopPropagation(); setPendingDelete(null); }
            }}
          >
            <p id="doc-pane-tag-confirm-text" className="doc-pane-tag-confirm__text">
              Delete the <strong>&ldquo;{pendingDelete.name}&rdquo;</strong> tag? It is removed from every paper in your library.
            </p>
            <div className="doc-pane-tag-confirm__actions">
              <button
                type="button"
                className="doc-pane-overflow-confirm-btn"
                onClick={() => setPendingDelete(null)}
                autoFocus
              >
                Cancel
              </button>
              <button
                type="button"
                className="doc-pane-overflow-confirm-btn doc-pane-overflow-confirm-btn--danger"
                onClick={() => void deleteTag(pendingDelete)}
                disabled={deleting}
              >
                {deleting ? "Deleting…" : "Delete tag"}
              </button>
            </div>
          </div>
        )}
        {showDropdown && !pendingDelete && (
          <div className="doc-pane-tag-dropdown">
            <input
              ref={inputRef}
              className="doc-pane-tag-dropdown__input"
              value={newTagName}
              onChange={(e) => setNewTagName(e.target.value)}
              placeholder="Search or create…"
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  if (filtered.length === 1) {
                    addExistingTag(filtered[0].id);
                  } else if (!exactMatch && newTagName.trim()) {
                    createAndAdd();
                  }
                }
                if (e.key === "Escape") {
                  setShowDropdown(false);
                  setNewTagName("");
                }
                e.stopPropagation();
              }}
            />
            <div className="doc-pane-tag-dropdown__list">
              {filtered.map((t) => (
                <div key={t.id} className="doc-pane-tag-dropdown__row">
                  <button className="doc-pane-tag-dropdown__item" onClick={() => addExistingTag(t.id)}>
                    {t.name}
                  </button>
                  <button
                    type="button"
                    className="doc-pane-tag-dropdown__delete"
                    onClick={(e) => { e.stopPropagation(); setPendingDelete(t); }}
                    aria-label={`Delete tag ${t.name}`}
                    title={`Delete tag ${t.name}`}
                  >
                    <IconTrash />
                  </button>
                </div>
              ))}
              {!exactMatch && newTagName.trim() && (
                <button
                  className="doc-pane-tag-dropdown__item doc-pane-tag-dropdown__item--create"
                  onClick={createAndAdd}
                >
                  Create &ldquo;{newTagName.trim()}&rdquo;
                </button>
              )}
              {filtered.length === 0 && !newTagName.trim() && (
                <div className="doc-pane-tag-dropdown__empty">Type to create a new tag</div>
              )}
            </div>
            {allTags.length > 0 && (
              <div className="doc-pane-tag-dropdown__manage">
                <span className="doc-pane-tag-dropdown__manage-label">Delete a tag</span>
                {allTags
                  .filter((t) => !filtered.some((available) => available.id === t.id))
                  .map((t) => (
                    <button
                      key={t.id}
                      type="button"
                      className="doc-pane-tag-dropdown__manage-item"
                      onClick={() => setPendingDelete(t)}
                    >
                      <span>{t.name}</span><IconTrash />
                    </button>
                  ))}
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
