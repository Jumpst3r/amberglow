import type { AgentStep, PipelineStage, StageStatus, StreamPlan } from "../hooks/useStreamingConversation";

/** The entries of the rail's progress timeline
 *  (components/conversation/ActivityTimeline.tsx). */

export type NodeState = "active" | "done" | "failed" | "skipped";

export interface TimelineNode {
  id: string;
  kind: "plan" | "read" | "search" | "step" | "research" | "rank" | "shortlist" | "write" | "review";
  state: NodeState;
  title: string;
  detail?: string;
  queries?: string[];
  step?: AgentStep;
  /** A step whose papers the shortlist repeats shows its result line only. */
  collapsed?: boolean;
}

const RESEARCH_REASON: Record<string, string> = {
  deepen: "The question needs more than one search.",
  beyond_library: "The question reaches beyond your library.",
  thin_evidence: "The first search found too little to answer well.",
  no_evidence: "Your library had nothing that answers this.",
  requested: "You asked for this to be researched further.",
};

const on = (s: StageStatus | undefined) => s === "running" || s === "done";

/** The timeline's nodes, from the stream's state. Pure, for tests. */
export function timelineNodes(input: {
  plan: StreamPlan | null;
  stages: Record<PipelineStage, StageStatus>;
  agentSteps: AgentStep[];
  researchReason: string | null;
  shortlistCount: number;
  critiqueIteration?: number | null;
}): TimelineNode[] {
  const { plan, stages, agentSteps, researchReason, shortlistCount, critiqueIteration } = input;
  const nodes: TimelineNode[] = [];
  const researched = on(stages.research);

  if (on(stages.rewrite) || plan) {
    const done = !!plan || stages.rewrite === "done";
    const queries = plan?.queries ?? [];
    nodes.push({
      id: "plan",
      kind: "plan",
      state: done ? "done" : "active",
      title: done ? "Understood the question" : "Understanding the question",
      detail: plan?.standalone ? `Read as “${plan.standalone}”` : undefined,
      queries: queries.length > 0 ? queries : undefined,
    });
  }
  if (on(stages.read)) {
    nodes.push({
      id: "read",
      kind: "read",
      state: stages.read === "done" ? "done" : "active",
      title: stages.read === "done" ? "Read the papers in full" : "Reading the papers in full",
    });
  }

  const [first, ...rest] = agentSteps;
  const stepNode = (s: AgentStep): TimelineNode => ({
    id: `step-${s.step}`,
    kind: "step",
    state: s.status === "running" ? "active" : s.status,
    title: s.label,
    detail: s.result,
    step: s,
    collapsed: !researched && shortlistCount > 0,
  });
  if (first) {
    nodes.push(stepNode(first));
  } else if (on(stages.search) || on(stages.warming)) {
    // A pipeline that reports no steps (one paper, or an older server).
    const done = stages.rerank === "done";
    nodes.push({ id: "search", kind: "search", state: done ? "done" : "active", title: done ? "Searched your library" : "Searching your library" });
  }
  if (researched) {
    nodes.push({
      id: "research",
      kind: "research",
      state: stages.research === "done" ? "done" : "active",
      title: stages.research === "done" ? "Researched further" : "Researching further",
      detail: researchReason ? RESEARCH_REASON[researchReason] : undefined,
    });
  }
  for (const s of rest) nodes.push(stepNode(s));

  if (shortlistCount > 0) {
    nodes.push({ id: "shortlist", kind: "shortlist", state: "done", title: "Picked the evidence" });
  } else if (stages.research === "done" && on(stages.rerank)) {
    nodes.push({ id: "rank", kind: "rank", state: "active", title: "Ranking everything found" });
  }

  if (on(stages.generating)) {
    const done = stages.generating === "done";
    nodes.push({ id: "write", kind: "write", state: done ? "done" : "active", title: done ? "Wrote the answer" : "Writing the answer" });
  }
  if (on(stages.critique)) {
    const done = stages.critique === "done";
    const pass = critiqueIteration && critiqueIteration > 1 ? ` (pass ${critiqueIteration})` : "";
    nodes.push({
      id: "review",
      kind: "review",
      state: done ? "done" : "active",
      title: (done ? "Checked the draft against the papers" : "Checking the draft against the papers") + pass,
    });
  }
  return nodes;
}
