export function getChartTheme() {
  const isDark = document.documentElement.classList.contains("theme-dark");
  return {
    grid: isDark ? "rgba(113,113,122,0.12)" : "rgba(120,113,108,0.12)",
    axis: isDark ? "#52525b" : "#a8a29e",
    tooltipBg: isDark ? "#18181b" : "#ffffff",
    tooltipBorder: isDark ? "#27272a" : "#e7e5e4",
    tooltipText: isDark ? "#e4e4e7" : "#1c1917",
    // Data draws in the categorical collection palette (lib/collectionColors.ts),
    // never in the interface accents: amber, teal and violet mean "Library",
    // "Discovery" and "Watching" and what the reader can act on there.
    // A single series is steel; a second is clay.
    series: isDark ? "#9db5d9" : "#3b5b8c",
    series2: isDark ? "#e0a07c" : "#9a4a23",
    barFill: isDark ? "rgba(157,181,217,0.7)" : "rgba(59,91,140,0.6)",
    barHover: isDark ? "#9db5d9" : "#3b5b8c",
  };
}

export function getTooltipStyle(theme: ReturnType<typeof getChartTheme>) {
  return {
    backgroundColor: theme.tooltipBg,
    border: `1px solid ${theme.tooltipBorder}`,
    borderRadius: "8px",
    fontSize: "12px",
    fontFamily: "'DM Sans', system-ui, sans-serif",
    color: theme.tooltipText,
  };
}
