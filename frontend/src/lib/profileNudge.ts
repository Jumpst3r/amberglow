/**
 * Whether to ask an un-onboarded user for their academic field.
 *
 * Dismissing the banner is final: it is recorded in localStorage (as the library
 * size it was dismissed at, kept for reference) and never returns, however many
 * papers are added later. The profile is still reachable from Settings → Profile.
 * Once the profile is saved, `onboarding_completed` goes true on the server and
 * none of this is consulted again.
 */

export const NUDGE_SNOOZE_KEY = "profile-nudge-snoozed-at";
/** The pre-snooze permanent flag, still present in existing browsers. */
export const LEGACY_NUDGE_KEY = "profile-nudge-dismissed";

/** Minimal view of the storage API, so the rules can be tested without a DOM. */
export interface NudgeStore {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

function defaultStore(): NudgeStore | null {
  if (typeof window === "undefined") return null;
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

/**
 * Library size the nudge was last dismissed at, or null if it never was.
 *
 * Unreadable storage (private browsing, blocked site data) reads as "never
 * dismissed": showing the ask one extra time costs far less than the silence
 * this function exists to end.
 */
export function readNudgeSnooze(store: NudgeStore | null = defaultStore()): number | null {
  if (!store) return null;
  try {
    const raw = store.getItem(NUDGE_SNOOZE_KEY);
    if (raw !== null) {
      const n = Number.parseInt(raw, 10);
      // A non-numeric or negative value is corrupt, not a real snooze point.
      return Number.isFinite(n) && n >= 0 ? n : null;
    }
    // The old permanent flag recorded no count; it still means "dismissed".
    if (store.getItem(LEGACY_NUDGE_KEY) === "1") return 1;
  } catch {
    return null;
  }
  return null;
}

/** Records a dismissal at the current library size. Storage failure is not
 *  fatal — the caller holds the same value in state for this session. */
export function writeNudgeSnooze(
  docCount: number,
  store: NudgeStore | null = defaultStore(),
): void {
  if (!store) return;
  try {
    store.setItem(NUDGE_SNOOZE_KEY, String(docCount));
    store.removeItem(LEGACY_NUDGE_KEY);
  } catch {
    // Ignored: the session keeps the snooze in memory either way.
  }
}

/**
 * Whether to show the profile nudge.
 *
 * `docsLoaded` matters because zero is also the document count's pre-flight
 * value: asking before the library has been counted would put the banner in
 * front of a user whose papers simply have not arrived yet.
 */
export function shouldShowProfileNudge({
  docsLoaded,
  docCount,
  snoozedAt,
}: {
  docsLoaded: boolean;
  docCount: number;
  snoozedAt: number | null;
}): boolean {
  if (!docsLoaded || docCount <= 0) return false;
  // Any recorded dismissal is permanent.
  return snoozedAt === null;
}
