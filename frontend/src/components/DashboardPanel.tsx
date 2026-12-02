import { useEffect, useState } from "react";
import { authFetch } from "../lib/authFetch";
import { getChartTheme, getTooltipStyle } from "../lib/chartTheme";
import { Link } from "react-router-dom";
import {
  ResponsiveContainer,
  BarChart,
  Bar,
  XAxis,
  YAxis,
  Tooltip,
  CartesianGrid,
  Cell,
  PieChart,
  Pie,
} from "recharts";

interface YearCount {
  year: string;
  count: number;
}

interface VenueCount {
  venue: string;
  count: number;
}

interface RecentPaper {
  id: string;
  description: string;
  authors: string;
  pub_year: string;
  venue: string;
  collection: string;
  created_at: string;
}

interface VenueTypeBreak {
  conference: number;
  journal: number;
  other: number;
}

interface TrendingPaper {
  id: string;
  description: string;
  authors: string;
  pub_year: string;
  recent_cites: number;
  total_cites: number;
}

interface UserStats {
  total_papers: number;
  total_pages: number;
  total_collections: number;
  total_citations: number;
  total_queries: number;
  papers_by_year: YearCount[];
  top_venues: VenueCount[];
  recent_papers: RecentPaper[];
  venue_types: VenueTypeBreak;
  trending_papers: TrendingPaper[];
}

// Conference, journal, other: the venue-type pair from the design tokens
// (--venue-conference, --venue-journal) and a neutral, so the chart reads as
// data rather than borrowing the interface accents.
const PIE_COLORS_LIGHT = ["#9a4a23", "#3b5b8c", "#a8a29e"];
const PIE_COLORS_DARK = ["#e0a07c", "#9db5d9", "#52525b"];

function truncate(s: string, max: number): string {
  return s.length > max ? s.slice(0, max - 1) + "\u2026" : s;
}

function formatTimeAgo(dateStr: string): string {
  if (!dateStr) return "";
  const d = new Date(dateStr);
  if (isNaN(d.getTime())) return "";
  const diff = Date.now() - d.getTime();
  const mins = Math.floor(diff / 60000);
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins}m ago`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs}h ago`;
  const days = Math.floor(hrs / 24);
  if (days < 30) return `${days}d ago`;
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

