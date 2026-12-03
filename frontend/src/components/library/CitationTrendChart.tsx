import { ResponsiveContainer, AreaChart, Area, XAxis, Tooltip } from "recharts";
import { getChartTheme, getTooltipStyle } from "../../lib/chartTheme";

/** The detail pane's citations-per-year sparkline. Its own module so recharts
 *  is fetched when a reader first unfolds the chart, not with the library. */
export default function CitationTrendChart({ data }: { data: { year: number | string; count: number }[] }) {
  const chartTheme = getChartTheme();
  const tipStyle = getTooltipStyle(chartTheme);
  return (
    <ResponsiveContainer width="100%" height={80}>
      <AreaChart data={data} margin={{ top: 2, right: 4, bottom: 0, left: -28 }}>
        <defs><linearGradient id="citationAreaGrad" x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stopColor={chartTheme.series} stopOpacity={0.2} /><stop offset="100%" stopColor={chartTheme.series} stopOpacity={0} /></linearGradient></defs>
        <XAxis dataKey="year" tick={{ fontSize: 11, fill: chartTheme.axis, fontFamily: "'DM Sans', system-ui, sans-serif" }} tickLine={false} axisLine={false} interval="preserveStartEnd" />
        <Tooltip contentStyle={tipStyle} formatter={(v) => [v ?? 0, "Citations"]} cursor={{ strokeDasharray: "3 3" }} />
        <Area type="monotone" dataKey="count" stroke={chartTheme.series} strokeWidth={1.5} fill="url(#citationAreaGrad)" />
      </AreaChart>
    </ResponsiveContainer>
  );
}
