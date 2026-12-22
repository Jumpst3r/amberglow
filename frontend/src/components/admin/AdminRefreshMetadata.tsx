import { useState } from "react";
import { Chips, Progress } from "./ui";
import { fmtInt } from "./format";
import { JobAction, JobCard, RunningBadge, ScheduleControl } from "./adminJobs";
import { type RunState, lastRun, useJob } from "./useJob";

interface RefreshMetadataStatus extends RunState {
  force: boolean;
  counters: {
    total: number;
    processed: number;
    refreshed: number;
    throttled: number;
    skipped: number;
    no_data: number;
    changed: number;
    new_citations: number;
    new_citing: number;
    new_references: number;
  };
}

/**
 * Library-wide version of "Refresh metadata" in a paper's detail pane: the
 * cited-by count, citing papers and references for every paper with a DOI.
 */
export default function RefreshMetadataJob() {
  const { status: s, error, starting, running, start, cancel, cancelling, reload } = useJob<RefreshMetadataStatus>("/api/admin/refresh-metadata");
  const [force, setForce] = useState(false);
  const k = s?.counters;
  const hasRun = !!s?.started_at && (k?.total ?? 0) > 0;
  const finished = !!s && !running && !!s.finished_at && (s.status ?? "finished") === "finished";

  return (
    <JobCard
      title="Refresh citations for all papers"
      summary="Re-fetches the cited-by count, citing papers and references of every paper with a DOI from OpenCitations and OpenAlex. Feeds the Discover page and every paper’s Cited column."
      action={
        <div className="admin-job__action">
          {!running && (
            <label className="admin-check" title="Also refresh papers refreshed in the last 24 hours">
              <input type="checkbox" checked={force} onChange={(e) => setForce(e.target.checked)} />
              Include recent
            </label>
          )}
          <JobAction
            running={running}
            starting={starting}
            cancelling={cancelling}
            onStart={() => start(force ? { force: "true" } : undefined)}
            onCancel={cancel}
            label="Run now"
          />
        </div>
      }
      error={error}
      schedule={<ScheduleControl kind="refresh-metadata" schedule={s?.schedule} onSaved={reload} />}
      status={
        s?.started_at ? (
          <>
            <RunningBadge s={s} /> {lastRun(s)}
            {s.force ? " · included papers refreshed in the last 24 hours" : ""}
          </>
        ) : (
          "Never run"
        )
      }
      details={
        <p>
          Uses the same code as the per-paper action, so the shared OpenCitations and OpenAlex rate limiters, each owner’s source opt-outs
          and the rule that a failed fetch never wipes stored data all apply. Papers refreshed in the last 24 hours are left alone unless
          “Include recent” is ticked. Scheduled runs never include them. A full pass takes a while; Stop ends it after the current paper.
        </p>
      }
    >
      {k && hasRun && (
        <>
          <Progress label="Papers" processed={k.processed} total={k.total} active={running} done={finished} />
          <Chips items={[
            { label: "new citations", value: fmtInt(k.new_citations), tone: k.new_citations ? "good" : undefined },
            { label: "new citing papers", value: fmtInt(k.new_citing), tone: k.new_citing ? "good" : undefined },
            { label: "new references", value: fmtInt(k.new_references), tone: k.new_references ? "good" : undefined },
            { label: "papers changed", value: fmtInt(k.changed) },
            { label: "refreshed", value: fmtInt(k.refreshed) },
            { label: "refreshed under 24 h ago", value: fmtInt(k.throttled) },
            { label: "skipped", value: fmtInt(k.skipped) },
            { label: "no source answered", value: fmtInt(k.no_data), tone: k.no_data ? "bad" : undefined },
          ]} />
        </>
      )}
    </JobCard>
  );
}
