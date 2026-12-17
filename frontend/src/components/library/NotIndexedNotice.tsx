import { useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { creditsExhaustedMessage, emitAICreditsRefused, renewalDay } from "../../lib/aiCredits";
import { useAICredits } from "../../hooks/useAICredits";

/**
 * Why a paper is in the library but out of search, chat and its AI summary:
 * it was added while the reader's AI credits could not cover indexing it
 * (embedding_skipped "ai_credits"). It is indexed on its own once they can;
 * "Index now" asks for that straight away, for a reader whose allowance was
 * raised or has just renewed.
 */
export default function NotIndexedNotice({ docId, onQueued }: { docId: string; onQueued?: () => void }) {
  const { credits } = useAICredits();
  const [state, setState] = useState<"idle" | "busy" | "queued">("idle");
  const [error, setError] = useState<string | null>(null);
  const day = renewalDay(credits?.resets_at);

  const indexNow = async () => {
    setState("busy");
    setError(null);
    try {
      const res = await authFetch(`/api/user/documents/${encodeURIComponent(docId)}/reindex`, {
        method: "POST",
        credentials: "include",
      });
      if (res.ok || res.status === 409) {
        // 409: already queued, or already indexed. Either way it is on its way.
        setState("queued");
        onQueued?.();
        return;
      }
      const body = await res.json().catch(() => null);
      if (res.status === 429 && body?.code === "ai_credits_exhausted") {
        emitAICreditsRefused();
        setError(creditsExhaustedMessage(body));
      } else {
        setError("Couldn't start indexing. Try again in a moment.");
      }
      setState("idle");
    } catch {
      setError("Couldn't reach the server. Check your connection.");
      setState("idle");
    }
  };

  return (
    <div className="dup-notice" role="note">
      <span className="dup-notice__icon" aria-hidden="true">
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <path d="M4 18a8 8 0 1 1 16 0" /><path d="M12 18l4-5" />
        </svg>
      </span>
      <div className="dup-notice__body">
        <p className="dup-notice__title">Not indexed yet</p>
        <p className="dup-notice__text">
          {state === "queued"
            ? "Indexing has started. Search, chat and the AI summary will include this paper in a few minutes."
            : `This paper was added while your AI credits were used up. You can read, annotate and cite it now; search, chat and the AI summary will include it once your credits allow${day ? ` (they renew on ${day})` : ""}. This happens on its own.`}
        </p>
        {state !== "queued" && (
          <button type="button" className="dup-notice__link" onClick={indexNow} disabled={state === "busy"}>
            {state === "busy" ? "Starting…" : "Index now"}
          </button>
        )}
        {error && <p className="dup-notice__error" role="alert">{error}</p>}
      </div>
    </div>
  );
}
