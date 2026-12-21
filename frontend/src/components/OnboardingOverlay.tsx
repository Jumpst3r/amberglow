import { useEffect, useState } from "react";
import type { AgentStep, PipelineStage, StageStatus } from "../hooks/useStreamingConversation";
import { deriveSteps, slowAfterSeconds, STEP_CAPTION, STEP_LABEL } from "../lib/pipelineSteps";
import { displayTitle } from "../lib/sourceDisplay";
import { useAICredits } from "../hooks/useAICredits";

/**
 * Loading state of an answer: the pipeline's real stages as a short list of
 * steps, how long it has been, what has been found so far, and a Stop.
 *
 * Every step's state comes from a stage event the server sent. Nothing here
 * runs on a timer pretending to be progress.
 *
 * The steps are a trail of small nodes joined by a hairline: a tick for a
 * finished step, a turning ring for the one in hand, an empty ring for those
 * to come.
 */

interface FoundSource {
  doc_id: string;
  file_name: string;
  description?: string;
}

function useElapsed(startedAt: number | null | undefined): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, []);
  if (!startedAt) return 0;
  return Math.max(0, Math.floor((now - startedAt) / 1000));
}

function formatElapsed(s: number): string {
  if (s < 60) return `${s}s`;
  return `${Math.floor(s / 60)}m ${String(s % 60).padStart(2, "0")}s`;
}

