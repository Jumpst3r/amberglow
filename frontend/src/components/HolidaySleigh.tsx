import { useEffect, useRef, type Ref } from "react";
import { createState, finished, flightFor, step, type Body } from "../lib/sleighSim";

/**
 * Santa's sleigh and two reindeer crossing the top of the ask page now and
 * then, moved by a small simulation (lib/sleighSim.ts): the lead flies, the
 * rest are towed on their traces. Drawn in one SVG over the whole scene and
 * updated straight on the elements each frame, so React renders it once.
 *
 * The animation frame runs only while the team is in the air (a crossing of
 * 10 to 20 seconds, about once a minute) and only while the page is visible.
 * With reduced motion asked for, it never flies.
 */

/** Seconds before the first crossing, and between crossings. */
const FIRST_DELAY = 2.5;
const GAP = 38;

const SPARKS = 34;

/** Leg roots on the reindeer (art units): near and far, front and back. */
const HIPS = [
  { x: 9.6, y: 1.6, front: true, far: true },
  { x: -10.6, y: 1.2, front: false, far: true },
  { x: 7.6, y: 2.4, front: true, far: false },
  { x: -8.8, y: 2.2, front: false, far: false },
] as const;
const THIGH = 6.4;
const SHIN = 6.2;
const HOOF = 1.7;

function rad(deg: number) {
  return (deg * Math.PI) / 180;
}

type LegEls = { thigh: SVGPathElement | null; shin: SVGPathElement | null; hoof: SVGPathElement | null };

function pt(x: number, y: number) {
  return `${x.toFixed(2)} ${y.toFixed(2)}`;
}

/**
 * Draws a leg at gallop phase `phase`. Angles: 0 = straight down, positive
 * swings forward. The flying gallop: front legs reach out and fold up under
 * the chest, hind legs push out long behind and gather in, the pairs a
 * quarter-cycle apart; the far leg of each pair trails the near one.
 */
function drawLeg(el: LegEls | undefined, hip: (typeof HIPS)[number], phase: number) {
  if (!el?.thigh || !el.shin || !el.hoof) return;
  const u = (Math.sin(phase + (hip.front ? 1.5 : 0) + (hip.far ? 0.5 : 0)) + 1) / 2;
  // Hind legs spend longer stretched out behind: that is the look of flight.
  const uh = Math.pow(u, 1.5);
  const thigh = hip.front ? -6 + 78 * u : -78 + 84 * uh;
  const knee = hip.front ? -14 - 100 * u : 10 + 62 * uh;
  const fet = hip.front ? -20 * u : 26 * uh;
  const a1 = rad(thigh);
  const a2 = rad(thigh + knee);
  const a3 = rad(thigh + knee + fet + (hip.front ? 30 : -30));
  const kx = hip.x + Math.sin(a1) * THIGH;
  const ky = hip.y + Math.cos(a1) * THIGH;
  const fx = kx + Math.sin(a2) * SHIN;
  const fy = ky + Math.cos(a2) * SHIN;
  const hx = fx + Math.sin(a3) * HOOF;
  const hy = fy + Math.cos(a3) * HOOF;
  el.thigh.setAttribute("d", `M${pt(hip.x, hip.y)}L${pt(kx, ky)}`);
  el.shin.setAttribute("d", `M${pt(kx, ky)}L${pt(fx, fy)}`);
  el.hoof.setAttribute("d", `M${pt(fx, fy)}L${pt(hx, hy)}`);
}

/** A point given in a body's art units, in scene pixels. */
function toWorld(b: Body, scale: number, x: number, y: number): [number, number] {
  const c = Math.cos(b.angle);
  const s = Math.sin(b.angle);
  return [b.x + (x * c - y * s) * scale, b.y + (x * s + y * c) * scale];
}

/** A slack trace between two points: it sags more the shorter it is pulled. */
function tracePath(a: [number, number], b: [number, number], length: number): string {
  const d = Math.hypot(b[0] - a[0], b[1] - a[1]);
  const sag = 1.5 + Math.max(0, length - d) * 0.55;
  const mx = (a[0] + b[0]) / 2;
  const my = (a[1] + b[1]) / 2 + sag;
  return `M${a[0].toFixed(1)} ${a[1].toFixed(1)}Q${mx.toFixed(1)} ${my.toFixed(1)} ${b[0].toFixed(1)} ${b[1].toFixed(1)}`;
}

function transform(b: Body, scale: number, bob = 0, tilt = 0): string {
  const deg = (b.angle * 180) / Math.PI + tilt;
  return `translate(${b.x.toFixed(2)} ${(b.y + bob * scale).toFixed(2)}) rotate(${deg.toFixed(2)}) scale(${scale})`;
}

