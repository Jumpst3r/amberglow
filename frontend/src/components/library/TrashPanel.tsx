import { useState } from "react";
import { remainingLabel, type TrashState } from "../../lib/trash";

interface Props {
  trash: TrashState;
  loading: boolean;
  onRestore: (id: string) => Promise<void>;
  onPurge: (id: string) => Promise<void>;
  onEmpty: () => Promise<void>;
}

/**
 * The trash shelf.
 *
 * Deliberately not the library's card list: nothing here can be opened, chatted
 * with, tagged or cited, and rendering it with the same affordances would
 * promise all of that. A row here says what the paper was, how long is left,
 * and offers the two things that can still be done to it.
 */
export default function TrashPanel({ trash, loading, onRestore, onPurge, onEmpty }: Props) {
  const [busy, setBusy] = useState<string | null>(null);
  const [confirmEmpty, setConfirmEmpty] = useState(false);
  const [confirmPurge, setConfirmPurge] = useState<string | null>(null);

  const run = async (id: string, fn: () => Promise<void>) => {
    setBusy(id);
    try { await fn(); } finally { setBusy(null); }
  };

  if (loading && trash.documents.length === 0) {
    return <div className="library-empty"><p className="library-empty-hint">Loading trash…</p></div>;
  }

  if (trash.documents.length === 0) {
    return (
      // Same empty-state shape as the library's own "no results".
      <div className="library-empty">
        <p className="library-empty-title">Trash is empty</p>
        <p className="library-empty-hint library-empty-hint--prose">
          Deleted papers wait here for {trash.retentionDays} days before they are
          removed for good. Restoring one brings back its highlights, notes,
          tags and reading progress.
        </p>
      </div>
    );
  }

  return (
    <div className="lib-trash">
      <div className="lib-trash__bar">
        <span className="lib-trash__summary">
          {trash.documents.length} paper{trash.documents.length !== 1 ? "s" : ""} in the trash ·
          {" "}removed for good after {trash.retentionDays} days
        </span>
        {confirmEmpty ? (
          <span className="lib-trash__confirm">
            Delete all permanently?
            <button
              type="button"
              className="lib-trash__btn lib-trash__btn--danger"
              disabled={busy !== null}
              onClick={() => run("__all", async () => { await onEmpty(); setConfirmEmpty(false); })}
            >
              Yes, empty
            </button>
            <button type="button" className="lib-trash__btn" onClick={() => setConfirmEmpty(false)}>
              Cancel
            </button>
          </span>
        ) : (
          <button type="button" className="lib-trash__btn" onClick={() => setConfirmEmpty(true)}>
            Empty trash
          </button>
        )}
      </div>

      <ul className="lib-trash__list">
        {trash.documents.map((doc) => {
          const title = doc.description || doc.file_name;
          const isBusy = busy === doc.id;
          return (
            <li className="lib-trash-row" key={doc.id}>
              <div className="lib-trash-row__main">
                <span className="lib-trash-row__title" title={title}>{title}</span>
                <span className="lib-trash-row__meta">
                  {doc.authors && <span className="lib-trash-row__authors">{doc.authors}</span>}
                  {doc.venue && <span className="lib-trash-row__venue">{doc.venue}</span>}
                  {doc.pub_year && <span>{doc.pub_year}</span>}
                  {doc.collection && <span className="lib-trash-row__collection">{doc.collection}</span>}
                </span>
              </div>

              <span
                className={`lib-trash-row__remaining${doc.days_remaining <= 3 ? " lib-trash-row__remaining--soon" : ""}`}
                title={`Removed for good on ${new Date(doc.purges_at).toLocaleDateString()}`}
              >
                {remainingLabel(doc.days_remaining)}
              </span>

              <span className="lib-trash-row__actions">
                <button
                  type="button"
                  className="lib-trash__btn"
                  disabled={isBusy}
                  onClick={() => run(doc.id, () => onRestore(doc.id))}
                >
                  Restore
                </button>
                {confirmPurge === doc.id ? (
                  <>
                    <button
                      type="button"
                      className="lib-trash__btn lib-trash__btn--danger"
                      disabled={isBusy}
                      onClick={() => run(doc.id, async () => { await onPurge(doc.id); setConfirmPurge(null); })}
                    >
                      Confirm
                    </button>
                    <button type="button" className="lib-trash__btn" onClick={() => setConfirmPurge(null)}>
                      Cancel
                    </button>
                  </>
                ) : (
                  <button
                    type="button"
                    className="lib-trash__btn lib-trash__btn--danger"
                    disabled={isBusy}
                    onClick={() => setConfirmPurge(doc.id)}
                  >
                    Delete permanently
                  </button>
                )}
              </span>
            </li>
          );
        })}
      </ul>
    </div>
  );
}