export function LivePipelineStatus({
  stages,
  onStop,
  sources,
  startedAt,
  critiqueIteration,
  selfCritique,
  draft,
  foundInRail,
  agentSteps,
  onAnswerNow,
  answerNowSent,
}: {
  stages: Record<PipelineStage, StageStatus>;
  onStop?: () => void;
  /** Ends research and writes the answer from what it found; offered while
   *  research runs. */
  onAnswerNow?: () => void;
  /** Answer now was pressed: research is winding down. */
  answerNowSent?: boolean;
  /** Passages found so far (the stream's "sources" event), if any. */
  sources?: FoundSource[] | null;
  startedAt?: number | null;
  critiqueIteration?: number | null;
  selfCritique?: boolean;
  /** The draft's summary while self-review checks it (the "draft" event). */
  draft?: string | null;
  /** The rail beside the answer shows the progress timeline, with these
   *  steps and papers (desktop): this panel leaves its own copies out. */
  foundInRail?: boolean;
  /** The evidence-gathering steps so far (the "agent_step" events). Listed
   *  here once research goes past the first search. */
  agentSteps?: AgentStep[];
}) {
  const steps = deriveSteps(stages, selfCritique);
  const activeStep = steps.find((s) => s.state === "active")?.id ?? "write";
  const warming = stages.warming === "running";
  let caption = warming ? STEP_CAPTION.search : STEP_CAPTION[activeStep];
  // While researching, the caption says what the agent is doing right now.
  const runningAction = [...(agentSteps ?? [])].reverse().find((s) => s.status === "running");
  if (activeStep === "research" && runningAction) caption = runningAction.label;
  if (activeStep === "review" && critiqueIteration && critiqueIteration > 1) {
    caption = `${STEP_CAPTION.review} (pass ${critiqueIteration})`;
  }
  const elapsed = useElapsed(startedAt);
  const slowAfter = slowAfterSeconds(steps, critiqueIteration);
  const slow = elapsed >= slowAfter;
  const reviewed = steps.some((s) => s.id === "review");
  const researching = stages.research === "running";
  // Research costs several model calls more than an answer. The reader is
  // never shown a price, but with a monthly allowance they are told it
  // draws more of it.
  const { credits } = useAICredits();
  const creditsLimited = !!credits && credits.limit_credits > 0;

  // One line that adds something the caption and steps do not: how long this
  // usually takes, and that leaving is safe. It is said from the first second,
  // not only once the answer is already late.
  let hint: string;
  if (warming) {
    hint = "The first question in a while takes a little longer.";
  } else if (slow) {
    hint = "Taking longer than usual. The answer will be saved to your chats.";
  } else if (answerNowSent && researching) {
    hint = "Wrapping up the research to answer with what was found.";
  } else if (steps.some((s) => s.id === "research")) {
    hint = creditsLimited
      ? "One search wasn't enough, so this takes a minute or two and uses more AI credits than a quick answer. You can leave; the answer is saved to your chats."
      : "One search wasn't enough, so this takes a minute or two. You can leave; the answer is saved to your chats.";
  } else if (reviewed) {
    hint = "Usually under a minute. The answer is saved to your chats.";
  } else {
    hint = "Most answers take 10 to 20 seconds. You can leave; the answer is saved to your chats.";
  }

  // Unique papers among the passages found, in rank order.
  const papers: FoundSource[] = [];
  const seen = new Set<string>();
  for (const s of sources ?? []) {
    if (seen.has(s.doc_id)) continue;
    seen.add(s.doc_id);
    papers.push(s);
  }
  const SHOWN = 4;
  const showDraft = activeStep === "review" && !!draft;

  return (
    <div className={`conv-stream${foundInRail ? " conv-stream--found-in-rail" : ""}`}>
      {/* Announced on phase changes only; the visual list below is silent. */}
      <span className="sr-only" role="status" aria-live="polite">{caption}</span>

      <div className="conv-stream__row">
        <span className="conv-stream__phase" key={caption} aria-hidden="true">{caption}</span>
        <span className="conv-stream__elapsed" title="Time elapsed">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <circle cx="12" cy="12" r="9" />
            <polyline points="12 7 12 12 15 14" />
          </svg>
          <span className="sr-only">Elapsed </span>
          {formatElapsed(elapsed)}
        </span>
        {onAnswerNow && researching && (
          <button
            type="button"
            className="conv-stream__answer-now"
            onClick={onAnswerNow}
            disabled={answerNowSent}
            title="Stop researching and write the answer from what has been found so far"
          >
            {answerNowSent ? "Answering…" : "Answer now"}
          </button>
        )}
        {onStop && (
          <button type="button" className="conv-stream__stop" onClick={onStop}>
            <svg width="9" height="9" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
              <rect x="3" y="3" width="18" height="18" rx="3" />
            </svg>
            Stop
          </button>
        )}
      </div>

      <ol className="conv-stream__steps" aria-hidden="true">
        {steps.map((s) => (
          <li key={s.id} className={`conv-stream__step conv-stream__step--${s.state}`}>
            <span className="conv-stream__step-mark">
              <span className="conv-stream__step-node">
                {s.state === "done" && (
                  <svg width="9" height="9" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <polyline points="20 6 9 17 4 12" />
                  </svg>
                )}
              </span>
              <span className="conv-stream__step-line" />
            </span>
            <span className="conv-stream__step-label">{STEP_LABEL[s.id]}</span>
          </li>
        ))}
      </ol>

      <p className={`conv-stream__hint${slow || warming ? " conv-stream__hint--notice" : ""}`}>
        {hint}
      </p>

      {agentSteps && (agentSteps.length > 1 || stages.research !== "pending") && (
        // What research has done so far, newest last: the reader can see why
        // this answer takes longer, and what it is drawing on.
        <ol className="conv-stream__agent" aria-label="Research steps">
          {agentSteps.map((s) => (
            <li key={s.step} className={`conv-stream__agent-step conv-stream__agent-step--${s.status}`}>
              {/* One box beside the dot: the result runs on after the label
                  and both wrap under the label's first word, not the dot. */}
              <span className="conv-stream__agent-text">
                <span className="conv-stream__agent-label">{s.label}</span>
                {s.result && <span className="conv-stream__agent-result">{s.result}</span>}
              </span>
            </li>
          ))}
        </ol>
      )}

      {papers.length > 0 && (
        <div className="conv-stream__found">
          <p className="conv-stream__found-title">
            Found {sources!.length} passage{sources!.length === 1 ? "" : "s"} in {papers.length} paper{papers.length === 1 ? "" : "s"}
          </p>
          <ul className="conv-stream__found-list">
            {papers.slice(0, SHOWN).map((p) => {
              const title = displayTitle(p.description || p.file_name);
              return <li key={p.doc_id} title={title}>{title}</li>;
            })}
            {papers.length > SHOWN && (
              <li className="conv-stream__found-more">and {papers.length - SHOWN} more</li>
            )}
          </ul>
        </div>
      )}

      {showDraft ? (
        // Self-review holds the draft back until it is checked; its summary is
        // something real to read in the meantime instead of grey bars.
        <div className="conv-stream__draft">
          <p className="conv-stream__draft-label">Draft summary</p>
          <p className="conv-stream__draft-text">{draft}</p>
          <div className="conv-stream__ghost conv-stream__ghost--short" aria-hidden="true">
            <span style={{ width: "94%" }} />
            <span style={{ width: "70%" }} />
          </div>
        </div>
      ) : (
        /* The answer's own measure, held while it is written, so the page does
           not jump from a status line to a full column of text. */
        <div className="conv-stream__ghost" aria-hidden="true">
          <span style={{ width: "96%" }} />
          <span style={{ width: "88%" }} />
          <span style={{ width: "92%" }} />
          <span style={{ width: "64%" }} />
        </div>
      )}
    </div>
  );
}
