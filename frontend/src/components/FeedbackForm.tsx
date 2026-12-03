import { useState } from "react";
import { authFetch } from "../lib/authFetch";

interface Props {
  conversationId: string;
}

type Vote = "up" | "down";

// The backend keeps its five-level scale; a thumb maps to its two ends.
const SCORE: Record<Vote, string> = { up: "excellent", down: "bad" };

/**
 * "Was this answer helpful?" with a thumb either way, under every answer —
 * the first one and each follow-up rate their own turn. A vote can be changed;
 * the latest one is what is sent.
 */
export default function FeedbackForm({ conversationId }: Props) {
  const [vote, setVote] = useState<Vote | null>(null);
  const [failed, setFailed] = useState(false);

  const send = async (next: Vote) => {
    if (!conversationId || next === vote) return;
    const previous = vote;
    setVote(next);
    setFailed(false);
    try {
      const res = await authFetch(`/api/conversation/${conversationId}/feedback`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        credentials: "include",
        body: JSON.stringify({ score: SCORE[next] }),
      });
      if (!res.ok) throw new Error(String(res.status));
    } catch (err) {
      console.error("Feedback submission failed:", err);
      setVote(previous);
      setFailed(true);
    }
  };

  return (
    <div className="feedback-form" role="group" aria-label="Rate this answer">
      <span className="feedback-label">
        {failed ? "Couldn't send that. Try again?" : vote ? "Thanks for the feedback" : "Was this answer helpful?"}
      </span>
      <div className="feedback-options">
        <button
          type="button"
          className={`feedback-btn${vote === "up" ? " feedback-btn--selected" : ""}`}
          onClick={() => send("up")}
          aria-pressed={vote === "up"}
          aria-label="Helpful"
          title="Helpful"
        >
          <svg className="feedback-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M7 10v12" />
            <path d="M15 5.88 14 10h5.83a2 2 0 0 1 1.92 2.56l-2.33 8A2 2 0 0 1 17.5 22H4a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2h2.76a2 2 0 0 0 1.79-1.11L12 2a3.13 3.13 0 0 1 3 3.88Z" />
          </svg>
        </button>
        <button
          type="button"
          className={`feedback-btn feedback-btn--down${vote === "down" ? " feedback-btn--selected" : ""}`}
          onClick={() => send("down")}
          aria-pressed={vote === "down"}
          aria-label="Not helpful"
          title="Not helpful"
        >
          <svg className="feedback-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M17 14V2" />
            <path d="M9 18.12 10 14H4.17a2 2 0 0 1-1.92-2.56l2.33-8A2 2 0 0 1 6.5 2H20a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-2.76a2 2 0 0 0-1.79 1.11L12 22a3.13 3.13 0 0 1-3-3.88Z" />
          </svg>
        </button>
      </div>
    </div>
  );
}
