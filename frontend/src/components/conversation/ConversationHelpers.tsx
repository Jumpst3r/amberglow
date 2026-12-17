import { useState, type FormEvent } from "react";
import { warmSearch } from "../../lib/warmSearch";
import { useAICredits } from "../../hooks/useAICredits";
import { creditsBlockAnswers } from "../../lib/aiCredits";
import AICreditsBlockedNote from "../AICreditsBlockedNote";

/**
 * Placeholder while a saved conversation loads. It has the loaded page's
 * shape — back link, question, answer column and the source rail beside it —
 * so nothing moves when the content arrives. stillWriting is for a chat whose
 * answer the server is still producing (the reader left its page mid-stream).
 */
export function ConversationSkeleton({ stillWriting = false }: { stillWriting?: boolean }) {
  return (
    <div className="conversation-page conversation-page--with-viewer page-enter" aria-busy="true">
      <div className="conversation-content">
        <div className="skeleton skeleton-tag" style={{ width: "3.5rem", marginBottom: "1.5rem" }} />
        <div style={{ marginBottom: "2rem" }}>
          <div className="skeleton skeleton-line" style={{ width: "4rem", height: "0.6875rem", marginBottom: "0.5rem" }} />
          <div className="skeleton skeleton-heading" style={{ width: "65%" }} />
        </div>
        <div style={{ marginBottom: "2rem", maxWidth: "var(--answer-measure, 68ch)" }}>
          <div className="skeleton skeleton-line" style={{ width: "3.5rem", height: "0.6875rem", marginBottom: "0.75rem" }} />
          {stillWriting && (
            <p className="conversation-still-writing" role="status">
              Still writing this answer. It will appear here as soon as it is ready.
            </p>
          )}
          <div className="skeleton skeleton-line skeleton-line--full" />
          <div className="skeleton skeleton-line skeleton-line--long" />
          <div className="skeleton skeleton-line skeleton-line--full" />
          <div className="skeleton skeleton-line skeleton-line--medium" />
          <div className="skeleton skeleton-line" style={{ width: "55%", marginBottom: "1rem" }} />
          <div className="skeleton skeleton-line skeleton-line--full" />
          <div className="skeleton skeleton-line skeleton-line--long" />
          <div className="skeleton skeleton-line skeleton-line--medium" />
        </div>
      </div>
      <div className="pdf-viewer-pane" aria-hidden="true" />
    </div>
  );
}

export function FollowUpBar({ onSubmit }: { onSubmit: (query: string) => void }) {
  const [query, setQuery] = useState("");
  const { credits } = useAICredits();
  const outOfCredits = creditsBlockAnswers(credits);

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!query.trim() || outOfCredits) return;
    onSubmit(query.trim());
  };

  if (outOfCredits) return <AICreditsBlockedNote credits={credits} className="followup-bar__credits" />;

  return (
    <form className="followup-bar" onSubmit={handleSubmit}>
      <input
        type="text"
        value={query}
        onChange={(e) => { warmSearch(); setQuery(e.target.value); }}
        placeholder="Ask a follow-up question…"
        aria-label="Ask a follow-up question"
      />
      <button type="submit" aria-label="Send" disabled={!query.trim()}>
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <line x1="22" y1="2" x2="11" y2="13" />
          <polygon points="22 2 15 22 11 13 2 9 22 2" />
        </svg>
      </button>
    </form>
  );
}

/** A non-fatal note about how an answer was produced (the stream's "warning"
 *  event), shown above the answer it concerns. */
export function PipelineWarning({ message, onDismiss }: { message: string; onDismiss: () => void }) {
  return (
    <div className="pipeline-warning" role="status">
      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
        <line x1="12" y1="9" x2="12" y2="13" />
        <line x1="12" y1="17" x2="12.01" y2="17" />
      </svg>
      <span>{message}</span>
      <button type="button" className="pipeline-warning__dismiss" onClick={onDismiss} aria-label="Dismiss warning">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" /></svg>
      </button>
    </div>
  );
}
