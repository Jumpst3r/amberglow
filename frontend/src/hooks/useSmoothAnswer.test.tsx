// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FADE_IN_MS, FADE_OUT_MS, SETTLE_MS, onlyAdds, sharedBlocks, splitForFade, useSmoothAnswer } from "./useSmoothAnswer";

describe("block helpers", () => {
  it("treats growth as adding, ignoring citation markers", () => {
    expect(onlyAdds("It is quad", "It is quadratic {cite:0}.")).toBe(true);
    expect(onlyAdds("It is quadratic.", "It is quadratic {cite:0}.")).toBe(false);
    expect(onlyAdds("Made up", "")).toBe(false);
    expect(onlyAdds("Part one\n", "Part one\n\nPart two")).toBe(true);
    expect(onlyAdds("Claim {cite:1} here", "Claim here and more")).toBe(true);
  });

  it("finds the blocks both texts share, never cutting a code fence", () => {
    expect(sharedBlocks("A\n\nB\n\nC", "A\n\nB\n\nX")).toBe(2);
    expect(sharedBlocks("A\n\nB", "")).toBe(0);
    expect(sharedBlocks("```\ncode\n\nmore\n```\n\nB", "```\ncode\n\nother")).toBe(0);
  });

  it("splits for drawing", () => {
    expect(splitForFade("A\n\nB\n\nC", { settled: 1, keep: 2, phase: "out" })).toEqual({ head: "A", settled: "B", fading: "C" });
    expect(splitForFade("A\n\nB\n\nC", { settled: 1, keep: 1, phase: "settled" })).toEqual({ head: "A", settled: "B\n\nC", fading: "" });
  });
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type Target = { tldr: string | null; markdown: string };
let root: Root | null = null;

function run(initial: Target) {
  const result: { current: ReturnType<typeof useSmoothAnswer> } = { current: null as never };
  function Probe({ t, k }: { t: Target; k?: unknown }) {
    result.current = useSmoothAnswer(t, k);
    return null;
  }
  const el = document.createElement("div");
  root = createRoot(el);
  act(() => { root!.render(<Probe t={initial} />); });
  return {
    result,
    rerender: ({ t, k }: { t: Target; k?: unknown }) => act(() => { root!.render(<Probe t={t} k={k} />); }),
  };
}

describe("useSmoothAnswer", () => {
  beforeEach(() => { vi.useFakeTimers(); });
  afterEach(() => { act(() => root?.unmount()); root = null; vi.useRealTimers(); });

  it("shows growing text at once", () => {
    const h = run({ tldr: "S", markdown: "One" });
    h.rerender({ t: { tldr: "S", markdown: "One two" } });
    expect(h.result.current).toEqual({ tldr: "S", markdown: "One two", fade: null });
  });

  it("absorbs a burst that ends where it started (a replayed verified answer)", () => {
    const h = run({ tldr: "S", markdown: "Part one\n\nPart two" });
    h.rerender({ t: { tldr: "S", markdown: "Part one" } });
    expect(h.result.current.markdown).toBe("Part one\n\nPart two");
    h.rerender({ t: { tldr: "S", markdown: "Part one\n\nPart two" } });
    act(() => { vi.advanceTimersByTime(SETTLE_MS); });
    expect(h.result.current).toEqual({ tldr: "S", markdown: "Part one\n\nPart two", fade: null });
  });

  it("fades out a part taken back, then fades in what replaces it", () => {
    const h = run({ tldr: "S", markdown: "Kept\n\nMade up" });
    h.rerender({ t: { tldr: "S", markdown: "Kept" } });
    act(() => { vi.advanceTimersByTime(SETTLE_MS); });
    expect(h.result.current.fade).toEqual({ settled: 1, keep: 1, phase: "out" });
    expect(h.result.current.markdown).toBe("Kept\n\nMade up");

    h.rerender({ t: { tldr: "S", markdown: "Kept\n\nChecked" } });
    act(() => { vi.advanceTimersByTime(FADE_OUT_MS); });
    expect(h.result.current).toEqual({ tldr: "S", markdown: "Kept\n\nChecked", fade: { settled: 1, keep: 1, phase: "in" } });

    h.rerender({ t: { tldr: "S", markdown: "Kept\n\nChecked more" } });
    expect(h.result.current.markdown).toBe("Kept\n\nChecked more");
    act(() => { vi.advanceTimersByTime(FADE_IN_MS); });
    expect(h.result.current.fade).toEqual({ settled: 1, keep: 1, phase: "settled" });
  });

  it("keeps the summary up until a whole draft has faded out", () => {
    const h = run({ tldr: "Draft", markdown: "Made up" });
    h.rerender({ t: { tldr: null, markdown: "" } });
    act(() => { vi.advanceTimersByTime(SETTLE_MS); });
    expect(h.result.current.tldr).toBe("Draft");
    act(() => { vi.advanceTimersByTime(FADE_OUT_MS); });
    expect(h.result.current).toEqual({ tldr: null, markdown: "", fade: { settled: 0, keep: 0, phase: "settled" } });
  });

  it("starts over at once for a new question", () => {
    const h = run({ tldr: "Old", markdown: "Old answer" });
    h.rerender({ t: { tldr: null, markdown: "" }, k: 2 });
    expect(h.result.current).toEqual({ tldr: null, markdown: "", fade: null });
  });
});
