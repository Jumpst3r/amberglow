/**
 * The Amberglow mark: a bookmark (a reference you kept) with the glow, an
 * amber disc, set into a round window cut through it. Geometry and the other
 * brand assets live in brand/build.py; this is the same drawing on its 256
 * grid, cropped to the square the app shows it in (APP_VIEWBOX there).
 *
 * Theme-aware without colours of its own beyond the brand amber: the ribbon
 * is `currentColor` (so it follows `--text`), and the window is a real hole
 * (even-odd), so the ring round the glow shows whatever the mark sits on.
 * Decorative: the caller labels the brand.
 */
const RIBBON =
  "M88 32H168A24 24 0 0 1 192 56V214A8 8 0 0 1 179.3 220.5L132.7 186.4A8 8 0 0 0 123.3 186.4" +
  "L76.7 220.5A8 8 0 0 1 64 214V56A24 24 0 0 1 88 32Z" +
  "M86 104A42 42 0 1 0 170 104A42 42 0 1 0 86 104Z";
const GLOW = "M102 104A26 26 0 1 0 154 104A26 26 0 1 0 102 104Z";

/* The small cut (brand/README.md: 16-32 px): a wider ribbon, a bigger window
   and a shallower notch, on a 16 grid. The same paths as the favicon. */
const RIBBON_SMALL =
  "M5 1.5H11A2 2 0 0 1 13 3.5V14.4A.6.6 0 0 1 12.05 14.9L8.35 12.2A.6.6 0 0 0 7.65 12.2" +
  "L3.95 14.9A.6.6 0 0 1 3 14.4V3.5A2 2 0 0 1 5 1.5Z" +
  "M4.6 6.6A3.4 3.4 0 1 0 11.4 6.6A3.4 3.4 0 1 0 4.6 6.6Z";
const GLOW_SMALL = "M5.7 6.6A2.3 2.3 0 1 0 10.3 6.6A2.3 2.3 0 1 0 5.7 6.6Z";

/** `small` draws the small cut, for anything under 24 px tall. */
export default function BrandMark({
  className,
  ribbonClassName,
  glowClassName,
  small = false,
}: {
  className?: string;
  ribbonClassName?: string;
  glowClassName?: string;
  small?: boolean;
}) {
  return (
    <svg className={className} viewBox={small ? "0 0 16 16" : "24 24 208 208"} aria-hidden="true" focusable="false">
      <path className={ribbonClassName} d={small ? RIBBON_SMALL : RIBBON} fill="currentColor" fillRule="evenodd" />
      <path className={glowClassName} d={small ? GLOW_SMALL : GLOW} fill="var(--brand-amber, #f59e0b)" />
    </svg>
  );
}
