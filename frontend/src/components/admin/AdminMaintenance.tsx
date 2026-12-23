import { useEffect, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { adminSend, useAdminData } from "./useAdminData";
import { Badge, Chips, Details, Dialog, ErrorBanner, PageHeader, Progress, SectionTitle } from "./ui";
import { fmtInt } from "./format";
import { JobAction, JobCard, RunningBadge, ScheduleControl } from "./adminJobs";
import BackfillFiguresJob from "./AdminBackfillFigures";
import RefreshMetadataJob from "./AdminRefreshMetadata";
import { type RunState, lastRun, useJob } from "./useJob";
import { hasAdminAnalytics } from "../../ext";

// ── Metadata backfill ─────────────────────────────────────────

interface Counters {
  total: number;
  processed: number;
  skipped: number;
  errors: number;
}

interface BackfillStatus extends RunState {
  phase: "" | "revert" | "dblp" | "title" | "creators" | "references" | "cited_by" | "types";
  revert?: { total: number; processed: number; reverted: number; skipped: number; errors: number };
  run_id?: string;
  dblp: Counters & { ran: boolean; matched: number; upgraded: number; relinked: number; unmatched: number };
  title?: Counters & { matched: number; crossref: number; openalex: number; records: number; changed: number; unmatched: number };
  creators: Counters & { refreshed: number; parsed: number; names: number };
  references: Counters & { fetched: number; stored: number; filled: number };
  cited_by: Counters & { counts: number; citing: number };
  types?: Counters & { from_records: number; classified: number };
  min_references: number;
  index_available: boolean;
  index_version?: string;
  index_records?: number;
  candidates?: { revert?: number; dblp?: number; title?: number; creators?: number; creators_dblp?: number; references?: number; cited_by?: number; types?: number };
}

const PHASES = ["dblp", "title", "creators", "references", "cited_by", "types"] as const;
const METADATA_URL = "/api/admin/backfill-metadata";

const NO_TITLE = { total: 0, processed: 0, skipped: 0, errors: 0, matched: 0, crossref: 0, openalex: 0, records: 0, changed: 0, unmatched: 0 };

function BackfillJob({ job }: { job: ReturnType<typeof useJob<BackfillStatus>> }) {
  const { status: s, error, starting, running, start, cancel, cancelling, reload } = job;
  const title = s?.title ?? NO_TITLE;
  // Only a run that got to the end fills every bar; a stopped one shows how far it got.
  const finished = !!s && !running && !!s.finished_at && (s.status ?? "finished") === "finished";
  const hasRun = !!s?.started_at;
  const phaseIdx = s ? PHASES.indexOf(s.phase as (typeof PHASES)[number]) : -1;
  const minRefs = s?.min_references || 5;
  const c = s?.candidates;
  // Types counts too: with every other stage done, untyped entries are still
  // work, and "Nothing to do" would hide the one stage that has some.
  const queued = c ? [c.revert ?? 0, c.dblp, c.title ?? 0, c.creators, c.creators_dblp, c.references, c.cited_by, c.types ?? 0] : [];
  const pending = queued.length && queued.every((n) => typeof n === "number") ? (queued as number[]).reduce((a, b) => a + b, 0) : undefined;

  const phaseProps = (i: number) => ({ active: running && phaseIdx === i, done: finished || (running && phaseIdx > i) });

  return (
    <JobCard
      title="Complete missing metadata"
      summary="Completes every paper’s record from DBLP, Crossref, OpenCitations and OpenAlex: venue and DOI (by title when DBLP has no match), author names, references, then citing papers."
      action={
        <JobAction
          running={running}
          starting={starting}
          cancelling={cancelling}
          onStart={() => start()}
          onCancel={cancel}
          label="Run now"
          disabledReason={pending === 0 ? "Nothing to do" : undefined}
        />
      }
      error={error}
      schedule={<ScheduleControl kind="backfill-metadata" schedule={s?.schedule} onSaved={reload} />}
      status={
        s && (
          <>
            <RunningBadge s={s} /> {lastRun(s)}
            {s.index_available ? (
              <> · DBLP index <strong>{s.index_version || "unknown"}</strong>{s.index_records ? ` (${fmtInt(s.index_records)} records)` : ""}</>
            ) : (
              <>
                {lastRun(s) ? " · " : null}
                <Badge tone="warn">No DBLP index</Badge> the DBLP stage will be skipped (set <code>DBLP_INDEX_DIR</code>)
              </>
            )}
          </>
        )
      }
      details={
        <>
          <p>
            <strong>DBLP</strong> re-checks papers whose metadata is missing or only a <code>@misc</code> placeholder against the offline index,
            writing venue, year, pages and DOI for new matches. A <code>@misc</code> entry is replaced but keeps its cite key; hand-curated
            entries of any other type are never overwritten.
          </p>
          <p>
            <strong>Title search</strong> looks up every paper that still has no DOI and no DBLP match or typed BibTeX entry (typically outside
            computer science, with none printed on its first page) on Crossref’s reference matcher, then OpenAlex. A DBLP match is authoritative even
            without a DOI (USENIX registers none), so it is never searched. A hit is accepted only if its title is a near-verbatim match, it shares at
            least one author surname and its year is within one; with no author list the title must be long and exact. A matched DOI fills empty
            fields and caches the Crossref record. A search that found nothing is not repeated for 30 days; one that failed is retried next run.
          </p>
          <p>
            <strong>Creators</strong> re-takes author names from the matched DBLP record (which repairs affiliations read off the first page as
            authors) and parses the rest once, so the library, search and every citation export agree. Names corrected by hand are kept.
          </p>
          <p>
            <strong>References</strong> re-asks OpenCitations and OpenAlex for papers with fewer than {minRefs} references, usually from a fetch
            that ran while an index was down. <strong>Cited by</strong> then fills in citation counts and citing papers.
          </p>
          <p>
            <strong>Types</strong> then says what kind of work each untyped entry is, from its BibTeX entry or Crossref record, or for a
            stored PDF that is not a paper from its first page (up to 300 a run), so reports, standards and books are cited as such.
          </p>
          <p>Stages run in this order because DBLP and the title search supply the DOI the citation stages need. Each owner’s integration opt-outs are honored.</p>
        </>
      }
    >
      {c && !running && (
        <Chips
          items={[
            ...(c.revert ? [{ label: "Title matches to revert", value: c.revert, tone: "bad" as const }] : []),
            { label: "Waiting: DBLP", value: c.dblp ?? "?" },
            { label: "Title search", value: c.title ?? "?" },
            { label: "Authors", value: (c.creators ?? 0) + (c.creators_dblp ?? 0) },
            { label: "References", value: c.references ?? "?" },
            { label: "Cited by", value: c.cited_by ?? "?" },
            { label: "Types", value: c.types ?? "?" },
          ]}
        />
      )}
      {s && (running || hasRun) && (s.revert?.total ?? 0) > 0 && (
        <Chips items={[
          { label: "title matches reverted on DBLP papers", value: s.revert!.reverted, tone: s.revert!.reverted ? "good" : undefined },
          { label: "DOI edited since, kept", value: s.revert!.skipped },
          { label: "errors", value: s.revert!.errors, tone: s.revert!.errors ? "bad" : undefined },
        ]} />
      )}
      {s && (running || hasRun) && (
        <div className="admin-job__phases">
          <div>
            <Progress label="DBLP" processed={s.dblp.processed} total={s.dblp.total} note={s.dblp.ran ? undefined : "skipped, no index"} {...phaseProps(0)} />
            <Chips items={[
              { label: "matched", value: s.dblp.matched, tone: s.dblp.matched ? "good" : undefined },
              { label: "upgraded from @misc", value: s.dblp.upgraded, tone: s.dblp.upgraded ? "good" : undefined },
              { label: "still unmatched", value: s.dblp.unmatched },
              { label: "errors", value: s.dblp.errors, tone: s.dblp.errors ? "bad" : undefined },
            ]} />
          </div>
          <div>
            <Progress label="Title search" processed={title.processed} total={title.total} {...phaseProps(1)} />
            <Chips items={[
              { label: "DOI found", value: title.matched, tone: title.matched ? "good" : undefined },
              { label: "via Crossref", value: title.crossref },
              { label: "via OpenAlex", value: title.openalex },
              { label: "citations changed", value: title.changed },
              { label: "no verified match", value: title.unmatched },
              { label: "opted out", value: title.skipped },
              { label: "errors", value: title.errors, tone: title.errors ? "bad" : undefined },
            ]} />
          </div>
          <div>
            <Progress label="Authors" processed={s.creators.processed} total={s.creators.total} {...phaseProps(2)} />
            <Chips items={[
              { label: "from DBLP", value: s.creators.refreshed, tone: s.creators.refreshed ? "good" : undefined },
              { label: "parsed", value: s.creators.parsed, tone: s.creators.parsed ? "good" : undefined },
              { label: "names stored", value: s.creators.names },
              { label: "errors", value: s.creators.errors, tone: s.creators.errors ? "bad" : undefined },
            ]} />
          </div>
          <div>
            <Progress label="References" processed={s.references.processed} total={s.references.total} {...phaseProps(3)} />
            <Chips items={[
              { label: "fetched", value: s.references.fetched },
              { label: `now ${minRefs}+`, value: s.references.filled, tone: s.references.filled ? "good" : undefined },
              { label: "rows stored", value: s.references.stored },
              { label: "errors", value: s.references.errors, tone: s.references.errors ? "bad" : undefined },
            ]} />
          </div>
          <div>
            <Progress label="Cited by" processed={s.cited_by.processed} total={s.cited_by.total} {...phaseProps(4)} />
            <Chips items={[
              { label: "counts", value: s.cited_by.counts },
              { label: "citing lists", value: s.cited_by.citing },
              { label: "errors", value: s.cited_by.errors, tone: s.cited_by.errors ? "bad" : undefined },
            ]} />
          </div>
          {s.types && (
            <div>
              <Progress label="Types" processed={s.types.processed} total={s.types.total} {...phaseProps(5)} />
              <Chips items={[
                { label: "from records", value: s.types.from_records, tone: s.types.from_records ? "good" : undefined },
                { label: "read off the first page", value: s.types.classified, tone: s.types.classified ? "good" : undefined },
                { label: "left as they are", value: s.types.skipped },
                { label: "errors", value: s.types.errors, tone: s.types.errors ? "bad" : undefined },
              ]} />
            </div>
          )}
        </div>
      )}
    </JobCard>
  );
}

/**
 * The metadata backfill job. Its counters say what each stage did; there is
 * deliberately no per-paper log of what changed — which papers people keep is
 * not the console's to list.
 */
function MetadataBackfill() {
  const job = useJob<BackfillStatus>(METADATA_URL);
  return <BackfillJob job={job} />;
}

// ── Tracing ───────────────────────────────────────────────────

function TracingCard() {
  const { data, error, reload } = useAdminData<{ enabled: boolean; configured: boolean }>("/api/admin/tracing");
  const link = useAdminData<{ url: string }>("/api/admin/langsmith-url");
  const [busy, setBusy] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);

  const toggle = () => {
    if (!data) return;
    setBusy(true);
    setSendError(null);
    adminSend("/api/admin/tracing", "POST", { enabled: !data.enabled })
      .then(reload)
      .catch((e: Error) => setSendError(e.message))
      .finally(() => setBusy(false));
  };

  return (
    <JobCard
      title="LangSmith tracing"
      summary="Sends a trace of every answer pipeline run to LangSmith for debugging. Takes effect immediately; resets on restart."
      action={
        <div className="admin-toolbar">
          {link.data?.url && (
            <a href={link.data.url} target="_blank" rel="noopener noreferrer" className="admin-btn admin-btn--sm admin-btn--ghost">
              Open LangSmith ↗
            </a>
          )}
          <button type="button" className="admin-btn admin-btn--sm" onClick={toggle} disabled={busy || !data?.configured}>
            {busy ? "Updating…" : data?.enabled ? "Turn off" : "Turn on"}
          </button>
        </div>
      }
      error={error || sendError}
      status={
        data && (
          <>
            <Badge tone={data.enabled ? "good" : "neutral"}>{data.enabled ? "On" : "Off"}</Badge>
            {!data.configured && (
              <>
                {" "}
                Not configured. Set <code>TRACE_TO_LANGSMITH=1</code> and <code>LANGSMITH_API_KEY</code> at startup.
              </>
            )}
          </>
        )
      }
    />
  );
}

