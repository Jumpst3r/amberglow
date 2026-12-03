/**
 * How big each paper's pointer target on the citation map is.
 *
 * The renderer finds what is under the pointer by painting every node's
 * target into a hidden canvas in its own colour and reading back the pixel.
 * Targets are drawn wider than the dots, because a small circle is a poor
 * target — but a padded target that reaches over a neighbouring dot *takes*
 * that dot: whichever was painted later owns the pixels, so a paper sitting a
 * few pixels from another could be plainly visible and impossible to point
 * at. And where two targets overlap, the anti-aliased seam between them is a
 * blend of two colours that matches no paper at all, so the pointer would
 * fall through to the background along it.
 *
 * So the padding is only spent where there is room for it. Between two
 * papers closer than both pads allow, the empty gap between their dots is
 * split evenly: each target reaches halfway across it and no further. Targets
 * then never overlap, every visible dot is inside its own target, and the
 * full pad is kept wherever a paper stands alone.
 */

export interface HitPoint {
  id: string;
  x: number;
  y: number;
  /** The drawn dot's radius, in screen pixels. */
  r: number;
}

/** The smallest target a paper gets, in screen pixels, however crowded. */
const MIN_TARGET_PX = 1;

/**
 * Each point's target radius, in graph units, at zoom `scale`.
 *
 * For a pair of dots `d` apart (screen pixels) with radii `ri` and `rj`, the
 * target of `i` may reach `(d + ri - rj) / 2`: its own radius plus half of the
 * gap. The two allowances sum to `d`, so the targets can touch but not
 * overlap. Only neighbours within reach of the padded targets can constrain
 * anything, and a grid keeps the search to those.
 */
export function hitRadii(points: readonly HitPoint[], padPx: number, scale: number): Map<string, number> {
  const out = new Map<string, number>();
  if (points.length === 0 || !(scale > 0)) return out;

  let maxR = 0;
  for (const p of points) maxR = Math.max(maxR, p.r);
  // Two padded targets can only meet when their centres are closer than this.
  const reachPx = 2 * (maxR + padPx);
  const cell = reachPx / scale;

  const grid = new Map<string, number[]>();
  const keyOf = (cx: number, cy: number) => `${cx},${cy}`;
  points.forEach((p, i) => {
    const k = keyOf(Math.floor(p.x / cell), Math.floor(p.y / cell));
    const bucket = grid.get(k);
    if (bucket) bucket.push(i);
    else grid.set(k, [i]);
  });

  points.forEach((p, i) => {
    let px = p.r + padPx;
    const cx = Math.floor(p.x / cell);
    const cy = Math.floor(p.y / cell);
    for (let gx = cx - 1; gx <= cx + 1; gx++) {
      for (let gy = cy - 1; gy <= cy + 1; gy++) {
        for (const j of grid.get(keyOf(gx, gy)) ?? []) {
          if (j === i) continue;
          const q = points[j];
          const d = Math.hypot(q.x - p.x, q.y - p.y) * scale;
          const share = (d + p.r - q.r) / 2;
          if (share < px) px = share;
        }
      }
    }
    out.set(p.id, Math.max(MIN_TARGET_PX, px) / scale);
  });
  return out;
}
