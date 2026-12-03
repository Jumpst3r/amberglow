import type { ReactNode } from "react";
import { IconPlus } from "./icons";

/**
 * The phone's row gestures for a paper that is not in the library yet — a
 * discovery recommendation, a paper a watch turned up — mirrored from the
 * library's picks: pull right to add it (a full swipe commits, as flagging a
 * paper does), pull left to turn it down. Both trays are real buttons for
 * anyone who reaches them.
 *
 * The gesture itself is the list's (useRowSwipe, attached to the element
 * the rows live in); this is only the markup it moves. `id` is what the
 * list's full-swipe handler is handed back.
 */
export default function PaperSwipeShell({ id, canAdd, addLabel = "Add to library", onAdd, onDismiss, children }: {
  id: string;
  /** False once the paper is on its way in: nothing to pull right for. */
  canAdd: boolean;
  addLabel?: string;
  onAdd: () => void;
  onDismiss: () => void;
  children: ReactNode;
}) {
  return (
    <div className="lib-card-swipe-shell lib-pick-swipe paper-swipe" data-swipe-row-id={id} data-swipe-leading={canAdd ? "true" : "false"}>
      <div className="lib-card-swipe-track">
        {canAdd && (
          <div className="lib-card-swipe-actions lib-card-swipe-actions--leading lib-pick-swipe__add" aria-hidden="true">
            <button type="button" tabIndex={-1} className="lib-card-swipe-hit" aria-label={addLabel} onClick={onAdd} />
            <span className="lib-card-swipe-action" aria-hidden="true">
              <IconPlus />
              <span>Add</span>
            </span>
          </div>
        )}
        {children}
        <div className="lib-card-swipe-actions lib-card-swipe-actions--trailing lib-pick-swipe__dismiss" aria-hidden="true">
          <button type="button" tabIndex={-1} className="lib-card-swipe-hit" aria-label="Not interested" onClick={onDismiss} />
          <span className="lib-card-swipe-action" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <circle cx="12" cy="12" r="9" />
              <line x1="5.6" y1="5.6" x2="18.4" y2="18.4" />
            </svg>
            <span>Not for me</span>
          </span>
        </div>
      </div>
    </div>
  );
}
