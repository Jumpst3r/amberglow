import { describe, expect, it } from "vitest";
import { TRACE_LEAD, TRACE_SLEIGH, createState, finished, flightFor, step } from "./sleighSim";

const deg = (r: number) => (r * 180) / Math.PI;

/** Flies a whole crossing at 60 frames a second and records what it did. */
function fly(width: number, height: number, compact: boolean) {
  const f = flightFor(width, height, compact);
  const s = createState(f);
  const frames: { lead: number; deer: number; sleigh: number; speed: number; pitch: number[]; xs: number[]; y: number }[] = [];
  let n = 0;
  while (!finished(s, f) && n < 60 * 60) {
    step(s, f, 1 / 60);
    n++;
    frames.push({
      lead: Math.hypot(s.lead.x - s.deer.x, s.lead.y - s.deer.y),
      deer: Math.hypot(s.deer.x - s.sleigh.x, s.deer.y - s.sleigh.y),
      sleigh: 0,
      speed: s.lead.vx,
      pitch: [s.lead.angle, s.deer.angle, s.sleigh.angle],
      xs: [s.lead.x, s.deer.x, s.sleigh.x],
      y: s.lead.y,
    });
  }
  return { f, s, frames, seconds: n / 60 };
}

describe.each([
  ["laptop", 1100, 900, false],
  ["phone", 390, 844, true],
])("the sleigh's flight on a %s", (_name, width, height, compact) => {
  const { f, s, frames, seconds } = fly(width, height, compact);

  it("crosses and finishes in a sensible time", () => {
    expect(finished(s, f)).toBe(true);
    expect(seconds).toBeGreaterThan(f.duration * 0.7);
    expect(seconds).toBeLessThan(f.duration * 2);
    expect(frames.every((fr) => [...fr.xs, fr.y, ...fr.pitch].every(Number.isFinite))).toBe(true);
  });

  it("never stretches a trace past its slack", () => {
    for (const fr of frames) {
      expect(fr.lead).toBeLessThanOrEqual(TRACE_LEAD * f.scale * 1.08 + 0.01);
      expect(fr.deer).toBeLessThanOrEqual(TRACE_SLEIGH * f.scale * 1.1 + 0.01);
    }
  });

  it("keeps the team in order, lead first, sleigh last", () => {
    for (const fr of frames) {
      expect(fr.xs[0]).toBeGreaterThan(fr.xs[1]);
      expect(fr.xs[1]).toBeGreaterThan(fr.xs[2]);
    }
  });

  it("pitches gently and turns smoothly", () => {
    let prev = frames[0].pitch;
    for (const fr of frames) {
      fr.pitch.forEach((a, i) => {
        expect(Math.abs(deg(a))).toBeLessThanOrEqual(24.01);
        expect(Math.abs(deg(a - prev[i]))).toBeLessThan(2.5);
      });
      prev = fr.pitch;
    }
  });

  it("flies faster low in the dive than over a crest", () => {
    const speeds = frames.slice(10, -10).map((fr) => fr.speed);
    expect(Math.max(...speeds) / Math.min(...speeds)).toBeGreaterThan(1.15);
  });

  it("starts and ends off-screen", () => {
    expect(frames[0].xs[0]).toBeLessThan(0);
    expect(frames[frames.length - 1].xs[2]).toBeGreaterThan(width);
  });
});
