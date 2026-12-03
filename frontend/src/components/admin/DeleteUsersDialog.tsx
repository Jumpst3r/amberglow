import { useState } from "react";
import { Dialog } from "./ui";

/**
 * Confirms permanently deleting one or more accounts. One account is
 * confirmed by typing its id, as in the user drawer; several by typing how
 * many, so a stray selection cannot wipe accounts with one click.
 */
export function DeleteUsersDialog({ users, onCancel, onConfirm }: { users: { user_id: string; name: string }[]; onCancel: () => void; onConfirm: () => void }) {
  const [typed, setTyped] = useState("");
  const single = users.length === 1;
  const expected = single ? users[0].user_id : String(users.length);
  const shown = users.slice(0, 8);
  return (
    <Dialog
      title={single ? `Delete ${users[0].name}?` : `Delete ${users.length} accounts?`}
      onClose={onCancel}
      footer={
        <>
          <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={onCancel}>
            Cancel
          </button>
          <button type="button" className="admin-btn admin-btn--sm admin-btn--danger" disabled={typed.trim() !== expected} onClick={onConfirm}>
            Delete permanently
          </button>
        </>
      }
    >
      <p>
        This permanently deletes {single ? "the account" : "these accounts"} and {single ? "its" : "their"} library, conversations, notes and highlights. It cannot be undone. Export from the user’s details first if they may want their data.
      </p>
      {!single && (
        <ul className="admin-dialog__list">
          {shown.map((u) => (
            <li key={u.user_id}>{u.name}</li>
          ))}
          {users.length > shown.length && <li>and {users.length - shown.length} more</li>}
        </ul>
      )}
      <label className="admin-field">
        <span>
          Type <code>{expected}</code> to confirm
        </span>
        <input className="admin-input" value={typed} onChange={(e) => setTyped(e.target.value)} autoFocus />
      </label>
    </Dialog>
  );
}
