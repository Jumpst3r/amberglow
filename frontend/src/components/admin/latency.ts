// The phases of an answer and how to lay one answer's stage timings out as a
// waterfall. The backend splits timings into exclusive phases for the
// aggregate figures (db.ExclusivePhases); this file mirrors that split for a
// single answer, and places each stage on a time axis.

import { OTHER } from "./chartTokens";

export interface PhaseDef {
  key: string;
  label: string;
  color: string;
  hint: string;
}

/** Exclusive phases in the order they run; they stack to the total. */
export const PHASES: PhaseDef[] = [
  { key: "contextualize", label: "Follow-up context", color: "var(--viz-5)", hint: "folding the previous question into this one" },
  { key: "rewrite", label: "Query rewrite", color: "var(--viz-1)", hint: "turning the question into search queries" },
  { key: "search", label: "Search", color: "var(--viz-2)", hint: "embedding and vector search" },
  { key: "rerank", label: "Rerank", color: "var(--viz-3)", hint: "scoring candidates for relevance" },
  { key: "read", label: "Read papers", color: "var(--viz-2)", hint: "loading whole papers (full-text answers)" },
  { key: "generate", label: "Generate", color: "var(--viz-4)", hint: "writing the answer, less self-critique" },
  { key: "critique", label: "Self-critique", color: "var(--viz-6)", hint: "reviewing and revising the draft" },
  { key: "other", label: "Other", color: OTHER, hint: "context assembly, citation checks and overhead between stages" },
];

export const PHASE_BY_KEY: Record<string, PhaseDef> = Object.fromEntries(PHASES.map((p) => [p.key, p]));

export const WARMING: PhaseDef = { key: "warming", label: "Index warm-up", color: OTHER, hint: "waiting for the vector index to wake (overlaps the other stages)" };

export const PIPELINE_LABEL: Record<string, string> = {
  multi_doc: "Library search",
  single_doc: "One paper",
  full_context: "Whole papers",
  unknown: "Not recorded",
};

/** Same split as the backend's db.ExclusivePhases. */
export function exclusivePhases(t: Record<string, number>): Record<string, number> {
  const out: Record<string, number> = {};
  let covered = 0;
  const add = (k: string, v: number | undefined) => {
    if (v && v > 0) {
      out[k] = v;
      covered += v;
    }
  };
  for (const k of ["contextualize", "rewrite", "search", "rerank", "read"]) add(k, t[k]);
  const gen = t.generating ?? 0;
  const crit = Math.min(t.critique ?? 0, gen > 0 ? gen : Infinity);
  if (gen > 0) add("generate", gen - crit);
  add("critique", crit);
  const rest = (t.total ?? 0) - covered;
  if (rest > 0) out.other = rest;
  return out;
}

export interface WaterfallBar {
  key: string;
  label: string;
  color: string;
  hint: string;
  start: number;
  duration: number;
  /** Drawn behind the others: it overlaps them. */
  overlaps?: boolean;
}

/** Stage keys as the pipeline records them, in running order. */
const STAGE_ORDER = ["warming", "contextualize", "rewrite", "search", "rerank", "read", "generating", "critique"];

const STAGE_DEF: Record<string, PhaseDef> = {
  ...PHASE_BY_KEY,
  warming: WARMING,
  generating: { key: "generating", label: "Generate", color: "var(--viz-4)", hint: "writing the answer (self-critique included)" },
};

/**
 * One bar per recorded stage, placed at the time it began. Answers saved
 * before start offsets were recorded are laid end to end in running order
 * (approximate: the gaps between stages are unknown, and warm-up, which
 * overlaps, cannot be placed and is left out).
 */
export function waterfall(timings: Record<string, number>, offsets?: Record<string, number>): { bars: WaterfallBar[]; exact: boolean } {
  const exact = !!offsets && Object.keys(offsets).length > 0;
  const bars: WaterfallBar[] = [];
  let cursor = 0;
  for (const k of STAGE_ORDER) {
    const d = timings[k];
    if (!d || d <= 0) continue;
    const def = STAGE_DEF[k];
    let start: number;
    if (exact && offsets![k] != null) {
      start = offsets![k];
    } else if (exact || k === "warming") {
      continue;
    } else if (k === "critique") {
      // Critique runs at the end of generation.
      const gen = bars.find((b) => b.key === "generating");
      start = gen ? Math.max(gen.start, gen.start + gen.duration - d) : cursor;
    } else {
      start = cursor;
      cursor += d;
    }
    bars.push({ key: k, label: def.label, color: def.color, hint: def.hint, start, duration: d, overlaps: k === "warming" });
  }
  return { bars, exact };
}

/** The phase an answer spent most of its time in. */
export function dominantPhase(t: Record<string, number>): PhaseDef | null {
  let best: [string, number] | null = null;
  for (const [k, v] of Object.entries(exclusivePhases(t))) if (!best || v > best[1]) best = [k, v];
  return best ? PHASE_BY_KEY[best[0]] ?? null : null;
}
