/**
 * The app's one way of saying when something happened, in lists and feeds:
 * relative while it is recent ("just now", "5m ago", "3h ago", "2d ago"),
 * then a day with the month spelt out ("3 Dec" or "Dec 3" as the reader's
 * locale has it, with the year once it is not this year's). Never a numeric
 * date such as 12/3/2026, which reads as two different days in Europe and
 * the US.
 */

/** Past this, a relative age stops being useful and the day is given. */
const RELATIVE_FOR_DAYS = 7;

interface WhenOptions {
  /** The moment to count from; now by default. */
  now?: number;
  /** For tests; the reader's own locale otherwise. */
  locale?: string;
}

function toDate(value: string | number | Date): Date {
  return value instanceof Date ? value : new Date(value);
}

const formatters = new Map<string, Intl.DateTimeFormat>();

function formatter(locale: string | undefined, withYear: boolean): Intl.DateTimeFormat {
  const key = `${locale ?? ""}|${withYear ? "y" : ""}`;
  let f = formatters.get(key);
  if (!f) {
    f = new Intl.DateTimeFormat(locale, withYear
      ? { day: "numeric", month: "short", year: "numeric" }
      : { day: "numeric", month: "short" });
    formatters.set(key, f);
  }
  return f;
}

/** "3 Dec" / "Dec 3" this year, "3 Dec 2025" / "Dec 3, 2025" otherwise; ""
 *  for a value that is not a date. */
export function formatDay(value: string | number | Date, opts: WhenOptions = {}): string {
  const d = toDate(value);
  if (Number.isNaN(d.getTime())) return "";
  const thisYear = new Date(opts.now ?? Date.now()).getFullYear();
  return formatter(opts.locale, d.getFullYear() !== thisYear).format(d);
}

/** When something happened: relative within a week, the day after that. */
export function formatWhen(value: string | number | Date, opts: WhenOptions = {}): string {
  const d = toDate(value);
  const then = d.getTime();
  if (Number.isNaN(then)) return "";
  const seconds = Math.floor(((opts.now ?? Date.now()) - then) / 1000);
  // A clock a little ahead of ours is still "just now"; far ahead, a day.
  if (seconds < -300) return formatDay(d, opts);
  if (seconds < 60) return "just now";
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  const days = Math.floor(hours / 24);
  if (days < RELATIVE_FOR_DAYS) return `${days}d ago`;
  return formatDay(d, opts);
}

/** The exact moment, for a tooltip: "Dec 3, 2026, 10:05 AM" or
 *  "3 Dec 2026, 10:05", month spelt out; "" for a value that is not a date. */
export function formatMoment(value: string | number | Date, opts: Pick<WhenOptions, "locale"> = {}): string {
  const d = toDate(value);
  if (Number.isNaN(d.getTime())) return "";
  return new Intl.DateTimeFormat(opts.locale, { dateStyle: "medium", timeStyle: "short" }).format(d);
}
