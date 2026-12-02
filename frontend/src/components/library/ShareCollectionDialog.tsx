import { useCallback, useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { useMobileSheet } from "../../hooks/useMobileSheet";
import {
  createShareLink,
  listShareLinks,
  revokeShareLink,
  fetchMembers,
  removeMember,
  fetchSharedDocuments,
  type ShareLink,
  type Collaborator,
} from "../../lib/sharing";
import { avatarSrc } from "../../lib/avatar";

interface ShareCollectionDialogProps {
  collectionId: string;
  collectionName: string;
  /** How many collections are nested inside this one. A share reaches all of
   *  them, so the dialog says so before the link is made rather than after
   *  someone reads a paper the owner did not mean to hand over. */
  nestedCount?: number;
  onClose: () => void;
}

// The landing page fans out at most this many preview thumbnails; mirror the
// server-side cap so the picker can't promise more than will be shown.
const MAX_PREVIEW_DOCS = 6;

interface PickerDoc {
  id: string;
  title: string;
  year: string;
}

export default function ShareCollectionDialog({
  collectionId,
  collectionName,
  nestedCount = 0,
  onClose,
}: ShareCollectionDialogProps) {
  // On a phone this is a bottom sheet: focus stays inside it, and a swipe
  // down throws it away.
  const sheet = useMobileSheet({ onClose });
  const [permission, setPermission] = useState<"read" | "write">("read");
  const [note, setNote] = useState("");
  // Links expire 24 hours after creation by default; the owner can opt into a
  // link that lasts until it is revoked.
  const [neverExpires, setNeverExpires] = useState(false);
  const [docs, setDocs] = useState<PickerDoc[]>([]);
  const [selectedDocIds, setSelectedDocIds] = useState<string[]>([]);
  const [links, setLinks] = useState<ShareLink[]>([]);
  const [members, setMembers] = useState<Collaborator[]>([]);
  const [generatedUrl, setGeneratedUrl] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      onClose();
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [onClose]);

  const refresh = useCallback(() => {
    setLoading(true);
    Promise.all([listShareLinks(collectionId), fetchMembers(collectionId)])
      .then(([l, m]) => {
        setLinks(l);
        setMembers(m);
      })
      .finally(() => setLoading(false));
  }, [collectionId]);

  useEffect(() => {
    refresh();
  }, [refresh]);

  // Load the collection's papers so the owner can curate which ones appear as
  // preview thumbnails on the landing page.
  useEffect(() => {
    let cancelled = false;
    fetchSharedDocuments(collectionId).then((rows) => {
      if (cancelled) return;
      setDocs(
        (rows as Array<{ id: string; description?: string; file_name?: string; pub_year?: string }>).map((d) => ({
          id: d.id,
          title: d.description || d.file_name || "Untitled",
          year: d.pub_year || "",
        })),
      );
    });
    return () => {
      cancelled = true;
    };
  }, [collectionId]);

  function toggleDoc(id: string) {
    setSelectedDocIds((prev) => {
      if (prev.includes(id)) return prev.filter((x) => x !== id);
      if (prev.length >= MAX_PREVIEW_DOCS) return prev;
      return [...prev, id];
    });
  }

  async function handleGenerate() {
    const link = await createShareLink(collectionId, permission, {
      note: note.trim(),
      previewDocIds: selectedDocIds,
      neverExpires,
    });
    if (link) {
      setGeneratedUrl(link.url);
      setCopied(false);
      refresh();
    }
  }

  async function handleRevoke(linkId: string) {
    await revokeShareLink(linkId);
    refresh();
  }

  async function handleRemoveMember(userId: string) {
    await removeMember(collectionId, userId);
    refresh();
  }

  function handleCopy() {
    if (generatedUrl) {
      navigator.clipboard.writeText(generatedUrl);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    }
  }

  const activeLinks = links.filter((l) => !l.revoked);
  const revokedLinks = links.filter((l) => l.revoked);

  // Describes a link's expiry for the active-links list. Returns null for a
  // link that never expires (no expiry note is shown for those).
  function expiryStatus(link: ShareLink): { expired: boolean; label: string } | null {
    if (!link.expires_at) return null;
    const at = new Date(link.expires_at);
    const expired = at.getTime() <= Date.now();
    return {
      expired,
      label: expired
        ? `Expired ${at.toLocaleDateString()}`
        : `Expires ${at.toLocaleDateString()}`,
    };
  }

  // Portaled, like the add-to-collections dialog: opened from the sidebar, it
  // would otherwise be trapped in the sidebar's stacking context, and page-level
  // layers (the profile nudge, toasts) drew over its backdrop.
  return createPortal(
    <div className="share-dialog-backdrop" onClick={onClose}>
      <div
        ref={sheet.ref}
        tabIndex={-1}
        className="share-dialog"
        role="dialog"
        aria-modal="true"
        aria-label="Share collection"
        onClick={(e) => e.stopPropagation()}
      >
        {sheet.isPhone && <div className="sheet-grab" data-sheet-handle aria-hidden="true" />}
        <div className="share-dialog__header">
          <h3>Share "{collectionName}"</h3>
          <button className="share-dialog__close" onClick={onClose} aria-label="Close">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
              <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        </div>

        {/* What a share actually covers. Sharing is per collection, and a
            collection contains its sub-collections, so the scope of the link
            is wider than the name at the top of this dialog. */}
        <p className="share-dialog__scope" role="note">
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <circle cx="12" cy="12" r="10" /><line x1="12" y1="16" x2="12" y2="12" /><line x1="12" y1="8" x2="12.01" y2="8" />
          </svg>
          <span>
            {nestedCount > 0 ? (
              <>
                Sharing “{collectionName}” also shares the {nestedCount}{" "}
                {nestedCount === 1 ? "collection" : "collections"} nested inside it,
                and every paper in them.
              </>
            ) : (
              <>
                Whoever opens this link sees every paper in “{collectionName}”, including
                any collection you nest inside it later.
              </>
            )}
          </span>
        </p>

        {/* Generate new link */}
        <div className="share-dialog__section">
          <label className="share-dialog__label">Create a share link</label>
          <div className="share-dialog__perm-row">
            <button
              className={`share-dialog__perm-btn${permission === "read" ? " share-dialog__perm-btn--active" : ""}`}
              onClick={() => setPermission("read")}
            >
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z"/><circle cx="12" cy="12" r="3"/></svg>
              Read only
            </button>
            <button
              className={`share-dialog__perm-btn${permission === "write" ? " share-dialog__perm-btn--active" : ""}`}
              onClick={() => setPermission("write")}
            >
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="M12 20h9"/><path d="M16.5 3.5a2.121 2.121 0 0 1 3 3L7 19l-4 1 1-4L16.5 3.5z"/></svg>
              Read &amp; Write
            </button>
          </div>

          {/* Optional note shown on the landing page */}
          <label className="share-dialog__sub-label" htmlFor="share-note">
            Note <span className="share-dialog__optional">optional</span>
          </label>
          <textarea
            id="share-note"
            className="share-dialog__note-input"
            placeholder="Add a note for whoever opens this link…"
            value={note}
            maxLength={500}
            rows={2}
            onChange={(e) => setNote(e.target.value)}
          />

          {/* Optional curated preview thumbnails */}
          {docs.length > 0 && (
            <>
              <label className="share-dialog__sub-label">
                Preview papers <span className="share-dialog__optional">optional</span>
                <span className="share-dialog__picker-count">
                  {selectedDocIds.length > 0
                    ? `${selectedDocIds.length}/${MAX_PREVIEW_DOCS} selected`
                    : "defaults to most recent"}
                </span>
              </label>
              <div className="share-dialog__picker">
                {docs.map((d) => {
                  const checked = selectedDocIds.includes(d.id);
                  const atCap = !checked && selectedDocIds.length >= MAX_PREVIEW_DOCS;
                  return (
                    <label
                      key={d.id}
                      className={`share-dialog__picker-item${checked ? " share-dialog__picker-item--on" : ""}${atCap ? " share-dialog__picker-item--disabled" : ""}`}
                    >
                      <input
                        type="checkbox"
                        checked={checked}
                        disabled={atCap}
                        onChange={() => toggleDoc(d.id)}
                      />
                      <span className="share-dialog__picker-title">{d.title}</span>
                      {d.year && <span className="share-dialog__picker-year">{d.year}</span>}
                    </label>
                  );
                })}
              </div>
            </>
          )}

          {/* Expiry: links last 24h by default, opt in to a permanent one. */}
          <label className="share-dialog__expiry-row">
            <input
              type="checkbox"
              checked={neverExpires}
              onChange={(e) => setNeverExpires(e.target.checked)}
            />
            <span className="share-dialog__expiry-label">
              Never expires
              <span className="share-dialog__expiry-hint">
                {neverExpires
                  ? "This link works until you revoke it."
                  : "By default, links stop working 24 hours after you create them."}
              </span>
            </span>
          </label>

          <button className="share-dialog__generate-btn" onClick={handleGenerate}>
            Generate Link
          </button>

          {generatedUrl && (
            <div className="share-dialog__url-row">
              <input className="share-dialog__url-input" type="text" value={generatedUrl} readOnly />
              <button className="share-dialog__copy-btn" onClick={handleCopy}>
                {copied ? "Copied" : "Copy"}
              </button>
            </div>
          )}
        </div>

        {/* Active links */}
        {activeLinks.length > 0 && (
          <div className="share-dialog__section">
            <label className="share-dialog__label">Active links ({activeLinks.length})</label>
            <div className="share-dialog__list">
              {activeLinks.map((link) => {
                const exp = expiryStatus(link);
                return (
                  <div key={link.id} className="share-dialog__link-item">
                    <span className="share-dialog__link-perm">
                      {link.permission === "write" ? "Read & Write" : "Read only"}
                    </span>
                    <span className="share-dialog__link-date">
                      {new Date(link.created_at).toLocaleDateString()}
                    </span>
                    {exp ? (
                      <span
                        className={`share-dialog__link-expiry${exp.expired ? " share-dialog__link-expiry--expired" : ""}`}
                      >
                        {exp.label}
                      </span>
                    ) : (
                      <span className="share-dialog__link-expiry">Never expires</span>
                    )}
                    <button
                      className="share-dialog__revoke-btn"
                      onClick={() => handleRevoke(link.id)}
                    >
                      Revoke
                    </button>
                  </div>
                );
              })}
            </div>
          </div>
        )}

        {/* Members */}
        {members.length > 0 && (
          <div className="share-dialog__section">
            <label className="share-dialog__label">Members ({members.length})</label>
            <div className="share-dialog__list">
              {members.map((m) => (
                <div key={m.user_id} className="share-dialog__member-item">
                  <div className="share-dialog__member-info">
                    {m.avatar_url ? (
                      <img className="share-dialog__avatar" src={avatarSrc(m.avatar_url)} alt="" />
                    ) : (
                      <div className="share-dialog__avatar share-dialog__avatar--placeholder">
                        {m.name.charAt(0).toUpperCase()}
                      </div>
                    )}
                    <span className="share-dialog__member-name">{m.name}</span>
                  </div>
                  <span className="share-dialog__member-perm">
                    {m.permission === "write" ? "Read & Write" : "Read only"}
                  </span>
                  <button
                    className="share-dialog__remove-btn"
                    onClick={() => handleRemoveMember(m.user_id)}
                  >
                    Remove
                  </button>
                </div>
              ))}
            </div>
          </div>
        )}

        {/* Revoked links */}
        {revokedLinks.length > 0 && (
          <details className="share-dialog__revoked-details">
            <summary className="share-dialog__label">Revoked links ({revokedLinks.length})</summary>
            <div className="share-dialog__list">
              {revokedLinks.map((link) => (
                <div key={link.id} className="share-dialog__link-item share-dialog__link-item--revoked">
                  <span className="share-dialog__link-perm">{link.permission}</span>
                  <span className="share-dialog__link-date">
                    {new Date(link.created_at).toLocaleDateString()}
                  </span>
                  <span className="share-dialog__revoked-badge">Revoked</span>
                </div>
              ))}
            </div>
          </details>
        )}

        {loading && <div className="share-dialog__loading"><span className="spinner" /></div>}
      </div>
    </div>,
    document.body,
  );
}
