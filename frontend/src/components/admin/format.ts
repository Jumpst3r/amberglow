// Number and time formatting shared by the admin console pages. One place, so
// the same quantity reads the same way on every page.

const intFmt = new Intl.NumberFormat();
const compactFmt = new Intl.NumberFormat(undefined, { notation: "compact", maximumFractionDigits: 1 });

export function fmtInt(n: number | null | undefined): string {
  return n == null || Number.isNaN(n) ? "—" : intFmt.format(Math.round(n));
}

/** 1.2K, 3.4M — for large counts in tiles and axes. Exact below 10,000. */
export function fmtCompact(n: number | null | undefined): string {
  if (n == null || Number.isNaN(n)) return "—";
  return Math.abs(n) < 10_000 ? intFmt.format(Math.round(n)) : compactFmt.format(n);
}

/** A 0–1 fraction as a percentage. */
export function fmtPct(frac: number | null | undefined, digits = 0): string {
  if (frac == null || Number.isNaN(frac)) return "—";
  const pct = frac * 100;
  // Keep one decimal for small non-zero rates so 0.4% does not read as 0%.
  const d = digits === 0 && pct > 0 && pct < 1 ? 1 : digits;
  return `${pct === 100 ? 100 : pct.toFixed(d)}%`;
}

/** "1 paper", "2 papers": a count with its noun. */
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${fmtInt(n)} ${n === 1 ? one : many}`;
}

/** Part of a whole: a percentage, or the counts themselves ("9 of 9") while
 *  the whole is too small for a percentage to mean much. */
export function fmtShare(part: number, whole: number, digits = 0, minSample = 20): string {
  if (whole <= 0) return "—";
  return whole < minSample ? `${fmtInt(part)} of ${fmtInt(whole)}` : fmtPct(part / whole, digits);
}

/** A stored answer rating in the app's words. The app offers two thumbs, kept
 *  as "excellent" and "bad"; the words between come from the older scale. */
export function ratingLabel(score: string | null | undefined): string {
  if (!score) return "—";
  if (score === "excellent" || score === "good") return "Helpful";
  if (score === "poor" || score === "bad") return "Not helpful";
  return score.charAt(0).toUpperCase() + score.slice(1);
}

export function fmtScore(n: number | null | undefined): string {
  return n == null || Number.isNaN(n) ? "—" : n.toFixed(2);
}

export function fmtDuration(ms: number | null | undefined): string {
  if (ms == null || Number.isNaN(ms) || ms <= 0) return "—";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)} s`;
  if (ms < 3_600_000) return `${(ms / 60_000).toFixed(1)} min`;
  return `${(ms / 3_600_000).toFixed(1)} h`;
}

/** Short axis label for a duration. */
export function fmtDurationTick(ms: number): string {
  if (ms <= 0) return "0";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 60_000) return `${+(ms / 1000).toFixed(1)}s`;
  return `${+(ms / 60_000).toFixed(1)}m`;
}

const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });

export function fmtRelative(value: string | Date | null | undefined): string {
  if (!value) return "—";
  const t = typeof value === "string" ? new Date(value) : value;
  const diff = (t.getTime() - Date.now()) / 1000;
  const abs = Math.abs(diff);
  if (abs < 45) return "just now";
  if (abs < 3600) return rtf.format(Math.round(diff / 60), "minute");
  if (abs < 86_400) return rtf.format(Math.round(diff / 3600), "hour");
  if (abs < 86_400 * 30) return rtf.format(Math.round(diff / 86_400), "day");
  return t.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
}

