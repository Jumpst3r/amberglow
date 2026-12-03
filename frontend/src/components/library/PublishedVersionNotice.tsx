import { useState } from "react";
import { authFetch } from "../../lib/authFetch";
import type { UserDocument } from "../../types/library";

interface Props {
  doc: UserDocument;
  /** Only the owner can change the paper's record. */
  canEdit: boolean;
  /** Called after the record changes, so the library and the pane reload. */
  onChanged: () => void;
}

/**
 * Shown on a paper recorded as a preprint when a background pass has found it
 * published at a venue since. Citing the arXiv version when a published one
 * exists is a common reviewer complaint, and nothing about the PDF tells the
 * reader it has happened.
 *
 * Switching rewrites the bibliographic record from the published version but
 * keeps the cite key, so \cite commands keep resolving; the PDF, notes,
 * highlights and tags are the same paper's and stay as they are.
 */
export default function PublishedVersionNotice({ doc, canEdit, onChanged }: Props) {
  const [busy, setBusy] = useState<"accept" | "dismiss" | null>(null);
  const [error, setError] = useState("");
  const v = doc.published_version;
  if (!v) return null;

  const act = async (kind: "accept" | "dismiss") => {
    setBusy(kind);
    setError("");
    try {
      const res = await authFetch(`/api/user/documents/${encodeURIComponent(doc.id)}/published-version`, {
        method: kind === "accept" ? "POST" : "DELETE",
        credentials: "include",
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        throw new Error(data.error);
      }
      onChanged();
    } catch (err) {
      setError(err instanceof Error && err.message ? err.message : "Couldn't update the version. Try again.");
      setBusy(null);
    }
  };

  const where = [v.venue, v.year].filter(Boolean).join(" ");

  return (
    <div className="dup-notice pub-notice" role="status">
      <span className="dup-notice__icon" aria-hidden="true">
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <path d="M22 10v6M2 10l10-5 10 5-10 5z" /><path d="M6 12v5c3 3 9 3 12 0v-5" />
        </svg>
      </span>
      <div className="dup-notice__body">
        <p className="dup-notice__title">Published version available</p>
        <p className="dup-notice__text">
          This preprint has since appeared{where ? <> in <strong>{where}</strong></> : " at a venue"}.
          {canEdit && " Switching cites the published version and keeps your cite key."}
        </p>
        {error && <p className="dup-notice__error">{error}</p>}
      </div>
      {canEdit && (
        <div className="pub-notice__actions">
          <button type="button" className="dup-notice__dismiss pub-notice__accept" onClick={() => act("accept")} disabled={busy !== null}>
            {busy === "accept" ? "Switching…" : "Use published version"}
          </button>
          <button type="button" className="dup-notice__dismiss" onClick={() => act("dismiss")} disabled={busy !== null}>
            {busy === "dismiss" ? "Dismissing…" : "Keep preprint"}
          </button>
        </div>
      )}
    </div>
  );
}
