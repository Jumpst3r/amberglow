import { Link, useLocation } from "react-router-dom";
import { creditsBlockedNote, type AICredits } from "../lib/aiCredits";
import { overlayLinkState } from "../lib/overlayRoutes";

/**
 * The line a composer shows in place of being usable when the reader's AI
 * credits can't cover an answer: why, until when, and that the rest of the
 * library still works. Asking is closed rather than left open to fail once
 * the question is written and sent.
 */
export default function AICreditsBlockedNote({ credits, className = "" }: {
  credits: AICredits | null;
  className?: string;
}) {
  const location = useLocation();
  return (
    <p className={`credits-blocked ${className}`.trim()} role="status">
      <svg className="credits-blocked__icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor"
        strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M4 18a8 8 0 1 1 16 0" /><path d="M12 18l4-5" />
      </svg>
      <span>
        {creditsBlockedNote(credits)}{" "}
        <Link className="credits-blocked__link" to="/settings/ai-credits" state={overlayLinkState(location)}>
          AI credits
        </Link>
      </span>
    </p>
  );
}