export default function DashboardPanel() {
  const [stats, setStats] = useState<UserStats | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    authFetch("/api/user/stats", { credentials: "include" })
      .then((res) => (res.ok ? res.json() : null))
      .then((data) => setStats(data))
      .catch(() => {})
      .finally(() => setLoading(false));
  }, []);

  if (loading || !stats || stats.total_papers === 0) return null;

  const theme = getChartTheme();
  const tipStyle = getTooltipStyle(theme);
  const isDark = document.documentElement.classList.contains("theme-dark");
  const pieColors = isDark ? PIE_COLORS_DARK : PIE_COLORS_LIGHT;

  const venueTypeData = [
    { name: "Conference", value: stats.venue_types.conference },
    { name: "Journal", value: stats.venue_types.journal },
    { name: "Other", value: stats.venue_types.other },
  ].filter((d) => d.value > 0);

  const hasYearData = stats.papers_by_year.length > 0;
  const hasVenueData = stats.top_venues.length > 0;
  const hasVenueTypes = venueTypeData.length > 0;

  return (
    <div className="dashboard-panel">
      {/* Stat cards */}
      <div className="dashboard-stat-cards">
        <Link to="/library" className="dashboard-stat-card">
          <span className="dashboard-stat-value">{stats.total_papers}</span>
          <span className="dashboard-stat-label">Papers</span>
        </Link>
        <div className="dashboard-stat-card">
          <span className="dashboard-stat-value">
            {stats.total_pages.toLocaleString()}
          </span>
          <span className="dashboard-stat-label">Pages</span>
        </div>
        <Link to="/library/citations" className="dashboard-stat-card">
          <span className="dashboard-stat-value">{stats.total_citations}</span>
          <span className="dashboard-stat-label">Citations</span>
        </Link>
        <div className="dashboard-stat-card">
          <span className="dashboard-stat-value">{stats.total_queries}</span>
          <span className="dashboard-stat-label">Queries</span>
        </div>
      </div>

      {/* Charts row */}
      <div className="dashboard-charts">
        {hasYearData && (
          <div className="dashboard-chart-card">
            <h3 className="dashboard-chart-title">Publication years</h3>
            <ResponsiveContainer width="100%" height={160}>
              <BarChart
                data={stats.papers_by_year}
                margin={{ top: 4, right: 4, bottom: 0, left: -20 }}
              >
                <CartesianGrid
                  stroke={theme.grid}
                  strokeDasharray="3 3"
                  vertical={false}
                />
                <XAxis
                  dataKey="year"
                  tick={{
                    fill: theme.axis,
                    fontSize: 11,
                    fontFamily: "'DM Sans', system-ui, sans-serif",
                  }}
                  axisLine={{ stroke: theme.grid }}
                  tickLine={false}
                  interval="preserveStartEnd"
                />
                <YAxis
                  allowDecimals={false}
                  tick={{
                    fill: theme.axis,
                    fontSize: 11,
                    fontFamily: "'DM Sans', system-ui, sans-serif",
                  }}
                  axisLine={false}
                  tickLine={false}
                  width={30}
                />
                <Tooltip
                  contentStyle={tipStyle}
                  formatter={(value) => [value, "Papers"]}
                  cursor={{ fill: theme.grid }}
                />
                <Bar dataKey="count" radius={[3, 3, 0, 0]} fill={theme.barFill}>
                  {stats.papers_by_year.map((_, i) => (
                    <Cell key={i} fill={theme.barFill} />
                  ))}
                </Bar>
              </BarChart>
            </ResponsiveContainer>
          </div>
        )}

        {hasVenueTypes && (
          <div className="dashboard-chart-card dashboard-chart-card--narrow">
            <h3 className="dashboard-chart-title">Venue types</h3>
            <ResponsiveContainer width="100%" height={160}>
              <PieChart>
                <Pie
                  data={venueTypeData}
                  cx="50%"
                  cy="50%"
                  innerRadius={36}
                  outerRadius={58}
                  paddingAngle={3}
                  dataKey="value"
                  stroke="none"
                >
                  {venueTypeData.map((_, i) => (
                    <Cell key={i} fill={pieColors[i % pieColors.length]} />
                  ))}
                </Pie>
                <Tooltip
                  contentStyle={tipStyle}
                  formatter={(value) => [value, "Papers"]}
                />
              </PieChart>
            </ResponsiveContainer>
            <div className="dashboard-pie-legend">
              {venueTypeData.map((d, i) => (
                <span key={d.name} className="dashboard-pie-legend-item">
                  <span
                    className="dashboard-pie-dot"
                    style={{ background: pieColors[i % pieColors.length] }}
                  />
                  {d.name}
                </span>
              ))}
            </div>
          </div>
        )}
      </div>

      {/* Bottom row: top venues + recent papers */}
      <div className="dashboard-bottom-row">
        {hasVenueData && (
          <div className="dashboard-list-card">
            <h3 className="dashboard-chart-title">Top venues</h3>
            <div className="dashboard-venue-list">
              {stats.top_venues.map((v) => (
                <div key={v.venue} className="dashboard-venue-row">
                  <span className="dashboard-venue-name">
                    {truncate(v.venue, 40)}
                  </span>
                  <span className="dashboard-venue-bar-wrap">
                    <span
                      className="dashboard-venue-bar"
                      style={{
                        width: `${(v.count / stats.top_venues[0].count) * 100}%`,
                      }}
                    />
                  </span>
                  <span className="dashboard-venue-count">{v.count}</span>
                </div>
              ))}
            </div>
          </div>
        )}

        {stats.recent_papers.length > 0 && (
          <div className="dashboard-list-card">
            <h3 className="dashboard-chart-title">Recently added</h3>
            <div className="dashboard-recent-list">
              {stats.recent_papers.map((p) => (
                <div key={p.id} className="dashboard-recent-row">
                  <span className="dashboard-recent-title">
                    {truncate(p.description || "Untitled", 55)}
                  </span>
                  <span className="dashboard-recent-meta">
                    {[
                      p.pub_year,
                      p.venue ? truncate(p.venue, 20) : "",
                      formatTimeAgo(p.created_at),
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </span>
                </div>
              ))}
            </div>
          </div>
        )}

        {stats.trending_papers?.length > 0 && (
          <div className="dashboard-list-card">
            <h3 className="dashboard-chart-title">Trending (cited in last 3 years)</h3>
            <div className="dashboard-recent-list">
              {stats.trending_papers.map((p) => (
                <div key={p.id} className="dashboard-recent-row">
                  <span className="dashboard-recent-title">
                    {truncate(p.description || "Untitled", 50)}
                  </span>
                  <span className="dashboard-recent-meta">
                    {[
                      p.pub_year,
                      `${p.recent_cites} recent`,
                      `${p.total_cites} total`,
                    ].join(" · ")}
                  </span>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