// ── Re-embed (destructive) ────────────────────────────────────

function ReembedCard() {
  const [confirm, setConfirm] = useState("");
  const [armed, setArmed] = useState(false);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<{ total: number; queued: number; skipped: number; errors?: string[] } | null>(null);
  const [startedAt, setStartedAt] = useState(0);
  const [done, setDone] = useState(0);
  const [pollError, setPollError] = useState<string | null>(null);

  const polling = !!result && result.queued > 0 && done < result.queued;

  // Progress comes from the ingestion job list: jobs created at or after the
  // trigger (5 s of slack for clock skew) that have reached a final stage.
  useEffect(() => {
    if (!polling) return;
    const iv = setInterval(() => {
      authFetch("/api/admin/jobs", { credentials: "include" })
        .then((r) => {
          if (!r.ok) throw new Error(`HTTP ${r.status}`);
          return r.json();
        })
        .then((jobs: { stage: string; created_at: string }[]) => {
          const batch = jobs.filter((j) => new Date(j.created_at).getTime() >= startedAt - 5000);
          setDone(batch.filter((j) => j.stage === "done" || j.stage === "failed").length);
          setPollError(null);
        })
        // Keeps polling; says so rather than leaving the bar frozen silently.
        .catch((e: Error) => setPollError(`Progress unavailable (${e.message}); retrying.`));
    }, 2000);
    return () => clearInterval(iv);
  }, [polling, startedAt]);

  const disarm = () => {
    setArmed(false);
    setConfirm("");
  };

  const trigger = () => {
    setRunning(true);
    setError(null);
    setResult(null);
    setDone(0);
    setStartedAt(Date.now());
    adminSend<{ total: number; queued: number; skipped: number; errors?: string[] }>("/api/admin/reembed-all")
      .then((d) => {
        setResult(d);
        setArmed(false);
        setConfirm("");
      })
      .catch((e: Error) => setError(e.message))
      .finally(() => setRunning(false));
  };

  return (
    <JobCard
      variant="danger"
      title="Re-embed every PDF"
      summary="Drops the search index and re-processes every stored PDF. Search returns nothing for a document until it has been re-processed."
      action={
        <button type="button" className="admin-btn admin-btn--sm admin-btn--danger-ghost" onClick={() => setArmed(true)} disabled={running || polling}>
          {polling ? "Re-embedding…" : "Re-embed all…"}
        </button>
      }
      error={armed ? null : error}
      details={
        <p>
          Recreates the Qdrant <code>documents</code> collection and re-queues every document with a stored PDF for chunking, embedding and AI
          summary regeneration on the ingestion workers. Postgres metadata (citations, DBLP matches, abstracts, sharing) is kept. Use it
          after a Qdrant volume wipe or an embedding model change.
        </p>
      }
    >
      {armed && (
        <Dialog
          title="Re-embed every PDF?"
          onClose={disarm}
          footer={
            <>
              <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={disarm}>
                Cancel
              </button>
              <button type="button" className="admin-btn admin-btn--sm admin-btn--danger" disabled={confirm.trim() !== "re-embed" || running} onClick={trigger}>
                {running ? "Queuing…" : "Drop index and re-embed"}
              </button>
            </>
          }
        >
          <p>
            The search index is dropped at once, for everyone. Until a document is processed again, search and answers can’t find it, and every PDF is embedded and summarized again at the model’s price.
          </p>
          <label className="admin-field">
            <span>
              Type <code>re-embed</code> to confirm
            </span>
            <input className="admin-input" value={confirm} onChange={(e) => setConfirm(e.target.value)} />
          </label>
          {error && <ErrorBanner message={error} />}
        </Dialog>
      )}
      {result && (
        <>
          {result.queued > 0 && <Progress label="Re-processing" processed={Math.min(done, result.queued)} total={result.queued} active={polling} done={!polling} />}
          {pollError && polling && <div className="admin-note">{pollError}</div>}
          <Chips items={[
            { label: "queued", value: `${result.queued} of ${result.total}` },
            { label: "skipped", value: result.skipped },
            { label: "errors", value: result.errors?.length ?? 0, tone: result.errors?.length ? "bad" : undefined },
          ]} />
          {result.errors && result.errors.length > 0 && (
            <Details summary={`${result.errors.length} errors`}>
              <ul style={{ paddingLeft: "1.1rem" }}>
                {result.errors.slice(0, 20).map((e, i) => <li key={i}>{e}</li>)}
                {result.errors.length > 20 && <li>… and {result.errors.length - 20} more</li>}
              </ul>
            </Details>
          )}
        </>
      )}
    </JobCard>
  );
}

// ── Page ──────────────────────────────────────────────────────

export default function AdminMaintenance() {
  return (
    <>
      <PageHeader
        title="Maintenance"
        description="Background jobs that refresh or repair data across every user’s library. Each runs on the server, so you can leave this page while it works."
      />

      <SectionTitle>Metadata &amp; citations</SectionTitle>
      <MetadataBackfill />
      <RefreshMetadataJob />

      <SectionTitle>Figures &amp; tables</SectionTitle>
      <BackfillFiguresJob />

      {/* The tracing endpoints come with a deployment's analytics pages. */}
      {hasAdminAnalytics() && (
        <>
          <SectionTitle>Observability</SectionTitle>
          <TracingCard />
        </>
      )}

      <SectionTitle>Danger zone</SectionTitle>
      <ReembedCard />
    </>
  );
}
