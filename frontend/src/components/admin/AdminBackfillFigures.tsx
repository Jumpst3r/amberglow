import { Chips, Progress } from "./ui";
import { fmtInt, timeLeft } from "./format";
import { JobAction, JobCard, RunningBadge } from "./adminJobs";
import { type RunState, lastRun, useJob } from "./useJob";

interface BackfillFiguresStatus extends RunState {
  counters: {
    total: number;
    processed: number;
    failed: number;
    with_none: number;
    figures: number;
    tables: number;
  };
  /** Papers a run started now would read. */
  remaining?: number;
}

/**
 * Reads the figures and tables of the papers added before answers could show
 * them. New uploads are read as they come in.
 */
export default function BackfillFiguresJob() {
  const { status: s, error, starting, running, start, cancel, cancelling } = useJob<BackfillFiguresStatus>("/api/admin/backfill-figures");
  const k = s?.counters;
  const hasRun = !!s?.started_at && (k?.total ?? 0) > 0;
  const finished = !!s && !running && !!s.finished_at && (s.status ?? "finished") === "finished";
  const left = running && k ? timeLeft(s?.started_at, k.processed, k.total) : "";

  return (
    <JobCard
      title="Read figures and tables"
      summary="Finds the figures and tables in papers uploaded before answers could show them, so that answers about those papers can show them too."
      action={
        <JobAction
          running={running}
          starting={starting}
          cancelling={cancelling}
          onStart={() => start()}
          onCancel={cancel}
          label="Run now"
          disabledReason={s && s.remaining === 0 ? "Nothing to do" : undefined}
        />
      }
      error={error}
      status={
        s && (
          <>
            <RunningBadge s={s} /> {lastRun(s) ?? "Never run"}
            {!running && typeof s.remaining === "number" && s.remaining > 0 && (
              <> · <strong>{fmtInt(s.remaining)}</strong> {s.remaining === 1 ? "paper" : "papers"} to read</>
            )}
          </>
        )
      }
      details={
        <p>
          The ingestion worker reads each PDF’s layout: it finds every caption, then the drawing or table that belongs to it, and stores that
          part of the page as an image with the caption’s text. No AI model is called and nothing is re-embedded, so it costs no AI credits and
          search keeps working meanwhile. New uploads go through the same worker and are read first.
          Stop ends the run after the paper being read; the next run carries on with the rest. Papers in the trash are left out.
        </p>
      }
    >
      {k && hasRun && (
        <>
          <Progress label="Papers" processed={k.processed} total={k.total} active={running} done={finished} note={left || undefined} />
          <Chips items={[
            { label: "figures", value: fmtInt(k.figures), tone: k.figures ? "good" : undefined },
            { label: "tables", value: fmtInt(k.tables), tone: k.tables ? "good" : undefined },
            { label: "papers with neither", value: fmtInt(k.with_none) },
            { label: "could not be read", value: fmtInt(k.failed), tone: k.failed ? "bad" : undefined },
          ]} />
        </>
      )}
    </JobCard>
  );
}
