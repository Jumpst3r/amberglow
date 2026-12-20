import { useEffect, useRef, useState } from "react";
import { stripCiteMarkers } from "../utils/citationHelpers";

/**
 * How a streamed answer is drawn once text in it has been replaced. Blocks
 * (separated by a blank line, "\n\n") before `settled` are drawn as usual;
 * those from `settled` on are drawn in a container of their own for the rest
 * of the answer, so text moved between containers never replays the answer's
 * entrance animation. While a replacement runs, the blocks from `keep` on are
 * the ones fading out ("out") or, once replaced, fading in ("in").
 */
export interface AnswerFade {
  settled: number;
  keep: number;
  phase: "out" | "in" | "settled";
}

export interface SmoothAnswer {
  tldr: string | null;
  markdown: string;
  fade: AnswerFade | null;
}

/** How long a change that removes text waits for the rest of its burst. */
export const SETTLE_MS = 140;
export const FADE_OUT_MS = 200;
export const FADE_IN_MS = 260;

const BLOCK = "\n\n";

/** The text as the reader takes it in: no citation markers, and spacing
 *  that differs only in amount (a marker's space, a trailing newline) is
 *  not a change. */
function visibleText(md: string): string {
  return stripCiteMarkers(md).replace(/\s+/g, " ").trim();
}

/** Whether `next` only adds to what `shown` shows (the reader loses nothing). */
export function onlyAdds(shown: string, next: string): boolean {
  return visibleText(next).startsWith(visibleText(shown));
}

/**
 * How many leading blocks `shown` and `next` share, as the reader sees them.
 * Never splits a code fence: a cut inside one would break both halves.
 */
export function sharedBlocks(shown: string, next: string): number {
  const a = shown.split(BLOCK);
  const b = next.split(BLOCK);
  let k = 0;
  while (k < a.length && k < b.length && visibleText(a[k]) === visibleText(b[k])) k++;
  while (k > 0 && (a.slice(0, k).join(BLOCK).split("```").length - 1) % 2 === 1) k--;
  return k;
}

/** Splits markdown into the blocks drawn as usual, those drawn in the
 *  settled container, and those fading. */
export function splitForFade(md: string, fade: AnswerFade): { head: string; settled: string; fading: string } {
  const blocks = md.split(BLOCK);
  const keep = fade.phase === "settled" ? blocks.length : Math.max(fade.keep, fade.settled);
  return {
    head: blocks.slice(0, fade.settled).join(BLOCK),
    settled: blocks.slice(fade.settled, keep).join(BLOCK),
    fading: blocks.slice(keep).join(BLOCK),
  };
}

function reducedMotion(): boolean {
  return typeof window !== "undefined" && !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
}

/**
 * Follows a streamed answer so that text the reader may already be reading
 * never just blinks into other text. Text that only grows shows at once.
 * When text is taken back or replaced (a part that failed its quote check, a
 * section the verified copy drops), the change first waits briefly for the
 * rest of its burst (a replay of the verified answer arrives as several
 * events), and if text is still lost, the end that changes fades out and its
 * replacement fades in. Meanwhile the old summary stays, so the answer area
 * does not flip back to the progress panel mid-fade.
 */
export function useSmoothAnswer(target: { tldr: string | null; markdown: string }, resetKey?: unknown): SmoothAnswer {
  const [view, setView] = useState<SmoothAnswer>({ ...target, fade: null });
  const viewRef = useRef(view);
  viewRef.current = view;
  const targetRef = useRef(target);
  targetRef.current = target;
  // The running transition: "settle", "out" or "in"; null when idle.
  const phase = useRef<null | "settle" | "out" | "in">(null);
  const timer = useRef<number | null>(null);
  // Where the settled container starts, once a replacement has run.
  const settledAt = useRef<number | null>(null);
  const [tick, setTick] = useState(0);

  const stop = () => {
    if (timer.current !== null) window.clearTimeout(timer.current);
    timer.current = null;
    phase.current = null;
  };
  useEffect(() => stop, []);

  // A new question, or a new attempt at one, starts over at once: the last
  // answer must not linger under it.
  const lastKey = useRef(resetKey);
  if (lastKey.current !== resetKey) {
    lastKey.current = resetKey;
    stop();
    settledAt.current = null;
    const fresh = { ...target, fade: null };
    viewRef.current = fresh;
    setView(fresh);
  }

  useEffect(() => {
    const t = targetRef.current;
    const v = viewRef.current;
    const later = (ms: number, fn: () => void) => {
      timer.current = window.setTimeout(() => { timer.current = null; fn(); }, ms);
    };
    const settledFade = (): AnswerFade | null =>
      settledAt.current === null ? null : { settled: settledAt.current, keep: settledAt.current, phase: "settled" };
    const finish = () => {
      phase.current = null;
      setTick((n) => n + 1); // look again at whatever arrived meanwhile
    };

    if (phase.current === "in") {
      // The replacement keeps streaming in while it fades in.
      if (onlyAdds(v.markdown, t.markdown) && (t.markdown !== v.markdown || t.tldr !== v.tldr)) {
        setView({ tldr: t.tldr ?? v.tldr, markdown: t.markdown, fade: v.fade });
      }
      return;
    }
    if (phase.current !== null) return;

    if (onlyAdds(v.markdown, t.markdown)) {
      if (t.markdown !== v.markdown || t.tldr !== v.tldr) {
        setView({ tldr: t.tldr, markdown: t.markdown, fade: settledFade() });
      }
      return;
    }

    // Text would be lost: wait for the rest of the burst first.
    phase.current = "settle";
    later(SETTLE_MS, () => {
      const t2 = targetRef.current;
      const shown = viewRef.current;
      if (onlyAdds(shown.markdown, t2.markdown) || reducedMotion()) {
        setView({ tldr: t2.tldr, markdown: t2.markdown, fade: settledFade() });
        finish();
        return;
      }
      const keep = sharedBlocks(shown.markdown, t2.markdown);
      const settled = Math.min(settledAt.current ?? keep, keep);
      settledAt.current = settled;
      phase.current = "out";
      setView({ ...shown, fade: { settled, keep, phase: "out" } });
      later(FADE_OUT_MS, () => {
        const t3 = targetRef.current;
        const k = Math.max(settled, Math.min(keep, sharedBlocks(shown.markdown, t3.markdown)));
        const rest = t3.markdown.split(BLOCK).slice(k).join(BLOCK);
        if (!visibleText(rest).trim()) {
          setView({ tldr: t3.tldr, markdown: t3.markdown, fade: settledFade() });
          finish();
          return;
        }
        phase.current = "in";
        setView({ tldr: t3.tldr ?? shown.tldr, markdown: t3.markdown, fade: { settled, keep: k, phase: "in" } });
        later(FADE_IN_MS, () => {
          const t4 = targetRef.current;
          setView((cur) => (onlyAdds(cur.markdown, t4.markdown)
            ? { tldr: t4.tldr, markdown: t4.markdown, fade: settledFade() }
            : { ...cur, fade: settledFade() }));
          finish();
        });
      });
    });
  }, [target.markdown, target.tldr, tick]);

  return view;
}
