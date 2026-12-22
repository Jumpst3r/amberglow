import { useId, useState } from "react";
import { useAICredits } from "../../hooks/useAICredits";
import { creditsBlockAnswers } from "../../lib/aiCredits";
import AICreditsBlockedNote from "../AICreditsBlockedNote";

/** What the answer area shows after Stop: the way back into the question. */
export default function StoppedPanel({
  query,
  partial = false,
  editing,
  onEdit,
  onCancelEdit,
  onAskAgain,
  onSubmitEdit,
}: {
  query: string;
  /** Some of the answer had arrived, and is shown above. */
  partial?: boolean;
  editing: boolean;
  onEdit: () => void;
  onCancelEdit: () => void;
  onAskAgain: () => void;
  onSubmitEdit: (q: string) => void;
}) {
  const [draft, setDraft] = useState(query);
  const inputId = useId();
  const { credits } = useAICredits();
  // Asking again is a new answer: closed without credits for one.
  if (creditsBlockAnswers(credits)) {
    return <AICreditsBlockedNote credits={credits} className="stopped-panel" />;
  }
  if (editing) {
    return (
      <form
        className="stopped-panel stopped-panel--editing"
        onSubmit={(e) => { e.preventDefault(); if (draft.trim()) onSubmitEdit(draft.trim()); }}
      >
        <label className="sr-only" htmlFor={inputId}>Edit your question</label>
        <textarea
          id={inputId}
          className="stopped-panel__input"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); if (draft.trim()) onSubmitEdit(draft.trim()); }
            if (e.key === "Escape") onCancelEdit();
          }}
          rows={3}
          autoFocus
        />
        <div className="stopped-panel__actions">
          <button type="submit" className="stopped-panel__btn stopped-panel__btn--primary" disabled={!draft.trim()}>Ask</button>
          <button type="button" className="stopped-panel__btn" onClick={onCancelEdit}>Cancel</button>
        </div>
      </form>
    );
  }
  return (
    <div className="stopped-panel" role="status">
      <p className="stopped-panel__text">{partial ? "You stopped this answer. What was written is not saved." : "You stopped this answer."}</p>
      <div className="stopped-panel__actions">
        <button type="button" className="stopped-panel__btn stopped-panel__btn--primary" onClick={onAskAgain}>Ask again</button>
        <button type="button" className="stopped-panel__btn" onClick={onEdit}>Edit question</button>
      </div>
    </div>
  );
}
