// The thresholds behind every coloured badge in the console, kept in one place
// so the overview and the detail pages agree on what "healthy" means. They are
// rules of thumb, not industry standards; the pages say so where they show them.

import type { Tone } from "./ui";

/**
 * Below this many calls or questions a rate says little: one failure in three
 * calls is 33%. Small samples never read as "Poor", and pages show the counts
 * ("9 of 9") rather than a percentage.
 */
export const MIN_SAMPLE = 20;

/** The verdict for a small sample: worth a look when most of it went wrong,
 *  otherwise no verdict at all. */
function smallSampleTone(rate: number, n: number): Tone {
  return n >= 5 && rate >= 0.5 ? "warn" : "neutral";
}

/**
 * Median best-source rerank score. Below the pipeline's relevance threshold
 * the typical answer is built from sources the reranker itself judged
 * irrelevant; three times the threshold is where answers are reliably
 * grounded in practice.
 */
export function top1Tone(median: number, threshold: number, scored: number): Tone {
  if (scored === 0) return "neutral";
  if (scored < MIN_SAMPLE) return scored >= 5 && median < threshold ? "warn" : "neutral";
  if (median < threshold) return "bad";
  if (median < threshold * 3) return "warn";
  return "good";
}

/** Share of queries whose best source falls below the relevance threshold. */
export function weakRateTone(rate: number, scored: number): Tone {
  if (scored === 0) return "neutral";
  if (scored < MIN_SAMPLE) return smallSampleTone(rate, scored);
  if (rate <= 0.1) return "good";
  if (rate <= 0.25) return "warn";
  return "bad";
}

/** Share of third-party API calls that did not return 2xx. */
export function apiErrorTone(rate: number, total: number): Tone {
  if (total === 0) return "neutral";
  if (total < MIN_SAMPLE) return smallSampleTone(rate, total);
  if (rate <= 0.02) return "good";
  if (rate <= 0.1) return "warn";
  return "bad";
}

export const TONE_WORD: Record<Tone, string> = {
  good: "Healthy",
  warn: "Watch",
  bad: "Poor",
  info: "Info",
  neutral: "No data",
};
