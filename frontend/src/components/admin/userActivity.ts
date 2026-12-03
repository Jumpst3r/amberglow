/**
 * How recently an account used the app, bucketed for the admin user list.
 * Pure so the thresholds are unit-testable and shared by the filter, the
 * summary tiles and the row marker.
 */

export type Activity = "active" | "recent" | "inactive" | "never";

/** Seen within this many days counts as active. */
export const ACTIVE_DAYS = 7;
/** Seen within this many days (but not active) counts as recent; older is inactive. */
export const RECENT_DAYS = 30;

const DAY_MS = 86_400_000;

export function activityOf(lastSeenAt: string | null | undefined, now: number = Date.now()): Activity {
  if (!lastSeenAt) return "never";
  const t = new Date(lastSeenAt).getTime();
  if (Number.isNaN(t)) return "never";
  const days = (now - t) / DAY_MS;
  if (days <= ACTIVE_DAYS) return "active";
  if (days <= RECENT_DAYS) return "recent";
  return "inactive";
}

export const ACTIVITY_LABEL: Record<Activity, string> = {
  active: "Active",
  recent: "Recent",
  inactive: "Inactive",
  never: "Never seen",
};

export const ACTIVITY_HINT: Record<Activity, string> = {
  active: `Used the app in the last ${ACTIVE_DAYS} days`,
  recent: `Last seen ${ACTIVE_DAYS} to ${RECENT_DAYS} days ago`,
  inactive: `Not seen for more than ${RECENT_DAYS} days`,
  never: "No sign-in or request recorded",
};
