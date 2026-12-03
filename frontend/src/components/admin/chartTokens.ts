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
  tick: { fontSize: 11 },
} as const;

export const grid = { vertical: false, strokeDasharray: "0" } as const;
