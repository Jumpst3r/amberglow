import {
  ResponsiveContainer,
  BarChart,
  Bar,
  XAxis,
  YAxis,
  CartesianGrid,
  Tooltip,
} from "recharts";
import { Panel, Empty } from "./ui";
import { ChartTooltip, Legend } from "./charts";
import { OTHER, SERIES, axis, durationAxis, grid } from "./chartTokens";
import {
  fmtBucket,
  fmtDuration,
  fmtDurationTick,
  fmtInt,
  plural,
} from "./format";
import type { DashboardStats, IngestPhases } from "./types";

/** The ingestion phases in pipeline order. Parser wait is a wait, so it is drawn recessive. */
const PHASES: {
  key: keyof IngestPhases;
  label: string;
  color: string;
  hint: string;
}[] = [
  {
    key: "queue_ms",
    label: "Queue",
    color: SERIES[0],
    hint: "submitted until a worker claimed it",
  },
  {
    key: "fetch_ms",
    label: "Fetch",
    color: SERIES[1],
    hint: "PDF download and page count",
  },
  {
    key: "parser_wait_ms",
    label: "Parser wait",
    color: OTHER,
    hint: "waiting for a free parser slot",
  },
  {
    key: "extraction_ms",
    label: "Extraction",
    color: SERIES[2],
    hint: "parsing the PDF",
  },
  {
    key: "metadata_ms",
    label: "Metadata",
    color: SERIES[3],
    hint: "title and author inference",
  },
  {
    key: "embedding_ms",
    label: "Embedding",
    color: SERIES[4],
    hint: "chunking and vectors",
  },
  {
    key: "indexing_ms",
    label: "Index & save",
    color: SERIES[5],
    hint: "auto-filing, Qdrant upsert",
  },
];

const phaseSum = (row: Record<string, unknown>) =>
  PHASES.reduce((acc, p) => acc + Number(row[p.key] ?? 0), 0);

export default function PdfTimingPanel({
  stats,
  loading,
}: {
  stats: DashboardStats | null;
  loading: boolean;
}) {
  const pt = stats?.pdf_timing;
  const daily = stats?.daily_latency_breakdown ?? [];

  let description =
    "Daily average per phase over the last 30 days, stacked to the total.";
  if (pt && pt.count + pt.outliers > 0) {
    description += ` Half of ${plural(pt.count + pt.outliers, "PDF")} took ${fmtDuration(pt.p50_ms)} or less, 95% took ${fmtDuration(pt.p95_ms)} or less.`;
    if (pt.outliers > 0) {
      description += ` The averages leave out ${plural(pt.outliers, "PDF")} over ${fmtDuration(pt.outlier_fence_ms)}.`;
    }
  }

  return (
    <Panel title="PDF processing time" description={description}>
      {!pt || daily.length === 0 ? (
        <Empty>
          {loading ? "Loading…" : stats ? "No PDFs processed in the last 30 days." : "Not loaded."}
        </Empty>
      ) : (
        <>
          <Legend
            items={PHASES.map((p) => ({ label: p.label, color: p.color }))}
          />
          <div className="admin-chart">
            <ResponsiveContainer width="100%" height={240}>
              <BarChart
                data={daily}
                margin={{ top: 8, right: 8, bottom: 0, left: -10 }}
                barCategoryGap="25%"
              >
                <CartesianGrid {...grid} />
                <XAxis
                  dataKey="date"
                  {...axis}
                  tickFormatter={(v: string) => fmtBucket(v)}
                  minTickGap={28}
                />
                <YAxis {...axis} {...durationAxis(daily.map((d) => phaseSum({ ...d })))} width={48} tickFormatter={fmtDurationTick} />
                <Tooltip
                  cursor={{ fill: "var(--accent-subtle)" }}
                  content={
                    <ChartTooltip
                      formatLabel={(l) => fmtBucket(l)}
                      format={(v) => fmtDuration(v)}
                      footer={(row) => {
                        const outliers = Number(row.outliers ?? 0);
                        return (
                          <>
                            <span>
                              Total · {fmtInt(Number(row.count ?? 0))} PDFs
                            </span>
                            <span>
                              {fmtDuration(phaseSum(row))}
                              {outliers > 0
                                ? ` (+${fmtInt(outliers)} outlier${outliers === 1 ? "" : "s"} left out)`
                                : ""}
                            </span>
                          </>
                        );
                      }}
                    />
                  }
                />
                {PHASES.map((p, i) => (
                  <Bar
                    key={p.key}
                    dataKey={p.key}
                    name={p.label}
                    stackId="p"
                    fill={p.color}
                    stroke="var(--surface)"
                    strokeWidth={1}
                    radius={i === PHASES.length - 1 ? [3, 3, 0, 0] : undefined}
                  />
                ))}
              </BarChart>
            </ResponsiveContainer>
          </div>

          {pt.count > 0 && (
            <div className="admin-note">
              Average of {plural(pt.count, "PDF")}: {fmtDuration(pt.avg_total_ms)}{" "}
              (
              {PHASES.map(
                (p) => `${p.label.toLowerCase()} ${fmtDuration(pt.avg[p.key])}`,
              ).join(", ")}
              ).
            </div>
          )}

        </>
      )}
    </Panel>
  );
}
