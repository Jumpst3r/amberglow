import { ConfirmDialog } from "./ui";
import type { ConfirmableAction } from "./userConfirm";

/** Confirms suspending, or signing out, one or more accounts. */
export function AccountConfirmDialog({ action, names, onCancel, onConfirm }: { action: ConfirmableAction; names: string[]; onCancel: () => void; onConfirm: () => void }) {
  const one = names.length === 1;
  const who = one ? names[0] : `${names.length} accounts`;
  const shown = names.slice(0, 8);
  return (
    <ConfirmDialog
      title={action === "suspend" ? `Suspend ${who}?` : `Sign ${who} out everywhere?`}
      confirmLabel={action === "suspend" ? "Suspend" : "Sign out"}
      onCancel={onCancel}
      onConfirm={onConfirm}
    >
      <p>
        {action === "suspend"
          ? `${one ? "They lose" : "These people lose"} access until you unsuspend ${one ? "the account" : "them"}. Libraries and notes are kept.`
          : `${one ? "They have" : "They each have"} to sign in again in every browser. Browser extension keys, connected apps and bibliography links stop working and must be set up again. The library is not touched.`}
      </p>
      {!one && (
        <ul className="admin-dialog__list">
          {shown.map((n, i) => (
            <li key={i}>{n}</li>
          ))}
          {names.length > shown.length && <li>and {names.length - shown.length} more</li>}
        </ul>
      )}
    </ConfirmDialog>
  );
}
