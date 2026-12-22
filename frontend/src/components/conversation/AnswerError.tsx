/** What went wrong, in the few words the reader needs before the message. */
function errorTitle(code: string | undefined): string {
  switch (code) {
    case "not_english": return "English only";
    case "connection_lost": return "Connection lost";
    case "rate_limited": return "Slow down a moment";
    case "ai_credits_exhausted": return "AI credits used up";
    case "ai_credits_unavailable": return "Couldn't check your AI credits";
    default: return "This question wasn't answered";
  }
}

/**
 * A question that got no answer: said under the question, where the answer
 * would be, with another try beside it. It stays on the page, so a chat
 * reopened later says the same instead of covering the app with a dialog.
 */
export default function AnswerError({ code, message, onRetry, retryNote }: {
  code: string | undefined;
  message: string | undefined;
  /** Offered when another try could get past the failure. */
  onRetry?: () => void;
  /** What another try does differently, when it does. */
  retryNote?: string;
}) {
  return (
    <div className="fu-error answer-error" role="alert">
      <svg className="fu-error__icon" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <circle cx="12" cy="12" r="10" />
        <line x1="12" y1="8" x2="12" y2="12" /><line x1="12" y1="16" x2="12.01" y2="16" />
      </svg>
      <div className="fu-error__msg">
        <p className="answer-error__title">{errorTitle(code)}</p>
        {message && <p className="answer-error__text">{message}</p>}
        {onRetry && retryNote && <p className="answer-error__text">{retryNote}</p>}
      </div>
      {onRetry && <button type="button" className="fu-error__retry" onClick={onRetry}>Try again</button>}
    </div>
  );
}
