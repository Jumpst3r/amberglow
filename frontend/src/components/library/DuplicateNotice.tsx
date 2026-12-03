import { useState } from "react";
import { authFetch } from "../../lib/authFetch";
import type { UserDocument } from "../../types/library";

// How the duplicate was detected, in the user's terms rather than the
// matcher's. The signal decides how confident the wording should be.
const SIGNAL_REASON: Record<string, string> = {
  doi: "They share a DOI",
  content_hash: "The PDFs are byte-for-byte identical",
  title_author: "The titles and first author match",
};

interface DuplicateNoticeProps {
  doc: UserDocument;
  /** The paper this one was matched against, when it is still in the library. */
  original: UserDocument | undefined;
  onOpenDoc?: (docId: string) => void;
  onDismissed: () => void;
}

/**
 * Advisory banner shown on a paper the ingestion pipeline matched against
 * another one already in the library. Nothing was deleted — the reader decides
 * whether to keep both, open the other copy, or dismiss the flag.
 */
export default function DuplicateNotice({ doc, original, onOpenDoc, onDismissed }: DuplicateNoticeProps) {
  const [dismissing, setDismissing] = useState(false);
  const [error, setError] = useState("");

  const dismiss = async () => {
    setDismissing(true);
    setError("");
    try {
      const res = await authFetch(`/api/user/documents/${doc.id}/duplicate-flag`, {
        method: "DELETE",
        credentials: "include",
      });
      if (!res.ok) throw new Error();
      onDismissed();
    } catch {
      setError("Couldn't dismiss the flag. Check your connection and try again.");
      setDismissing(false);
    }
  };

  const reason = SIGNAL_REASON[doc.possible_duplicate_signal ?? ""] ?? "They look like the same paper";
  const originalTitle = original?.description || original?.file_name;

  return (
    <div className="dup-notice" role="status">
      <span className="dup-notice__icon" aria-hidden="true">
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <rect x="9" y="9" width="13" height="13" rx="2" ry="2" />
          <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
        </svg>
      </span>

      <div className="dup-notice__body">
        <p className="dup-notice__title">Possible duplicate</p>
        <p className="dup-notice__text">
          {reason}
          {originalTitle ? (
            <>
              {" as "}
              {onOpenDoc && original ? (
                <button
                  type="button"
                  className="dup-notice__link"
                  onClick={() => onOpenDoc(original.id)}
                >
                  {originalTitle}
                </button>
              ) : (
                <strong>{originalTitle}</strong>
              )}
            </>
          ) : (
            " as another paper in your library"
          )}
          . Both copies are indexed, so answers may cite the same passage twice.
        </p>
        {error && <p className="dup-notice__error">{error}</p>}
      </div>

      <button
        type="button"
        className="dup-notice__dismiss"
        onClick={dismiss}
        disabled={dismissing}
      >
        {dismissing ? "Dismissing…" : "Not a duplicate"}
      </button>
    </div>
  );
}
