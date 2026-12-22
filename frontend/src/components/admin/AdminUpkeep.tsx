// The Overview's maintenance summary: what the scheduled metadata jobs did
// last, what they would work on now, and when they next run.

import { Link } from "react-router-dom";
import { Badge, Empty, Panel } from "./ui";
import { RunningBadge } from "./adminJobs";
import { fmtDateTime, fmtInt, fmtRelative } from "./format";
import { lastRun, type RunState } from "./useJob";

export interface MetadataQueue extends RunState {
  candidates?: { revert?: number; dblp?: number; title?: number; creators?: number; creators_dblp?: number; references?: number; cited_by?: number };
  index_available?: boolean;
}

function nextRun(s: RunState | null): string {
  const sc = s?.schedule;
  if (!sc) return "—";
  if (!sc.enabled) return "Automatic runs off";
  if (!sc.next_run_at) return "—";
  const at = new Date(sc.next_run_at);
  return at.getTime() <= Date.now() + 60_000 ? "Due now" : fmtRelative(at);
}

function JobLine({ name, s, extra }: { name: string; s: RunState | null; extra?: React.ReactNode }) {
  return (
    <li className="admin-upkeep__job">
      <div className="admin-upkeep__name">
        <strong>{name}</strong>
        <RunningBadge s={s} />
      </div>
      <div className="admin-upkeep__line">{(s && lastRun(s)) || "Never run"}</div>
      <div className="admin-upkeep__line" title={s?.schedule?.next_run_at ? fmtDateTime(s.schedule.next_run_at) : undefined}>
        Next: {nextRun(s)}
      </div>
      {extra}
    </li>
  );
}

/** One panel, two jobs, and the queue of papers the backfill would fill in. */
export default function UpkeepPanel({ meta, refresh, loading }: { meta: MetadataQueue | null; refresh: RunState | null; loading: boolean }) {
  const c = meta?.candidates;
  const queue = c
    ? [
        { label: "DBLP match", n: c.dblp ?? 0 },
        { label: "DOI by title", n: c.title ?? 0 },
        { label: "Authors", n: (c.creators ?? 0) + (c.creators_dblp ?? 0) },
        { label: "References", n: c.references ?? 0 },
        { label: "Cited by", n: c.cited_by ?? 0 },
      ]
    : [];
  const waiting = queue.reduce((a, q) => a + q.n, 0);
  return (
    <Panel
      title="Metadata upkeep"
      description="The scheduled jobs that keep every library’s citations complete and current."
      actions={
        <Link to="/console/maintenance" className="admin-btn admin-btn--sm">
          Open maintenance
        </Link>
      }
    >
      {!meta && !refresh ? (
        <Empty>{loading ? "Loading…" : "Not loaded."}</Empty>
      ) : (
        <div className="admin-upkeep">
          <ul className="admin-upkeep__jobs">
            <JobLine name="Complete missing metadata" s={meta} extra={meta?.index_available === false ? <div className="admin-upkeep__line"><Badge tone="warn">No DBLP index</Badge></div> : null} />
            <JobLine name="Refresh citations" s={refresh} />
          </ul>
          {c && (
            <div className="admin-upkeep__queue">
              <div className="admin-upkeep__total" title="A paper can wait in more than one step, so the counts don’t add up to papers.">
                {waiting > 0 ? "Papers waiting for the next backfill, by step" : "No papers wait for the next backfill"}
              </div>
              {waiting > 0 && <ul>
                {queue.map((q) => (
                  <li key={q.label} className={q.n ? undefined : "is-zero"}>
                    <span>{q.label}</span>
                    <strong>{fmtInt(q.n)}</strong>
                  </li>
                ))}
              </ul>}
            </div>
          )}
        </div>
      )}
    </Panel>
  );
}
