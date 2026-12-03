import { useState } from "react";
import { Dialog } from "./ui";

/** Asks for an optional reason before denying one or more signup requests. */
export function DenyDialog({ count, onCancel, onConfirm }: { count: number; onCancel: () => void; onConfirm: (reason: string) => void }) {
  const [reason, setReason] = useState("");
  return (
    <Dialog
      title={count === 1 ? "Deny this request?" : `Deny ${count} requests?`}
      onClose={onCancel}
      footer={
        <>
          <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={onCancel}>
            Cancel
          </button>
          <button type="button" className="admin-btn admin-btn--sm admin-btn--danger" onClick={() => onConfirm(reason.trim())}>
            Deny
          </button>
        </>
      }
    >
      <p>
        The person sees a “not approved” screen and stays out of the queue if they sign in again. You can still approve them later from the user list.
      </p>
      <label className="admin-field">
        <span>Reason shown to them (optional)</span>
        <textarea className="admin-input" rows={3} maxLength={500} value={reason} onChange={(e) => setReason(e.target.value)} placeholder="e.g. This instance is for members of the lab only." autoFocus />
      </label>
    </Dialog>
  );
}
