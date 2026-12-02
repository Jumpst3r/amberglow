// Building blocks shared by the admin console pages. Each page composes these
// rather than styling its own cards, so the console reads as one system.

import { useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { adminSend } from "./useAdminData";
import { fmtDateTime, fmtPct, fmtRelative } from "./format";

export type Tone = "good" | "warn" | "bad" | "info" | "neutral";

// ── Page structure ────────────────────────────────────────────

export function PageHeader({ title, description, actions }: { title: string; description?: ReactNode; actions?: ReactNode }) {
  return (
    <header className="admin-page-head">
      <div>
        <h2>{title}</h2>
        {description && <p>{description}</p>}
      </div>
      {actions && <div className="admin-page-actions">{actions}</div>}
    </header>
  );
}

export function SectionTitle({ children }: { children: ReactNode }) {
  return <h3 className="admin-section-title">{children}</h3>;
}

export function Panel({
  title,
  description,
  actions,
  children,
  flush,
  variant,
  id,
}: {
  title?: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  children?: ReactNode;
  /** No inner padding — for tables that run edge to edge. */
  flush?: boolean;
  variant?: "accent" | "danger";
  id?: string;
}) {
  const cls = ["admin-panel", flush && "admin-panel--flush", variant && `admin-panel--${variant}`].filter(Boolean).join(" ");
  return (
    <section className={cls} id={id}>
      {(title || actions) && (
        <div className="admin-panel__head">
          <div>
            {title && <h3 className="admin-panel__title">{title}</h3>}
            {description && <p className="admin-panel__desc">{description}</p>}
          </div>
          {actions && <div className="admin-page-actions">{actions}</div>}
        </div>
      )}
      {children}
    </section>
  );
}

export function Grid({ cols = 2, children, wideLeft }: { cols?: 2 | 3 | 4; children: ReactNode; wideLeft?: boolean }) {
  const cls = wideLeft ? "admin-grid admin-grid--wide-left" : `admin-grid admin-grid--${cols}`;
  return <div className={cls}>{children}</div>;
}

export function Empty({ children }: { children: ReactNode }) {
  return <div className="admin-empty">{children}</div>;
}

export function ErrorBanner({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <div className="admin-error" role="alert">
      <span>Couldn’t load: {message}</span>
      {onRetry && (
        <button type="button" className="admin-btn admin-btn--sm" onClick={onRetry}>
          Retry
        </button>
      )}
    </div>
  );
}

export function Details({ summary, children, defaultOpen }: { summary: ReactNode; children: ReactNode; defaultOpen?: boolean }) {
  return (
    <details className="admin-details" open={defaultOpen}>
      <summary>{summary}</summary>
      <div className="admin-details__body">{children}</div>
    </details>
  );
}

// ── Controls ──────────────────────────────────────────────────

export function Segmented<T extends string | number>({
  value,
  options,
  onChange,
  label,
}: {
  value: T;
  options: { value: T; label: string }[];
  onChange: (v: T) => void;
  label: string;
}) {
  return (
    <div className="admin-seg" role="group" aria-label={label}>
      {options.map((o) => (
        <button key={String(o.value)} type="button" aria-pressed={o.value === value} onClick={() => onChange(o.value)}>
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** "Updated 2 minutes ago", re-rendered every 30 s so it does not go stale. */
export function LastUpdated({ at }: { at: Date | null }) {
  const [, setNow] = useState(0);
  useEffect(() => {
    const iv = setInterval(() => setNow((n) => n + 1), 30_000);
    return () => clearInterval(iv);
  }, []);
  if (!at) return null;
  return (
    <span className="admin-updated" title={at.toLocaleString()}>
      Updated {fmtRelative(at)}
    </span>
  );
}

export function RefreshButton({ onClick, loading }: { onClick: () => void; loading?: boolean }) {
  return (
    <button type="button" className="admin-btn admin-btn--ghost admin-btn--sm" onClick={onClick} disabled={loading} title="Refresh">
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M21 12a9 9 0 1 1-2.64-6.36" />
        <polyline points="21 3 21 9 15 9" />
      </svg>
      {loading ? "Loading…" : "Refresh"}
    </button>
  );
}

// ── Status ────────────────────────────────────────────────────

const TONE_LABEL: Record<Tone, string> = {
  good: "Healthy",
  warn: "Watch",
  bad: "Poor",
  info: "Info",
  neutral: "—",
};

function ToneIcon({ tone }: { tone: Tone }) {
  const common = { width: 11, height: 11, viewBox: "0 0 12 12", "aria-hidden": true } as const;
  if (tone === "good")
    return (
      <svg {...common} fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
        <polyline points="2.5 6.5 5 9 9.5 3.5" />
      </svg>
    );
  if (tone === "warn")
    return (
      <svg {...common} fill="currentColor">
        <path d="M6 1 11.5 10.5H.5z" />
      </svg>
    );
  if (tone === "bad")
    return (
      <svg {...common} fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
        <line x1="3" y1="3" x2="9" y2="9" />
        <line x1="9" y1="3" x2="3" y2="9" />
      </svg>
    );
  return (
    <svg {...common} fill="currentColor">
      <circle cx="6" cy="6" r="3" />
    </svg>
  );
}

/** A state marker: always an icon and a word, never colour alone. */
export function Badge({ tone, children }: { tone: Tone; children?: ReactNode }) {
  return (
    <span className={`admin-badge admin-badge--${tone}`}>
      <ToneIcon tone={tone} />
      {children ?? TONE_LABEL[tone]}
    </span>
  );
}

/**
 * Relative change against the previous period. `goodWhen` says which way is
 * better, so a drop in errors reads green and a drop in quality reads red.
 */
export function Delta({ change, goodWhen = "up", suffix = "vs prev." }: { change: number | null; goodWhen?: "up" | "down" | "neutral"; suffix?: string }) {
  if (change == null || !Number.isFinite(change)) return null;
  const flat = Math.abs(change) < 0.005;
  const up = change > 0;
  const tone = flat || goodWhen === "neutral" ? "neutral" : up === (goodWhen === "up") ? "good" : "bad";
  const arrow = flat ? "→" : up ? "↑" : "↓";
  return (
    <span>
      <span className={`admin-delta admin-delta--${tone}`}>
        {arrow} {fmtPct(Math.abs(change))}
      </span>{" "}
      {suffix}
    </span>
  );
}

// ── KPI tile ──────────────────────────────────────────────────

export function Kpi({
  label,
  value,
  unit,
  foot,
  tone,
  toneLabel,
  to,
  title,
  loading,
  children,
}: {
  label: ReactNode;
  value: ReactNode;
  unit?: string;
  foot?: ReactNode;
  tone?: Tone;
  toneLabel?: string;
  /** Makes the tile a link to the page that explains the number. */
  to?: string;
  title?: string;
  loading?: boolean;
  children?: ReactNode;
}) {
  const body = (
    <>
      <div className="admin-kpi__label">
        <span>{label}</span>
        {tone && tone !== "neutral" && !loading && <Badge tone={tone}>{toneLabel}</Badge>}
      </div>
      <div className="admin-kpi__value">
        {loading ? <span className="admin-skeleton" /> : value}
        {!loading && unit && <small>{unit}</small>}
      </div>
      <div className="admin-kpi__foot">{loading ? null : foot}</div>
      {!loading && children}
    </>
  );
  return to ? (
    <Link to={to} className="admin-kpi" title={title}>
      {body}
    </Link>
  ) : (
    <div className="admin-kpi" title={title}>
      {body}
    </div>
  );
}

// ── Meters & progress ─────────────────────────────────────────

export interface Segment {
  label: string;
  value: number;
  color: string;
  hint?: string;
}

/** One stacked bar with a legend: parts of a whole, worst to best. */
export function Coverage({ label, note, segments }: { label: ReactNode; note?: ReactNode; segments: Segment[] }) {
  const total = segments.reduce((a, s) => a + s.value, 0);
  return (
    <div className="admin-coverage">
      <div className="admin-coverage__head">
        <span style={{ fontSize: "inherit", color: "var(--text)", fontWeight: 500 }}>{label}</span>
        {note && <span>{note}</span>}
      </div>
      {total === 0 ? (
        <div className="admin-note">Nothing to measure yet.</div>
      ) : (
        <>
          <div className="admin-meter" role="img" aria-label={segments.map((s) => `${s.label}: ${s.value}`).join(", ")}>
            {segments
              .filter((s) => s.value > 0)
              .map((s) => (
                <span
                  key={s.label}
                  title={`${s.label}: ${s.value} (${fmtPct(s.value / total, 1)})${s.hint ? `. ${s.hint}` : ""}`}
                  style={{ width: `${(s.value / total) * 100}%`, background: s.color }}
                />
              ))}
          </div>
          <div className="admin-legend">
            {segments.map((s) => (
              <span key={s.label} className="admin-legend__item" title={s.hint} style={{ opacity: s.value === 0 ? 0.55 : 1 }}>
                <span className="admin-swatch" style={{ background: s.color }} />
                {s.label} <strong>{s.value.toLocaleString()}</strong> ({fmtPct(s.value / total)})
              </span>
            ))}
          </div>
        </>
      )}
    </div>
  );
}

export function Progress({ label, processed, total, active, done, note }: { label: ReactNode; processed: number; total: number; active?: boolean; done?: boolean; note?: ReactNode }) {
  const pct = total > 0 ? Math.min(100, Math.round((processed / total) * 100)) : done ? 100 : 0;
  return (
    <div className="admin-progress">
      <div className="admin-progress__row">
        <span>
          <b>{label}</b>
          {note ? <> · {note}</> : null}
        </span>
        <span>
          {processed.toLocaleString()} / {total.toLocaleString()} · {pct}%
        </span>
      </div>
      <div
        className={`admin-progress__bar${done && !active ? " is-done" : ""}`}
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={pct}
      >
        <span style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

export function BarList({
  rows,
  format,
  color = "var(--viz-1)",
  share = true,
}: {
  rows: { key: string; label: ReactNode; value: number; detail?: ReactNode }[];
  format: (n: number) => string;
  color?: string;
  /** Append each row's share of the total; off for values that are already rates. */
  share?: boolean;
}) {
  const max = Math.max(1, ...rows.map((r) => r.value));
  const total = rows.reduce((a, r) => a + r.value, 0);
  return (
    <div className="admin-barlist">
      {rows.map((r) => (
        <div key={r.key} className="admin-barlist__row">
          <span className="admin-barlist__label" title={typeof r.label === "string" ? r.label : undefined}>
            {r.label}
          </span>
          <span className="admin-barlist__track">
            <span style={{ width: `${(r.value / max) * 100}%`, background: color }} />
          </span>
          <span className="admin-barlist__value">
            {r.detail ?? format(r.value)}
            {share && <> · {total > 0 ? fmtPct(r.value / total) : "—"}</>}
          </span>
        </div>
      ))}
    </div>
  );
}

export function Chips({ items }: { items: { label: string; value: ReactNode; tone?: "good" | "bad" }[] }) {
  return (
    <div className="admin-chips">
      {items.map((i) => (
        <span key={i.label} className={i.tone ? `is-${i.tone}` : undefined}>
          {i.label} <strong>{i.value}</strong>
        </span>
      ))}
    </div>
  );
}

// ── Reset metrics ─────────────────────────────────────────────

export interface Baseline {
  metric: string;
  reset_at: string;
  reset_by: string;
}

/**
 * Resets a dashboard to count from now. Nothing is deleted — the server
 * records a baseline and the dashboard ignores older rows until it is undone —
 * so the confirmation is inline rather than a scary modal.
 */
export function ResetMetrics({ metric, baseline, onChange, what }: { metric: "rag" | "upstream" | "ai_usage"; baseline: Baseline | null | undefined; onChange: () => void; what: string }) {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const run = (method: "POST" | "DELETE") => {
    setBusy(true);
    setError(null);
    adminSend(`/api/admin/metric-baselines/${metric}`, method)
      .then(() => {
        setConfirming(false);
        onChange();
      })
      .catch((e: Error) => setError(e.message))
      .finally(() => setBusy(false));
  };

  if (confirming) {
    return (
      <div className="admin-reset__confirm">
        <span>Start counting {what} from now? Older data is kept and can be restored.</span>
        <button type="button" className="admin-btn admin-btn--sm admin-btn--primary" disabled={busy} onClick={() => run("POST")}>
          {busy ? "Resetting…" : "Reset"}
        </button>
        <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={() => setConfirming(false)}>
          Cancel
        </button>
        {error && <span style={{ color: "var(--status-bad)" }}>{error}</span>}
      </div>
    );
  }

  return (
    <div className="admin-reset">
      <button
        type="button"
        className="admin-btn admin-btn--sm"
        onClick={() => setConfirming(true)}
        title={baseline ? `Counting since ${fmtDateTime(baseline.reset_at)}` : undefined}
      >
        Reset metrics
      </button>
      {baseline && (
        <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" disabled={busy} onClick={() => run("DELETE")}>
          Restore full history
        </button>
      )}
      {error && <span style={{ color: "var(--status-bad)" }}>{error}</span>}
    </div>
  );
}

/** Tells the reader the numbers below start at a reset, not at the window's edge. */
export function BaselineBanner({ baseline }: { baseline: Baseline | null | undefined }) {
  if (!baseline) return null;
  return (
    <div className="admin-baseline-banner">
      <Badge tone="info">Reset</Badge>
      <span>
        Counting since <strong>{fmtDateTime(baseline.reset_at)}</strong> ({fmtRelative(baseline.reset_at)})
        {baseline.reset_by ? ` by ${baseline.reset_by}` : ""}. Earlier data is hidden, not deleted.
      </span>
    </div>
  );
}

// ── Overlays ──────────────────────────────────────────────────

function useEscape(onClose: () => void) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose]);
}

/** A side sheet for detail views. Escape and the backdrop close it. */
export function Drawer({ title, onClose, children, actions }: { title: ReactNode; onClose: () => void; children: ReactNode; actions?: ReactNode }) {
  useEscape(onClose);
  return (
    <div className="admin-drawer" role="presentation">
      <div className="admin-drawer__backdrop" onClick={onClose} />
      <aside className="admin-drawer__panel" role="dialog" aria-modal="true" aria-label={typeof title === "string" ? title : "Details"}>
        <header className="admin-drawer__head">
          <h2 className="admin-drawer__title">{title}</h2>
          {actions}
          <button type="button" className="admin-btn admin-btn--ghost admin-btn--sm" onClick={onClose} aria-label="Close">
            Close
          </button>
        </header>
        <div className="admin-drawer__body">{children}</div>
      </aside>
    </div>
  );
}

/** A small centred dialog for a decision that needs input or a second look. */
export function Dialog({ title, onClose, children, footer }: { title: string; onClose: () => void; children: ReactNode; footer: ReactNode }) {
  useEscape(onClose);
  return (
    <div className="admin-dialog" role="presentation">
      <div className="admin-drawer__backdrop" onClick={onClose} />
      <div className="admin-dialog__panel" role="dialog" aria-modal="true" aria-label={title}>
        <h2 className="admin-dialog__title">{title}</h2>
        <div className="admin-dialog__body">{children}</div>
        <div className="admin-dialog__foot">{footer}</div>
      </div>
    </div>
  );
}

/** A plain data table: rows of cells under labelled columns. On a phone each row becomes a card. */
export function SimpleTable({ head, rows, empty = "Nothing to show." }: { head: { label: string; num?: boolean }[]; rows: ReactNode[][]; empty?: ReactNode }) {
  if (rows.length === 0) return <Empty>{empty}</Empty>;
  return (
    <div className="admin-table-wrap">
      <table className="admin-table admin-table--auto">
        <thead>
          <tr>
            {head.map((h) => (
              <th key={h.label} className={h.num ? "num" : undefined}>
                {h.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={i}>
              {r.map((cell, j) => (
                <td key={j} className={head[j]?.num ? "num" : undefined} data-label={head[j]?.label}>
                  {cell}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
