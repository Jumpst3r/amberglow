import { useEffect } from "react";
import { createPortal } from "react-dom";
import { useMobileSheet } from "../../hooks/useMobileSheet";

interface ErrorModalProps {
  errorCode: string | undefined;
  errorMessage: string | undefined;
  onDismiss: () => void;
  /** Offered when the failure was the connection or the server, not the question. */
  onRetry?: () => void;
}

export default function ErrorModal({ errorCode, errorMessage, onDismiss, onRetry }: ErrorModalProps) {
  const sheet = useMobileSheet({ onClose: onDismiss });

  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      onDismiss();
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [onDismiss]);
  return createPortal(
    <div className="error-modal-backdrop" onClick={(e) => { if (e.target === e.currentTarget) onDismiss(); }}>
      <div ref={sheet.ref} tabIndex={-1} className="error-modal" role="dialog" aria-modal="true" aria-labelledby="error-modal-title">
        {sheet.isPhone && <div className="sheet-grab" data-sheet-handle aria-hidden="true" />}
        {errorCode === "not_english" && (
          <div className="error-modal__icon error-modal__icon--warn">
            <svg width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <circle cx="12" cy="12" r="10" /><line x1="2" y1="12" x2="22" y2="12" />
              <path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z" />
            </svg>
          </div>
        )}
        {errorCode === "ai_credits_exhausted" && (
          <div className="error-modal__icon error-modal__icon--warn">
            <svg width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <path d="M4 18a8 8 0 1 1 16 0" /><path d="M12 18l4-5" />
            </svg>
          </div>
        )}
        {(errorCode === "llm_error" || errorCode === "connection_lost" || errorCode === "rate_limited" || errorCode === "ai_credits_unavailable") && (
          <div className="error-modal__icon error-modal__icon--danger">
            <svg width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <polygon points="7.86 2 16.14 2 22 7.86 22 16.14 16.14 22 7.86 22 2 16.14 2 7.86 7.86 2" />
              <line x1="12" y1="8" x2="12" y2="12" /><line x1="12" y1="16" x2="12.01" y2="16" />
            </svg>
          </div>
        )}
        <h3 className="error-modal__title" id="error-modal-title">
          {errorCode === "not_english" ? "English only" :
           errorCode === "connection_lost" ? "Connection lost" :
           errorCode === "rate_limited" ? "Slow down a moment" :
           errorCode === "ai_credits_exhausted" ? "AI credits used up" :
           errorCode === "ai_credits_unavailable" ? "Couldn't check your AI credits" :
           "Something went wrong"}
        </h3>
        <p className="error-modal__message">{errorMessage}</p>
        <div className="error-modal__actions">
          {onRetry && (
            <button className="error-modal__btn" onClick={onRetry} autoFocus>Try again</button>
          )}
          <button
            className={`error-modal__btn${onRetry ? " error-modal__btn--secondary" : ""}`}
            onClick={onDismiss}
          >
            Go back
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}
