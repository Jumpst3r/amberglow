/**
 * The flight of the holiday sleigh on the ask page (HolidaySleigh.tsx), as a
 * small simulation rather than keyframes.
 *
 * The lead reindeer flies a course: it swoops in from above the left edge,
 * dives, glides over two soft hills and climbs away off the right edge. Its
 * speed along the course follows the height it trades, as a glider's or a
 * sledge's does (v² = v₀² + 2gΔh): quickest at the bottom of the dive,
 * slowest over a crest. Everything behind it is pulled, not placed. The second reindeer and the
 * sleigh each chase a point one harness-length behind what pulls them, on an
 * underdamped spring, and a trace that would stretch past its length is
 * pulled taut. So the team lags into every turn, overshoots a little and
 * settles, and the heavier sleigh swings more than the reindeer do.
 *
 * Santa's hat tip is a spring of its own in the sleigh's frame, pushed by the
 * sleigh's acceleration: it flops back as the team climbs and forward as it
 * dips.
 *
 * Units are CSS pixels and seconds. Nothing here touches the DOM.
 */

export interface Body {
  x: number;
  y: number;
  vx: number;
  vy: number;
  /** Heading in radians, 0 = flying right, positive = nose down. */
  angle: number;
}

export interface Flight {
  width: number;
  height: number;
  /** Drawing scale of the team; the harness lengths scale with it. */
  scale: number;
  /** The height the lead flies at mid-way, px from the top. */
  baseY: number;
  /** How deep the course's swoops are, px per art unit of the desktop course. */
  amp: number;
  /** Seconds from entering on the left to leaving on the right, at cruising speed. */
  duration: number;
  /** How far off each edge the lead starts and ends, px. */
  margin: number;
}

export interface SleighState {
  t: number;
  /** The lead's distance along the course, horizontal px from the start. */
  run: number;
  lead: Body;
  deer: Body;
  sleigh: Body;
  /** Gallop cycle, radians; it runs faster the faster the team flies. */
  phase: number;
  /** Hat tip offset from the hat's base, in the sleigh's own frame (art units). */
  hat: { x: number; y: number; vx: number; vy: number };
  /** The sleigh's acceleration in the last step, px/s², for the hat. */
  ax: number;
  ay: number;
}

/** Distance between the lead's and the second reindeer's origins, art units. */
export const TRACE_LEAD = 50;
/** Distance between the second reindeer's and the sleigh's origins, art units. */
export const TRACE_SLEIGH = 62;
/** Where the hat tip rests relative to the hat's base, art units: back and a
 *  little down, a floppy hat. */
export const HAT_REST = { x: -10.5, y: -6.5 };

const MAX_PITCH = (24 * Math.PI) / 180;

export function flightFor(width: number, height: number, compact: boolean): Flight {
  const scale = compact ? 0.62 : 1;
  return {
    width,
    height,
    scale,
    baseY: compact ? 36 : Math.min(130, Math.max(80, height * 0.14)),
    // The phone's band above the heading is shallow: a flatter course.
    amp: compact ? 0.3 : 1,
    // About 120 px/s on a laptop, never so quick it darts or so slow it drags.
    duration: Math.min(20, Math.max(compact ? 8 : 11, width / 120)),
    margin: 240 * scale,
  };
}

function smoothstep(a: number, b: number, x: number): number {
  const u = Math.min(1, Math.max(0, (x - a) / (b - a)));
  return u * u * (3 - 2 * u);
}

function bump(q: number, at: number, width: number): number {
  const d = (q - at) / width;
  return Math.exp(-d * d);
}

/** The course's height at horizontal position `x`, px from the top. */
export function courseY(f: Flight, x: number): number {
  const q = (x + f.margin) / (f.width + 2 * f.margin);
  const k = f.amp;
  return (
    f.baseY -
    64 * k * (1 - smoothstep(0.02, 0.36, q)) + // swoops in from above
    30 * k * bump(q, 0.44, 0.1) - // the dive's low point
    14 * k * bump(q, 0.6, 0.08) + // over a hill
    10 * k * bump(q, 0.7, 0.06) - // a last dip
    110 * k * smoothstep(0.7, 1.02, q) // and away, climbing
  );
}

/** Height traded for speed, g in px/s² of the desktop course. */
const G = 420;

/** The lead's horizontal speed at height `y`: faster the lower it flies.
 *  Heights are measured on the desktop course, so the phone's flatter one
 *  keeps the same rhythm of surge and ease. */
function cruiseSpeed(f: Flight, y: number): number {
  const v0 = (f.width + 2 * f.margin) / f.duration;
  const v2 = v0 * v0 + 2 * G * ((y - f.baseY) / f.amp);
  return Math.min(1.45 * v0, Math.max(0.6 * v0, Math.sqrt(Math.max(0, v2))));
}

function clampPitch(a: number): number {
  return Math.max(-MAX_PITCH, Math.min(MAX_PITCH, a));
}

/** Eases `from` toward `to` at `rate` per second, framerate-independent. */
function approach(from: number, to: number, rate: number, dt: number): number {
  return from + (to - from) * (1 - Math.exp(-rate * dt));
}

