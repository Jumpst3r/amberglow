// The card every maintenance job is shown in, its running/done badge, the
// run/cancel action and the schedule control.

import { useState, type ReactNode } from "react";
import { Badge, Details, ErrorBanner, Panel } from "./ui";
import { adminSend } from "./useAdminData";
import { fmtDateTime, fmtRelative } from "./format";
import type { JobSchedule, RunState } from "./useJob";

/** The common frame of every job: what it does, its state, one action. */
export function JobCard({
  title,
  summary,
  details,
  status,
  action,
  error,
  children,
  schedule,
  variant,
}: {
  title: string;
  summary: ReactNode;
  details?: ReactNode;
  status?: ReactNode;
  action: ReactNode;
  error?: string | null;
  children?: ReactNode;
  /** A ScheduleControl, shown under the status line. */
  schedule?: ReactNode;
  variant?: "danger";
}) {
  return (
    <Panel title={title} description={summary} actions={action} variant={variant}>
      <div className="admin-job">
        {(status || schedule) && (
          <div className="admin-job__meta">
            {status && <div className="admin-job__status">{status}</div>}
            {schedule}
          </div>
        )}
        {children}
        {error && <ErrorBanner message={error} />}
        {details && <Details summary="How it works">{details}</Details>}
      </div>
    </Panel>
  );
}

/** The state of the last or current run, as one badge. */
export function RunningBadge({ s }: { s: RunState | null }) {
  if (!s) return null;
  if (s.running) return <Badge tone="info">{s.cancel_requested ? "Stopping" : "Running"}</Badge>;
  switch (s.status) {
    case "finished":
      return <Badge tone="good">Done</Badge>;
    case "cancelled":
      return <Badge tone="warn">Cancelled</Badge>;
    case "interrupted":
      return <Badge tone="bad">Interrupted</Badge>;
    default:
      return null;
  }
}

/**
 * Start a job, or stop the one running. One button either way, so the card's
 * corner never jumps between layouts.
 */
export function JobAction({
  running,
  starting,
  cancelling,
  onStart,
  onCancel,
  label,
  disabledReason,
}: {
  running: boolean;
  starting: boolean;
  cancelling: boolean;
  onStart: () => void;
  onCancel: () => void;
  label: string;
  /** Shown instead of label, with the button disabled: "Nothing to do". */
  disabledReason?: string;
}) {
  if (running) {
    return (
      <button type="button" className="admin-btn admin-btn--sm admin-btn--danger-ghost" onClick={onCancel} disabled={cancelling}>
        {cancelling ? "Stopping…" : "Stop"}
      </button>
    );
  }
  return (
    <button type="button" className="admin-btn admin-btn--primary admin-btn--sm" onClick={onStart} disabled={starting || !!disabledReason}>
      {starting ? "Starting…" : disabledReason || label}
    </button>
  );
}

const INTERVALS = [
  { value: 0, label: "Off" },
  { value: 1, label: "Daily" },
  { value: 3, label: "Every 3 days" },
  { value: 7, label: "Weekly" },
  { value: 14, label: "Every 2 weeks" },
  { value: 30, label: "Monthly" },
];

/** "Runs weekly · next in 3 days", with a select to change or turn it off. */
export function ScheduleControl({ kind, schedule, onSaved }: { kind: string; schedule: JobSchedule | null | undefined; onSaved: () => void }) {
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (!schedule) return null;
  const value = schedule.enabled ? schedule.interval_days : 0;
  const options = INTERVALS.some((o) => o.value === value) ? INTERVALS : [...INTERVALS, { value, label: `Every ${value} days` }];

  const save = (days: number) => {
    setSaving(true);
    setError(null);
    adminSend(`/api/admin/job-schedules/${kind}`, "PUT", { enabled: days > 0, interval_days: days > 0 ? days : schedule.interval_days })
      .then(onSaved)
      .catch((e: Error) => setError(e.message))
      .finally(() => setSaving(false));
  };

  const next = schedule.next_run_at ? new Date(schedule.next_run_at) : null;
  const nextText = !schedule.enabled ? "Runs only when started here" : next && next.getTime() <= Date.now() + 60_000 ? "Next run due now" : `Next run ${fmtRelative(next)}`;

  return (
    <div className="admin-schedule">
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <rect x="3" y="4" width="18" height="17" rx="2" />
        <path d="M16 2v4M8 2v4M3 10h18" />
      </svg>
      <label className="admin-schedule__label">
        <span className="sr-only">Schedule</span>
        <select className="admin-input admin-input--sm" value={value} onChange={(e) => save(Number(e.target.value))} disabled={saving} aria-label="How often this job runs on its own">
          {options.map((o) => (
            <option key={o.value} value={o.value}>
              {o.value === 0 ? "Automatic runs off" : `Runs ${o.label.toLowerCase()}`}
            </option>
          ))}
        </select>
      </label>
      <span className="admin-schedule__next" title={next && schedule.enabled ? fmtDateTime(next) : undefined}>
        {saving ? "Saving…" : nextText}
      </span>
      {error && <span className="admin-schedule__error">{error}</span>}
    </div>
  );
}
