import { authFetch } from "./authFetch";

/**
 * What one account is storing, against what it is allowed to store.
 *
 * Mirrors db.UserStorage on the server. The breakdown matters as much as the
 * total: "you are nearly full" is only actionable next to "and a third of it
 * is in the trash".
 */
export interface StorageUsage {
  used_bytes: number;
  library_bytes: number;
  trash_bytes: number;
  pending_bytes: number;
  /** Notes, conversations and highlights, at their stored size. Older
   *  servers leave it out. */
  data_bytes?: number;
  /** The flat allowance each paper's record counts (record_bytes_per_document
   *  per paper, library and trash), already inside library and trash bytes. */
  records_bytes?: number;
  record_bytes_per_document?: number;
  limit_bytes: number;
  remaining_bytes: number;
  document_count: number;
  trash_document_count?: number;
  /** Papers being added right now, counted against document_limit. */
  pending_document_count?: number;
  /** Most papers the account can hold, library and trash together; 0 for
   *  no cap. */
  document_limit?: number;
  /** May exceed 100: a limit lowered under an existing library puts an
   *  account over it without anything having been uploaded. */
  percent_used: number;
}

export async function fetchStorageUsage(): Promise<StorageUsage> {
  const res = await authFetch("/api/user/storage", { credentials: "include" });
  if (!res.ok) throw new Error("failed to load storage usage");
  return (await res.json()) as StorageUsage;
}

/**
 * A byte count in the units people read a disk in: whole units, and one
 * decimal below ten so 1.4 GB does not round to the same "1 GB" as 1.0.
 *
 * Matches db.FormatBytes on the server, so the meter and the refusal message
 * an upload comes back with say the same number the same way.
 */
export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  const unit = 1024;
  if (n < unit) return `${Math.round(n)} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = n;
  let idx = -1;
  while (value >= unit && idx < units.length - 1) {
    value /= unit;
    idx++;
  }
  return value < 10 ? `${value.toFixed(1)} ${units[idx]}` : `${Math.round(value)} ${units[idx]}`;
}

/** How full the bar is drawn, clamped: a library over its limit fills it
 *  completely rather than running off the end of the track. */
export function fillPercent(usage: StorageUsage): number {
  if (!usage.limit_bytes) return 0;
  return Math.max(0, Math.min(100, (usage.used_bytes / usage.limit_bytes) * 100));
}

/** Under this share of the bar a slice would be about a pixel wide. */
const NEGLIGIBLE_PERCENT = 0.2;

/**
 * One part of the breakdown as a bar width, in percent of the limit, or of
 * what is used when there is no limit. A small part is floored so it can be
 * seen; a negligible one is not drawn, rather than drawn many times its size.
 */
export function slicePercent(bytes: number, usage: Pick<StorageUsage, "limit_bytes" | "used_bytes">): number {
  const whole = usage.limit_bytes || usage.used_bytes;
  if (!whole) return 0;
  const percent = (bytes / whole) * 100;
  if (percent < NEGLIGIBLE_PERCENT) return 0;
  return Math.max(1, Math.min(100, percent));
}

/** Three states, because they call for three different things from the
 *  reader: nothing, a look at the trash, and a decision about what to keep. */
type StorageLevel = "ok" | "warning" | "full";

export function storageLevel(usage: StorageUsage): StorageLevel {
  // No limit (limit_bytes 0): never full, though remaining_bytes reads 0.
  if (!usage.limit_bytes) return "ok";
  if (usage.remaining_bytes <= 0) return "full";
  if (usage.limit_bytes > 0 && usage.used_bytes / usage.limit_bytes >= 0.8) return "warning";
  return "ok";
}
