// Chart colours and axis presets. The colours are CSS variables defined on
// .admin-console (see 17-admin-console.css) so they follow the theme.

export const SERIES = ["var(--viz-1)", "var(--viz-2)", "var(--viz-3)", "var(--viz-4)", "var(--viz-5)", "var(--viz-6)"];
export const OTHER = "var(--viz-other)";

export const STATUS = {
  good: "var(--status-good)",
  warn: "var(--status-warn)",
  bad: "var(--status-bad)",
  neutral: "var(--viz-other)",
};

/** Props for a recessive axis: no line, no ticks, small muted labels. */
export const axis = {
  axisLine: false,
  tickLine: false,
  // Set here, not in CSS: recharts writes its default gray as an inline style,
  // which a stylesheet can't override and which is unreadable in dark mode.
  tick: { fontSize: 11, fill: "var(--text-tertiary)" },
} as const;

export const grid = { vertical: false, strokeDasharray: "0" } as const;

const DURATION_STEPS_S = [0.1, 0.25, 0.5, 1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 1800, 3600];

/** Even, round axis ticks for durations in milliseconds: 0, 5s, 10s, 15s.
 *  Left alone, the axis divides milliseconds evenly and labels read 6s, 11s, 17s. */
export function durationAxis(values: (number | null | undefined)[]) {
  const max = Math.max(0, ...values.map((v) => v ?? 0));
  const step = (DURATION_STEPS_S.find((s) => max / (s * 1000) <= 5) ?? Math.ceil(max / 5000 / 3600) * 3600) * 1000;
  const n = Math.max(1, Math.ceil(max / step));
  const ticks = Array.from({ length: n + 1 }, (_, i) => i * step);
  return { ticks, domain: [0, n * step] as [number, number], interval: 0 as const };
}