interface Spark { x: number; y: number; vx: number; vy: number; life: number; max: number; r: number }

export default function HolidaySleigh({ compact = false }: { compact?: boolean }) {
  const svgRef = useRef<SVGSVGElement>(null);
  const teamRef = useRef<SVGGElement>(null);
  const leadRef = useRef<SVGGElement>(null);
  const deerRef = useRef<SVGGElement>(null);
  const sleighRef = useRef<SVGGElement>(null);
  const hatRef = useRef<SVGPathElement>(null);
  const pomRef = useRef<SVGCircleElement>(null);
  const traceLeadRef = useRef<SVGPathElement>(null);
  const traceSleighRef = useRef<SVGPathElement>(null);
  const reinRef = useRef<SVGPathElement>(null);
  const legRefs = useRef<LegEls[]>(Array.from({ length: 8 }, () => ({ thigh: null, shin: null, hoof: null })));
  const sparkRefs = useRef<(SVGCircleElement | null)[]>([]);

  useEffect(() => {
    const svg = svgRef.current;
    if (!svg || window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    let raf = 0;
    let timer = 0;
    let stopped = false;

    const onVisible = () => {
      if (!document.hidden) {
        document.removeEventListener("visibilitychange", onVisible);
        fly();
      }
    };
    const schedule = (seconds: number) => {
      timer = window.setTimeout(() => {
        if (stopped) return;
        if (document.hidden) document.addEventListener("visibilitychange", onVisible);
        else fly();
      }, seconds * 1000);
    };

    const fly = () => {
      const box = svg.getBoundingClientRect();
      if (box.width < 200) { schedule(GAP); return; }
      const f = flightFor(box.width, box.height, compact);
      const s = createState(f);
      const sparks: Spark[] = Array.from({ length: SPARKS }, () => ({ x: 0, y: 0, vx: 0, vy: 0, life: 0, max: 1, r: 1 }));
      let next = 0;
      let emit = 0;
      let last = performance.now();
      teamRef.current?.setAttribute("visibility", "visible");

      const frame = (now: number) => {
        if (stopped) return;
        const dt = Math.min(0.05, (now - last) / 1000);
        last = now;
        step(s, f, dt);
        const k = f.scale;

        // Each reindeer bobs on its stride; the lead half a stride ahead.
        const bobLead = Math.sin(s.phase * 2 + 1.1) * 1.1;
        const bobDeer = Math.sin(s.phase * 2 + 2.3) * 1.1;
        leadRef.current?.setAttribute("transform", transform(s.lead, k, bobLead, Math.sin(s.phase + 1) * 2.5));
        deerRef.current?.setAttribute("transform", transform(s.deer, k, bobDeer, Math.sin(s.phase + 2.1) * 2.5));
        sleighRef.current?.setAttribute("transform", transform(s.sleigh, k));
        HIPS.forEach((hip, i) => {
          drawLeg(legRefs.current[i], hip, s.phase);
          drawLeg(legRefs.current[i + 4], hip, s.phase + 1.9);
        });

        // Santa's hat: base fixed on his head, tip where the spring has it.
        // The cone bulges up from the band and droops to the tip.
        const tx = -3 + s.hat.x;
        const ty = -24 + s.hat.y;
        hatRef.current?.setAttribute(
          "d",
          `M-7.6 -23.2C-8.4 -29 ${pt(tx + 1, ty - 5)} ${pt(tx, ty)}C${pt(tx + 3.5, ty - 1)} ${pt(1.2, -29.5)} 1.6 -23.2Z`,
        );
        pomRef.current?.setAttribute("cx", tx.toFixed(2));
        pomRef.current?.setAttribute("cy", ty.toFixed(2));

        // Traces from each reindeer's hindquarters to what it pulls, and
        // Santa's reins to the nearer reindeer's collar.
        traceLeadRef.current?.setAttribute("d", tracePath(toWorld(s.deer, k, 14, -5), toWorld(s.lead, k, -12, 0.5), 30 * k));
        traceSleighRef.current?.setAttribute("d", tracePath(toWorld(s.sleigh, k, 27.5, -4.5), toWorld(s.deer, k, -12, 0.5), 22 * k));
        reinRef.current?.setAttribute("d", tracePath(toWorld(s.sleigh, k, 9.6, -7), toWorld(s.deer, k, 15, -10), 50 * k));

        // Sparkles shed from the runners, drifting down and fading.
        // More of them the faster it goes.
        emit += dt * Math.hypot(s.sleigh.vx, s.sleigh.vy) / (130 * k);
        while (emit > 0.03) {
          emit -= 0.03;
          const sp = sparks[next];
          next = (next + 1) % SPARKS;
          const [x, y] = toWorld(s.sleigh, k, -22 + Math.random() * 14, 14);
          sp.x = x; sp.y = y;
          sp.vx = s.sleigh.vx * 0.12 + (Math.random() - 0.5) * 18;
          sp.vy = (Math.random() - 0.2) * 14;
          sp.max = sp.life = 0.9 + Math.random() * 0.8;
          sp.r = (0.6 + Math.random() * 1.1) * (compact ? 0.8 : 1);
        }
        sparks.forEach((sp, i) => {
          const el = sparkRefs.current[i];
          if (!el) return;
          if (sp.life <= 0) { el.setAttribute("opacity", "0"); return; }
          sp.life -= dt;
          sp.vy += 22 * dt;
          sp.vx *= 1 - 1.5 * dt;
          sp.x += sp.vx * dt;
          sp.y += sp.vy * dt;
          const a = Math.max(0, sp.life / sp.max);
          el.setAttribute("cx", sp.x.toFixed(1));
          el.setAttribute("cy", sp.y.toFixed(1));
          el.setAttribute("r", (sp.r * (0.5 + a * 0.5)).toFixed(2));
          el.setAttribute("opacity", (a * a * 0.9).toFixed(2));
        });

        if (finished(s, f) && sparks.every((sp) => sp.life <= 0)) {
          teamRef.current?.setAttribute("visibility", "hidden");
          schedule(GAP);
          return;
        }
        raf = requestAnimationFrame(frame);
      };
      raf = requestAnimationFrame(frame);
    };

    schedule(FIRST_DELAY);
    return () => {
      stopped = true;
      cancelAnimationFrame(raf);
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [compact]);

  return (
    <svg ref={svgRef} className="holiday-sky" focusable="false">
      <defs>
        <radialGradient id="hs-nose-glow">
          <stop offset="0" stopColor="#ff5a4e" stopOpacity="0.75" />
          <stop offset="1" stopColor="#ff5a4e" stopOpacity="0" />
        </radialGradient>
      </defs>
      <g ref={teamRef} visibility="hidden">
        <g className="hs-sparks">
          {Array.from({ length: SPARKS }, (_, i) => (
            <circle key={i} ref={(el) => { sparkRefs.current[i] = el; }} r="1" opacity="0" />
          ))}
        </g>
        <path ref={traceSleighRef} className="hs-trace" />
        <path ref={traceLeadRef} className="hs-trace" />
        <g ref={sleighRef}>
          <SleighArt hatRef={hatRef} pomRef={pomRef} />
        </g>
        <path ref={reinRef} className="hs-rein" />
        <g ref={deerRef}>
          <ReindeerArt legs={(i, part, el) => { legRefs.current[4 + i][part] = el; }} />
        </g>
        <g ref={leadRef}>
          <ReindeerArt lead legs={(i, part, el) => { legRefs.current[i][part] = el; }} />
        </g>
      </g>
    </svg>
  );
}

/** A reindeer in flight, facing right; origin at the middle of its body. */
type LegRef = (i: number, part: keyof LegEls, el: SVGPathElement | null) => void;

function Leg({ i, far, legs }: { i: number; far?: boolean; legs: LegRef }) {
  return (
    <g className={far ? "hs-leg hs-leg--far" : "hs-leg"}>
      <path ref={(el) => legs(i, "thigh", el)} className="hs-thigh" />
      <path ref={(el) => legs(i, "shin", el)} className="hs-shin" />
      <path ref={(el) => legs(i, "hoof", el)} className="hs-hoof" />
    </g>
  );
}

function ReindeerArt({ lead = false, legs }: { lead?: boolean; legs: LegRef }) {
  return (
    <>
      {/* Far legs behind the body, a shade darker. */}
      <Leg i={0} far legs={legs} />
      <Leg i={1} far legs={legs} />
      <path className="hs-white" d="M-14.6 -3.6C-17.6 -6.6 -20 -5.2 -19 -2.6C-18.4 -1.2 -16.4 -0.6 -14.8 -1.2Z" />
      <path
        className="hs-fur"
        d="M-15.4 -0.8C-15.6 -6.8 -8.6 -9.6 -0.4 -9.2C6.6 -8.8 11.6 -8.4 14.6 -5C17 -2.2 15.4 3.4 9.4 5.2C3.4 7 -7.6 6.6 -11.8 4.8C-14.4 3.6 -15.3 1.6 -15.4 -0.8Z"
      />
      <path className="hs-fur-light" d="M-10.6 3.6C-4.4 5.9 5 5.8 11 2.8C6.4 6.4 -3.6 7.4 -10.6 3.6Z" />
      {/* Haunch and shoulder: the near legs grow out of muscle, not out of
          the belly. */}
      <path className="hs-fur-mid" d="M-15 -1.6C-15.2 -6.4 -10.6 -7.8 -6.8 -5.4C-3.8 -3.4 -4.2 2.6 -7.4 4.8C-11 7 -14.8 3.6 -15 -1.6Z" />
      <path className="hs-fur-mid" d="M4.6 -5.2C8.4 -7.8 12.6 -5.2 12.4 -0.6C12.2 3.6 8.6 5.6 6.2 4.6C3.4 3.4 2.4 -3.6 4.6 -5.2Z" />
      <Leg i={2} legs={legs} />
      <Leg i={3} legs={legs} />
      {/* Neck and head, reaching forward. */}
      <path className="hs-fur" d="M6.4 -7.6C9.8 -12.4 13 -16.8 16.4 -19.4L21.4 -16.2C18.6 -13 16.4 -8 15.8 -3.2Z" />
      <path className="hs-fur-light" d="M14.6 -6.4C15.6 -10 17.6 -13.6 20.2 -16L21.4 -15.4C18.8 -12.6 16.6 -8.8 15.8 -4.4Z" />
      <path
        className="hs-fur"
        d="M15.2 -19.8C16.8 -22.8 21.6 -23.2 24.2 -21.4C26.6 -19.8 29.2 -18.8 29.8 -17.2C30.2 -15.6 28.8 -14.6 26.6 -14.8C23.6 -15 20 -14.4 17.4 -15.6C15.4 -16.4 14.6 -18.2 15.2 -19.8Z"
      />
      <path className="hs-fur-light" d="M23.4 -15.3C25.6 -14.6 28 -14.6 29.4 -15.6C28.6 -14.4 26.4 -13.8 23.4 -15.3Z" />
      <path className="hs-fur-dark" d="M18.4 -21.6C16.4 -24.6 13.4 -24.8 12.8 -23.8C13.4 -22 15.8 -20.8 18.4 -21.6Z" />
      {/* A pale ruff at the throat. */}
      <path className="hs-fur-light" d="M15.2 -8.6C17.4 -6.4 17.4 -2.8 15.4 -0.4C14.6 -3 14.4 -5.8 15.2 -8.6Z" />
      <path
        className="hs-antler"
        d="M19.4 -22.6C18.2 -26.6 15.8 -29.6 12.2 -31.6M17.2 -27.4C15.2 -27.6 13.6 -27 12.6 -25.8M15 -29.8C14.4 -31.6 14.6 -33 15.4 -34.2M21.8 -22.8C22.8 -27 25.2 -30 28.6 -31.8M24.4 -27.8C26.4 -28 27.8 -27.4 28.6 -26.2M26.6 -30.2C27 -32 26.8 -33.4 26 -34.6"
      />
      <circle className="hs-eye" cx="22.4" cy="-19.4" r="0.85" />
      {/* Collar with a bell, and the harness strap round the chest. */}
      <path className="hs-strap" d="M9.4 -9.8C12 -8 15.2 -7.6 18.4 -9.8" />
      <path className="hs-strap hs-strap--thin" d="M3.6 -9C4.8 -3.6 4.8 1.6 3.4 5.6" />
      <circle className="hs-gold" cx="13.6" cy="-6.6" r="1.7" />
      <circle className="hs-gold-dark" cx="13.6" cy="-6" r="0.5" />
      {lead && <circle cx="29.6" cy="-16.8" r="6" fill="url(#hs-nose-glow)" />}
      <circle className={lead ? "hs-nose hs-nose--lead" : "hs-nose"} cx="29.6" cy="-16.8" r={lead ? 1.9 : 1.5} />
    </>
  );
}

/** The sleigh with Santa and his sack, facing right; origin mid-sleigh. */
function SleighArt({ hatRef, pomRef }: { hatRef: Ref<SVGPathElement>; pomRef: Ref<SVGCircleElement> }) {
  return (
    <>
      {/* The sack of presents, behind Santa. */}
      <rect className="hs-green" x="-25" y="-27" width="7.5" height="6.5" rx="0.8" transform="rotate(-12 -21 -24)" />
      <path className="hs-gold-line" d="M-21.6 -27.6L-20.2 -21M-25.2 -23.4L-18 -25" />
      <rect className="hs-blue" x="-17.6" y="-25.4" width="6" height="5.2" rx="0.8" transform="rotate(10 -14.6 -23)" />
      <path className="hs-white-line" d="M-14.8 -25.6L-15.4 -20.6M-17.6 -22.6L-11.8 -22" />
      <path
        className="hs-sack"
        d="M-26 -1C-28.6 -8.6 -26.4 -17.6 -20.2 -19.6C-17 -21 -12.6 -20.6 -10.6 -18.6C-7.6 -15.4 -7.4 -7.8 -9.6 -1Z"
      />
      <path className="hs-sack-dark" d="M-20.6 -19.4C-19 -17.6 -16 -17.6 -12.6 -19.4" />
      {/* Santa: coat, belt, arm out to the reins, face, beard, hat. */}
      <path className="hs-red" d="M-13 1C-14 -8.6 -9.6 -15.4 -3 -15.4C3.4 -15.4 6.6 -9 5.6 1Z" />
      <path className="hs-white" d="M-4.2 -15.2C-3.6 -9 -3.6 -3 -4.4 1L-1.8 1C-1.2 -3.4 -1.2 -9.4 -2 -15.2Z" />
      <rect className="hs-belt" x="-13.2" y="-5.8" width="19" height="2.6" rx="0.6" />
      <rect className="hs-gold" x="-4.6" y="-6.1" width="3.2" height="3.2" rx="0.5" />
      <path className="hs-arm" d="M0.6 -11.4C3.6 -10.4 6.2 -8.6 8.4 -7.4" />
      <circle className="hs-white" cx="7.6" cy="-7.8" r="1.6" />
      <circle className="hs-mitten" cx="9.6" cy="-7" r="1.9" />
      <circle className="hs-skin" cx="-3" cy="-19.2" r="4.4" />
      <circle className="hs-cheek" cx="-0.4" cy="-18.2" r="1.2" />
      <circle className="hs-eye" cx="-0.6" cy="-20.6" r="0.6" />
      <path
        className="hs-white"
        d="M-7.6 -19.4C-8 -13.2 -4.2 -10 -1 -10.4C2 -10.8 3.8 -14 3.4 -17.6C2 -16.2 -0.2 -16.4 -1.6 -17.4C-3.4 -16.2 -6 -16.8 -7.6 -19.4Z"
      />
      <path className="hs-white" d="M-2.6 -17.6C-1 -19 1.8 -18.8 2.8 -16.8C1.2 -16.6 -0.8 -16.8 -2.6 -17.6Z" />
      <circle className="hs-nose-skin" cx="1.2" cy="-19.4" r="1.1" />
      <path ref={hatRef} className="hs-red" d="M-7.4 -23.2C-7.6 -27.5 -9 -31 -11.5 -29C-7.5 -27 0.6 -27 1.4 -23.2Z" />
      <rect className="hs-white" x="-8.2" y="-24.6" width="10.4" height="3" rx="1.5" />
      <circle ref={pomRef} className="hs-white" cx="-11.5" cy="-29" r="2.1" />
      {/* The sleigh: a high scrolled back, a swan-necked front. */}
      <path
        className="hs-red"
        d="M-27.4 -8.2C-30.6 -8.6 -31.6 -12.8 -29 -15C-26.4 -17.2 -22 -15.6 -22.6 -11.6L-21.6 0.2L12.4 0.2C18 0.2 20.2 -3 21.6 -7.2C23 -11.4 27.6 -12.4 29.2 -9.4C30.6 -6.6 27.8 -5.4 26.6 -3.2C24.6 2.6 20.2 9.6 11.2 9.6L-18.2 9.6C-23.8 9.6 -27.2 6 -27.2 0Z"
      />
      <path
        className="hs-red-dark"
        d="M-27.2 2.6C-26.4 7 -23 9.6 -18.2 9.6L11.2 9.6C17.2 9.6 21 6.6 23.6 2.4C18.4 5.6 12.4 6.2 6.4 6.2L-20.6 6.2C-23.4 6.2 -25.6 5 -27.2 2.6Z"
      />
      <path className="hs-gold-line" d="M-22.2 3.2L13.6 3.2C17.8 3.2 20.6 1 22.2 -2.4" />
      <path className="hs-gold-line" d="M-26.2 -10.6C-27.6 -12.2 -26.6 -14 -25.2 -13.8M25.6 -9.6C27 -10.4 28 -9 27.2 -8" />
      {/* Runners, curling up at the front. */}
      <path className="hs-runner" d="M-17 9.6L-17 14.2M9.4 9.6L9.4 14.2" />
      <path className="hs-runner" d="M-26.4 14.2L16.4 14.2C24.4 14.2 28.4 10.6 29.4 6.2C30 3.2 27.6 1.8 26 3.6" />
    </>
  );
}
