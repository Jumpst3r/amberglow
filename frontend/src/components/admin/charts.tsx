// Chart chrome shared by the admin pages: a themed tooltip, recessive axes,
// and a tiny inline sparkline. Colours are CSS variables defined on
// .admin-console, so charts follow the theme without reading it in JS.

import type { ReactNode } from "react";

interface TooltipEntry {
  name?: string | number;
  value?: unknown;
  color?: string;
  dataKey?: unknown;
  payload?: Record<string, unknown>;
}

/**
 * Tooltip body for recharts' `content` prop. `format` renders each value;
 * `formatLabel` renders the x value. Series with a null value are skipped so a gap
 * in the data does not read as zero.
 */
export function ChartTooltip({
  active,
  payload,
  label,
  format,
  formatLabel,
  footer,
}: {
  active?: boolean;
  payload?: TooltipEntry[];
  label?: string | number;
  format?: (value: number, name: string) => ReactNode;
  formatLabel?: (label: string) => ReactNode;
  footer?: (row: Record<string, unknown>) => ReactNode;
}) {
  if (!active || !payload || payload.length === 0) return null;
  const rows = payload.filter((p) => p.value != null);
  const row = payload[0]?.payload ?? {};
  return (
    <div className="admin-tooltip">
      <div className="admin-tooltip__label">{formatLabel ? formatLabel(String(label)) : label}</div>
      {rows.map((p) => (
        <div key={String(p.dataKey ?? p.name)} className="admin-tooltip__row">
          <span>
            <span className="admin-swatch" style={{ background: p.color }} />
            {p.name}
          </span>
          <span>{format ? format(Number(p.value), String(p.name)) : String(p.value)}</span>
        </div>
      ))}
      {footer && <div className="admin-tooltip__row">{footer(row)}</div>}
    </div>
  );
}

/** A legend row for charts with two or more series. */
export function Legend({ items }: { items: { label: string; color: string; line?: boolean; dashed?: boolean }[] }) {
  return (
    <div className="admin-legend">
      {items.map((i) => (
        <span key={i.label} className="admin-legend__item">
          <span
            className={`admin-swatch${i.line ? " admin-swatch--line" : ""}`}
            style={i.dashed ? { background: `repeating-linear-gradient(90deg, ${i.color} 0 4px, transparent 4px 7px)` } : { background: i.color }}
          />
          {i.label}
        </span>
      ))}
    </div>
  );
}

/** Minimal bar sparkline for tiles and table rows. */
export function Sparkline({ values, width = 120, height = 28, color = "var(--viz-1)", label }: { values: number[]; width?: number; height?: number; color?: string; label?: string }) {
  const max = Math.max(...values, 0);
  // Nothing happened: the tile's 0 says so better than a flat line does.
  if (max <= 0) return null;
  const gap = values.length > 40 ? 0.5 : 1.5;
  const bw = Math.max(1, (width - gap * (values.length - 1)) / values.length);
  return (
    <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} role="img" aria-label={label} style={{ display: "block", maxWidth: "100%" }}>
      {values.map((v, i) => {
        const h = Math.max(v > 0 ? 2 : 1, (v / max) * height);
        return (
          <rect
            key={i}
            x={i * (bw + gap)}
            y={height - h}
            width={bw}
            height={h}
            rx={Math.min(1.5, bw / 2)}
            fill={v > 0 ? color : "var(--viz-track)"}
          />
        );
      })}
    </svg>
  );
}
