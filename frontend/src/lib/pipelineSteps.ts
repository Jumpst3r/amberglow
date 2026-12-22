import type { AgentStep, PipelineStage, StageStatus } from "../hooks/useStreamingConversation";

/**
 * The steps an answer's loading state shows, derived from the stage events
 * the server actually sent. Kept apart from the component so it can be
 * tested on its own.
 */
type StepId = "understand" | "search" | "research" | "rank" | "read" | "write" | "review";
type StepState = "done" | "active" | "pending";

// Short, plain words: a reader should not need to know what reranking is.
export const STEP_LABEL: Record<StepId, string> = {
  understand: "Understand",
  search: "Search",
  research: "Research",
  rank: "Shortlist",
  read: "Read",
  write: "Write",
  review: "Check",
};

// What the caption says while each step is the active one.
export const STEP_CAPTION: Record<StepId, string> = {
  understand: "Working out what to search for",
  search: "Searching your library",
  research: "Gathering more evidence",
  rank: "Picking the most relevant passages",
  read: "Reading the papers in full",
  write: "Writing the answer",
  review: "Checking the draft against the sources",
};

const isOn = (s: StageStatus) => s === "running" || s === "done";

export interface Step { id: StepId; state: StepState }

export function deriveSteps(stages: Record<PipelineStage, StageStatus>, selfCritique?: boolean): Step[] {
  // A few short papers are read whole instead of searched (the "read" stage).
  const fullText = isOn(stages.read);
  const reviewing = isOn(stages.critique) || !!selfCritique;
  // When the server decides one search is not enough, it gathers more
  // evidence and then shortlists everything found once more. The first
  // search's own shortlist is folded into Search.
  const researching = !fullText && isOn(stages.research);
  const ids: StepId[] = fullText
    ? ["understand", "read", "write"]
    : researching
      ? ["understand", "search", "research", "rank", "write"]
      : ["understand", "search", "rank", "write"];
  if (reviewing) ids.push("review");

  const searchOn = isOn(stages.search) || stages.warming === "running";
  const reached: Record<StepId, boolean> = {
    understand: true,
    search: searchOn,
    research: isOn(stages.research),
    rank: researching
      ? stages.research === "done"
      : isOn(stages.rerank) || stages.search === "done",
    read: fullText,
    write: isOn(stages.generating) || isOn(stages.critique),
    review: isOn(stages.critique),
  };
  // The furthest step reached is the active one; everything before it is done.
  let active = 0;
  ids.forEach((id, i) => { if (reached[id]) active = i; });
  // Writing ends before reviewing starts only when there is no review.
  if (ids[active] === "write" && stages.generating === "done" && !reviewing) active = ids.length;
  return ids.map((id, i) => ({ id, state: i < active ? "done" : i === active ? "active" : "pending" }));
}

/** What an answer in progress is doing now, in a few words: the active
 *  step's caption, the research action under way while research runs, and
 *  the review pass when the draft is checked more than once. */
export function liveCaption(
  stages: Record<PipelineStage, StageStatus>,
  steps: Step[],
  agentSteps?: AgentStep[],
  critiqueIteration?: number | null,
): string {
  const activeStep = steps.find((s) => s.state === "active")?.id ?? "write";
  if (stages.warming === "running") return STEP_CAPTION.search;
  const runningAction = [...(agentSteps ?? [])].reverse().find((s) => s.status === "running");
  if (activeStep === "research" && runningAction) return runningAction.label;
  if (activeStep === "review" && critiqueIteration && critiqueIteration > 1) {
    return `${STEP_CAPTION.review} (pass ${critiqueIteration})`;
  }
  return STEP_CAPTION[activeStep];
}

// When an answer counts as slow: the expectation grows with the steps the
// answer actually runs (self-review can add up to a minute).
const BASE_SLOW_S = 25;
const REVIEW_EXTRA_S = 50;
const REVISION_EXTRA_S = 30;
// Research takes several searches and model calls before the answer starts.
const RESEARCH_EXTRA_S = 90;

export function slowAfterSeconds(steps: Step[], critiqueIteration?: number | null): number {
  const research = steps.some((s) => s.id === "research") ? RESEARCH_EXTRA_S : 0;
  if (!steps.some((s) => s.id === "review")) return BASE_SLOW_S + research;
  const extraRevisions = Math.max(0, (critiqueIteration ?? 1) - 1);
  return BASE_SLOW_S + research + REVIEW_EXTRA_S + extraRevisions * REVISION_EXTRA_S;
}