export function fmtDateTime(value: string | Date | null | undefined): string {
  if (!value) return "—";
  const t = typeof value === "string" ? new Date(value) : value;
  return t.toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

export function fmtDate(value: string | Date | null | undefined): string {
  if (!value) return "—";
  const t = typeof value === "string" ? new Date(value) : value;
  return t.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
}

/** "2026-09-14" or "2026-09-14 13:00" → "Sep 14" / "13:00". */
export function fmtBucket(bucket: string, unit: "day" | "hour" | string = "day"): string {
  if (unit === "hour" && bucket.length > 10) return bucket.slice(11, 16);
  const d = new Date(`${bucket.slice(0, 10)}T00:00:00Z`);
  if (Number.isNaN(d.getTime())) return bucket;
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric", timeZone: "UTC" });
}

/** Relative change from prev to cur, or null when there is nothing to compare. */
export function relChange(cur: number, prev: number | null | undefined): number | null {
  if (prev == null || prev === 0) return null;
  return (cur - prev) / prev;
}

export function median(xs: number[]): number | null {
  if (xs.length === 0) return null;
  const s = [...xs].sort((a, b) => a - b);
  const mid = Math.floor(s.length / 2);
  return s.length % 2 ? s[mid] : (s[mid - 1] + s[mid]) / 2;
}

/** YYYY-MM-DD for a date in UTC. */
function isoDay(d: Date): string {
  return d.toISOString().slice(0, 10);
}

/**
 * Zero-fills a sparse per-day series over the trailing `days` days ending
 * today (UTC), so charts keep an even x-axis and quiet days read as zero.
 */
export function fillDays(points: { date: string; count: number }[], days: number): { date: string; count: number }[] {
  const byDay = new Map(points.map((p) => [p.date.slice(0, 10), p.count]));
  const out: { date: string; count: number }[] = [];
  const today = new Date();
  for (let i = days - 1; i >= 0; i--) {
    const d = new Date(Date.UTC(today.getUTCFullYear(), today.getUTCMonth(), today.getUTCDate() - i));
    const key = isoDay(d);
    out.push({ date: key, count: byDay.get(key) ?? 0 });
  }
  return out;
}

export function sum(xs: number[]): number {
  return xs.reduce((a, b) => a + b, 0);
}

/** Bytes as KB/MB/GB with one decimal. */
export function fmtBytes(n: number | null | undefined): string {
  if (n == null || !Number.isFinite(n)) return "—";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${i === 0 ? v : v.toFixed(1)} ${units[i]}`;
}

let costCurrency = "USD";

/**
 * Sets the ISO currency every cost in the console is in. The backend reports
 * it with each cost payload and the attention poll; it is whatever currency
 * the configured AI prices are in.
 */
export function setCostCurrency(code: string | null | undefined) {
  if (code && /^[A-Z]{3}$/.test(code)) costCurrency = code;
}

export function getCostCurrency(): string {
  return costCurrency;
}

/** Micro-units of the cost currency as e.g. "CHF 1.23", or two significant digits below 1. */
export function fmtCost(micros: number | null | undefined): string {
  if (micros == null || !Number.isFinite(micros)) return "—";
  const d = micros / 1e6;
  const opts: Intl.NumberFormatOptions =
    d >= 0.1 || d === 0
      ? { minimumFractionDigits: 2, maximumFractionDigits: 2 }
      : { minimumSignificantDigits: 1, maximumSignificantDigits: 2 };
  try {
    return new Intl.NumberFormat(undefined, { style: "currency", currency: costCurrency, ...opts }).format(d);
  } catch {
    return `${costCurrency} ${d.toFixed(2)}`;
  }
}

/** "about 5 min left", from the pace so far; "" until there is one. */
export function timeLeft(startedAt: string | undefined, processed: number, total: number, now = Date.now()): string {
  const elapsed = startedAt ? now - new Date(startedAt).getTime() : 0;
  if (processed < 3 || processed >= total || !(elapsed > 0)) return "";
  const minutes = ((elapsed / processed) * (total - processed)) / 60_000;
  if (minutes < 1) return "less than a minute left";
  if (minutes < 90) return `about ${Math.round(minutes)} min left`;
  return `about ${Math.round(minutes / 60)} h left`;
}
