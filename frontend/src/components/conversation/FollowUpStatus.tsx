import type { AgentStep, PipelineStage, StageStatus } from "../../hooks/useStreamingConversation";
import { deriveSteps, liveCaption, slowAfterSeconds } from "../../lib/pipelineSteps";
import { formatElapsed, useElapsed } from "../../hooks/useElapsed";

/**
 * What stands under a follow-up's question until its answer starts: a few
 * words saying what is happening now, set where the first line of the answer
 * will be and in its size, so the text takes their place without a jump.
 * Nothing else marks the wait; Stop is in the composer (FollowUpBar).
 *
 * When the server researches (a second search and more), what it does is
 * listed under the line, as that is what makes the wait longer; on a desktop
 * the rail lists it with its papers instead (trailInRail hides this copy
 * there; stacked, the rail is not beside the answer and the copy shows).
 */
export default function FollowUpStatus({
  stages,
  agentSteps,
  startedAt,
  critiqueIteration,
  selfCritique,
  trailInRail,
  onAnswerNow,
  answerNowSent,
}: {
  stages: Record<PipelineStage, StageStatus>;
  agentSteps?: AgentStep[];
  startedAt?: number | null;
  critiqueIteration?: number | null;
  selfCritique?: boolean;
  /** The rail beside the answer lists the research steps (desktop). */
  trailInRail?: boolean;
  onAnswerNow?: () => void;
  answerNowSent?: boolean;
}) {
  const steps = deriveSteps(stages, selfCritique);
  const caption = liveCaption(stages, steps, agentSteps, critiqueIteration);
  const elapsed = useElapsed(startedAt);
  const slow = elapsed >= slowAfterSeconds(steps, critiqueIteration);
  const research = stages.research !== "pending";
  const researching = stages.research === "running";
  const trail = research ? (agentSteps ?? []) : [];

  let note: string | null = null;
  if (slow) note = `Taking longer than usual (${formatElapsed(elapsed)}). The answer will be saved to your chats.`;
  else if (answerNowSent && researching) note = "Wrapping up the research to answer with what was found.";
  else if (research) note = "One search wasn't enough, so this takes a minute or two.";

  return (
    <div className={`fu-status${trailInRail ? " fu-status--trail-in-rail" : ""}`} data-testid="followup-status">
      {/* Announced when the phase changes; the text inside is replaced (and
          eases in), the live region itself stays. */}
      <p className="fu-status__caption" role="status" aria-live="polite">
        <span className="fu-status__caption-text" key={caption}>{caption}…</span>
      </p>
      {trail.length > 0 && (
        <ol className="fu-status__trail" aria-label="Research steps">
          {trail.map((s) => (
            <li key={s.step} className={`fu-status__step fu-status__step--${s.status}`}>
              <span className="fu-status__step-label">{s.label}</span>
              {s.result && <span className="fu-status__step-result">{s.result}</span>}
            </li>
          ))}
        </ol>
      )}
      {note && (
        <div className="fu-status__foot">
          <p className="fu-status__note">{note}</p>
          {onAnswerNow && researching && (
            <button
              type="button"
              className="fu-status__btn"
              onClick={onAnswerNow}
              disabled={answerNowSent}
              title="Stop researching and write the answer from what has been found so far"
            >
              {answerNowSent ? "Answering…" : "Answer now"}
            </button>
          )}
        </div>
      )}
    </div>
  );
}
