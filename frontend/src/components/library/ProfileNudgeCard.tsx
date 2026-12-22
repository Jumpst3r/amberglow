import { useProfileNudge } from "../../hooks/ProfileNudgeContext";
import { IconX } from "./icons";

/**
 * Discover's offer to rank by the reader's field and venues. It sits in the
 * page, above what it would improve, and goes for good once dismissed.
 */
export default function ProfileNudgeCard() {
  const nudge = useProfileNudge();
  if (!nudge) return null;
  return (
    <aside className="profile-nudge" aria-label="Improve your recommendations">
      <p className="profile-nudge__text">Add your field and the venues you follow for better recommendations.</p>
      <button type="button" className="profile-nudge__cta" onClick={nudge.onAdd}>Add field</button>
      <button type="button" className="profile-nudge__dismiss" onClick={nudge.onDismiss} aria-label="Dismiss" title="Dismiss">
        <IconX />
      </button>
    </aside>
  );
}