export function createState(f: Flight): SleighState {
  const x0 = -f.margin;
  const p0 = { x: x0, y: courseY(f, x0) };
  const vx = cruiseSpeed(f, p0.y);
  const vy = (courseY(f, x0 + 1) - p0.y) * vx;
  const angle = clampPitch(Math.atan2(vy, vx));
  const l1 = TRACE_LEAD * f.scale;
  const l2 = TRACE_SLEIGH * f.scale;
  const lead = { x: p0.x, y: p0.y, vx, vy, angle };
  const deer = { x: p0.x - l1, y: p0.y + 2 * f.scale, vx, vy, angle };
  const sleigh = { x: deer.x - l2, y: deer.y + 6 * f.scale, vx, vy, angle };
  return { t: 0, run: 0, lead, deer, sleigh, phase: 0, hat: { ...HAT_REST, vx: 0, vy: 0 }, ax: 0, ay: 0 };
}

/**
 * Pulls `body` toward the point `length` behind `puller` (plus `drop` below
 * it), on a spring of stiffness `k` and damping ratio `zeta`, then keeps the
 * trace from stretching past `length * slack`.
 */
function follow(body: Body, puller: Body, length: number, drop: number, k: number, zeta: number, slack: number, dt: number) {
  const hx = Math.cos(puller.angle);
  const hy = Math.sin(puller.angle);
  const tx = puller.x - hx * length;
  const ty = puller.y - hy * length + drop;
  const c = 2 * zeta * Math.sqrt(k);
  body.vx += (k * (tx - body.x) - c * (body.vx - puller.vx)) * dt;
  body.vy += (k * (ty - body.y) - c * (body.vy - puller.vy)) * dt;
  body.x += body.vx * dt;
  body.y += body.vy * dt;

  const dx = body.x - puller.x;
  const dy = body.y - puller.y;
  const d = Math.hypot(dx, dy);
  const max = length * slack;
  if (d > max) {
    // Taut: put the body back on the trace and drop the velocity that was
    // stretching it.
    const nx = dx / d;
    const ny = dy / d;
    body.x = puller.x + nx * max;
    body.y = puller.y + ny * max;
    const away = (body.vx - puller.vx) * nx + (body.vy - puller.vy) * ny;
    if (away > 0) {
      body.vx -= away * nx;
      body.vy -= away * ny;
    }
  }
}

const SUBSTEP = 1 / 240;

/** Advances the flight by `dt` seconds (in fixed substeps). */
export function step(s: SleighState, f: Flight, dt: number): void {
  let left = Math.min(dt, 1 / 20); // a stalled tab does not fling the team
  while (left > 1e-9) {
    const h = Math.min(SUBSTEP, left);
    left -= h;
    substep(s, f, h);
  }
}

function substep(s: SleighState, f: Flight, h: number): void {
  s.t += h;
  const { lead, deer, sleigh } = s;

  // The lead keeps to the course at the speed its height allows; a little
  // ripple on top is the beat of its stride.
  s.run += cruiseSpeed(f, lead.y) * h;
  const x = -f.margin + s.run;
  const y = courseY(f, x) + 1.6 * f.scale * Math.sin(s.phase * 2);
  lead.vx = (x - lead.x) / h;
  lead.vy = (y - lead.y) / h;
  lead.x = x;
  lead.y = y;
  lead.angle = approach(lead.angle, clampPitch(Math.atan2(lead.vy, lead.vx)), 6, h);

  follow(deer, lead, TRACE_LEAD * f.scale, 2 * f.scale, 34, 0.5, 1.08, h);
  deer.angle = approach(deer.angle, clampPitch(Math.atan2(deer.vy, deer.vx)), 5, h);

  const svx = sleigh.vx;
  const svy = sleigh.vy;
  follow(sleigh, deer, TRACE_SLEIGH * f.scale, 7 * f.scale, 16, 0.34, 1.1, h);
  // The sleigh noses along its trace as well as along its path: it is towed.
  const towed = Math.atan2(deer.y - sleigh.y, deer.x - sleigh.x);
  const moving = Math.atan2(sleigh.vy, sleigh.vx);
  sleigh.angle = approach(sleigh.angle, clampPitch(0.55 * towed + 0.45 * moving), 4, h);
  s.ax = approach(s.ax, (sleigh.vx - svx) / h, 30, h);
  s.ay = approach(s.ay, (sleigh.vy - svy) / h, 30, h);

  // Gallop: about 1.5 strides a second at cruising speed.
  const speed = Math.hypot(lead.vx, lead.vy) / f.scale;
  s.phase += h * (6.5 + speed * 0.025);

  // The hat tip, in the sleigh's frame: the sleigh's acceleration pushes it
  // the other way, a spring brings it back.
  const ca = Math.cos(-sleigh.angle);
  const sa = Math.sin(-sleigh.angle);
  const alx = (s.ax * ca - s.ay * sa) / f.scale;
  const aly = (s.ax * sa + s.ay * ca) / f.scale;
  const hat = s.hat;
  const k = 140;
  const c = 2 * 0.32 * Math.sqrt(k);
  hat.vx += (k * (HAT_REST.x - hat.x) - c * hat.vx - alx * 0.09) * h;
  hat.vy += (k * (HAT_REST.y - hat.y) - c * hat.vy - aly * 0.09 + 4) * h;
  hat.x += hat.vx * h;
  hat.y += hat.vy * h;
  // The cloth has a length: the tip stays between 6 and 14 units from the base.
  const r = Math.hypot(hat.x, hat.y);
  if (r > 14) { hat.x *= 14 / r; hat.y *= 14 / r; }
  if (r < 6 && r > 0) { hat.x *= 6 / r; hat.y *= 6 / r; }
}

/** Whether the whole team, sleigh last, is off the right edge (or the flight is long over). */
export function finished(s: SleighState, f: Flight): boolean {
  return (s.sleigh.x > f.width + 70 * f.scale && s.t > f.duration * 0.3) || s.t > f.duration * 2;
}
