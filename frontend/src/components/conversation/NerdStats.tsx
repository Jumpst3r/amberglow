import { useId, useMemo, useState } from "react";
import type { AnswerStats, CitationItem, Source } from "../../types/conversation";

interface NerdStatsProps {
  stats?: AnswerStats;
  sources: Source[];
  citedItems: CitationItem[];
  /** Server-measured wall time; the fallback for answers saved without stats. */
  durationMs?: number;
  traceId?: string;
}

const OPEN_KEY = "nerd-stats-open";

// Stage order as the pipeline runs them, with the label each row shows.
const STAGES: [string, string][] = [
  ["warming", "warm"],
  ["contextualize", "ctx"],
  ["rewrite", "rewrite"],
  ["search", "search"],
  ["research", "research"],
  ["rerank", "rerank"],
  ["read", "read"],
  ["generating", "gen"],
  ["critique", "critique"],
];

const PIPELINE_LABEL: Record<string, string> = {
  multi_doc: "multi-paper",
  single_doc: "single-paper",
  full_context: "full text",
};

// Passages listed before "+N more".
const PASSAGE_PREVIEW = 5;

function secs(ms: number): string {
  return ms < 1000 ? `${ms}ms` : `${(ms / 1000).toFixed(1)}s`;
}

function compact(n: number): string {
  return n >= 10_000 ? `${Math.round(n / 1000)}k` : n >= 1000 ? `${(n / 1000).toFixed(1)}k` : String(n);
}

function readOpen(): boolean {
  try { return localStorage.getItem(OPEN_KEY) === "1"; } catch { return false; }
}

function writeOpen(open: boolean): void {
  try { localStorage.setItem(OPEN_KEY, open ? "1" : "0"); } catch { /* storage unavailable */ }
}

/**
 * "Stats for nerds": a quiet toggle at the end of an answer that opens a
 * dense, monospaced readout of how it was made: the retrieval funnel,
 * citation verification, token usage, stage timings, the search queries,
 * and the top passages by rerank score (the rest behind "+N more"). Closed
 * by default; once opened it stays open for later answers (per browser).
 *
 * Answers saved without stats still get the part that can be worked out from
 * the sources and citations alone.
 */
export default function NerdStats({ stats, sources, citedItems, durationMs, traceId }: NerdStatsProps) {
  const [open, setOpen] = useState(readOpen);
  const [allPassages, setAllPassages] = useState(false);
  const [copied, setCopied] = useState(false);
  const panelId = useId();

  const cited = useMemo(() => new Set(citedItems.map((c) => c.sourceIndex - 1)), [citedItems]);
  const scores = useMemo(() => sources.map((s) => s.score).filter((x) => Number.isFinite(x)), [sources]);
  const maxScore = scores.length ? Math.max(...scores) : 0;
  const papers = useMemo(() => new Set(sources.map((s) => s.doc_id)).size, [sources]);

  if (sources.length === 0 && !stats) return null;

  const toggle = () => {
    setOpen((v) => {
      writeOpen(!v);
      return !v;
    });
  };

  const timings = stats?.timings ?? {};
  const total = timings.total ?? durationMs ?? 0;
  const stageTimes = STAGES.filter(([k]) => (timings[k] ?? 0) > 0);

  const fullContext = stats?.pipeline === "full_context";
  const funnel: [number | undefined, string, string][] = fullContext
    ? [[stats.papers_read, "read", "papers read whole"], [stats.in_context, "chunks", "chunks in context"]]
    : [
      [stats?.candidates, "", "unique candidates after fusion"],
      [stats?.reranked, "", "scored by the reranker"],
      [stats?.above_threshold, "", "above the relevance threshold"],
      [stats?.in_context ?? sources.length, "used", "passages in the answer prompt"],
    ];
  const funnelSteps = funnel.filter(([n]) => typeof n === "number" && n > 0) as [number, string, string][];

  const shown = allPassages ? sources : sources.slice(0, PASSAGE_PREVIEW);
  const hidden = sources.length - shown.length;

  const copyTrace = () => {
    if (!traceId) return;
    navigator.clipboard?.writeText(traceId).then(() => {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1200);
    }).catch(() => {});
  };

  return (
    <div className={`nerd-stats${open ? " nerd-stats--open" : ""}`}>
      <button
        type="button"
        className="nerd-stats__toggle"
        onClick={toggle}
        aria-expanded={open}
        aria-controls={panelId}
        title={open ? "Hide retrieval and timing details" : "Show retrieval and timing details"}
      >
        <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <line x1="6" y1="20" x2="6" y2="13" /><line x1="12" y1="20" x2="12" y2="4" /><line x1="18" y1="20" x2="18" y2="9" />
        </svg>
        Stats for nerds
      </button>

      {open && (
        <div className="nerd-stats__panel" id={panelId}>
          <dl className="nerd-stats__grid">
            {(funnelSteps.length > 0 || sources.length > 0) && (
              <>
                <dt>retrieval</dt>
                <dd>
                  {funnelSteps.map(([n, unit, hint], i) => (
                    <span key={hint} className="nerd-stats__nowrap" title={hint}>
                      {i > 0 && <span className="nerd-stats__sep" aria-hidden="true">→</span>}
                      <b>{n}</b>{unit && ` ${unit}`}
                    </span>
                  ))}
                  {!!stats?.critique_added && <span className="nerd-stats__nowrap" title="added by self-critique"> +{stats.critique_added}</span>}
                  {stats?.research_trigger && (
                    <span className="nerd-stats__nowrap" title={`researched (${stats.research_trigger.replace("_", " ")}): actions after the first search${stats.research_stop ? `; stopped: ${stats.research_stop}` : ""}`}>
                      <span className="nerd-stats__sep" aria-hidden="true">·</span>
                      <b>{stats.research_actions ?? 0}</b> research step{stats.research_actions === 1 ? "" : "s"}
                      {!!stats.external_papers && <>, <b>{stats.external_papers}</b> from outside</>}
                    </span>
                  )}
                  {sources.length > 0 && (
                    <span className="nerd-stats__nowrap">
                      <span className="nerd-stats__sep" aria-hidden="true">·</span>
                      {papers} {papers === 1 ? "paper" : "papers"}
                      <span className="nerd-stats__sep" aria-hidden="true">·</span>
                      <b>{cited.size}</b> cited ({Math.round((cited.size / sources.length) * 100)}%)
                    </span>
                  )}
                  {stats?.rerank_degraded && <span className="nerd-stats__warn"> · rerank down</span>}
                </dd>
              </>
            )}

            {(stats && typeof stats.citations_kept === "number") && (
              <>
                <dt>citations</dt>
                <dd>
                  <span className="nerd-stats__nowrap"><b>{stats.citations_kept}</b> ok</span>
                  {!!stats.citations_recovered && (
                    <span className="nerd-stats__nowrap" title="matched after normalizing typography">
                      <span className="nerd-stats__sep" aria-hidden="true">·</span>{stats.citations_recovered} normalized
                    </span>
                  )}
                  <span className="nerd-stats__nowrap">
                    <span className="nerd-stats__sep" aria-hidden="true">·</span>{stats.citations_dropped ?? 0} dropped
                  </span>
                </dd>
              </>
            )}

            {!!(stats && (stats.cite_markers_remapped || stats.cite_markers_invalid || stats.parts_dropped || stats.sections_dropped || stats.grounding_repair)) && (
              <>
                <dt>grounding</dt>
                <dd>
                  {!!stats.cite_markers_remapped && (
                    <span className="nerd-stats__nowrap" title="markers written as source numbers, rewritten to the part's references">
                      {stats.cite_markers_remapped} markers remapped<span className="nerd-stats__sep" aria-hidden="true">·</span>
                    </span>
                  )}
                  {!!stats.cite_markers_invalid && (
                    <span className="nerd-stats__nowrap" title="markers that pointed at no reference and were removed">
                      {stats.cite_markers_invalid} markers invalid<span className="nerd-stats__sep" aria-hidden="true">·</span>
                    </span>
                  )}
                  <span className="nerd-stats__nowrap" title="answer parts and sections removed for carrying no verified citation">
                    {stats.parts_dropped ?? 0} parts · {stats.sections_dropped ?? 0} sections dropped
                  </span>
                  {stats.grounding_repair && (
                    <span className="nerd-stats__nowrap" title="the model was asked once to fix its citations">
                      <span className="nerd-stats__sep" aria-hidden="true">·</span>repair {stats.grounding_repair}
                    </span>
                  )}
                </dd>
              </>
            )}

            {stats?.usage && (
              <>
                <dt>tokens</dt>
                <dd title="every model call: embedding, rerank, LLM">
                  <b>{compact(stats.usage.input_tokens)}</b> in
                  <span className="nerd-stats__sep" aria-hidden="true">·</span><b>{compact(stats.usage.output_tokens)}</b> out
                  <span className="nerd-stats__sep" aria-hidden="true">·</span>{stats.usage.calls} calls
                </dd>
              </>
            )}

            {total > 0 && (
              <>
                <dt>time</dt>
                <dd>
                  <b>{secs(total)}</b>
                  {timings.first_text ? <span className="nerd-stats__nowrap" title="time to first answer text"> (first {secs(timings.first_text)})</span> : null}
                  {stageTimes.map(([k, label]) => (
                    <span key={k} className="nerd-stats__nowrap">
                      <span className="nerd-stats__sep" aria-hidden="true">·</span>
                      <span className="nerd-stats__dim">{label}</span> {secs(timings[k])}
                    </span>
                  ))}
                </dd>
              </>
            )}

            {stats?.query_variants && stats.query_variants.length > 0 && (
              <>
                <dt>queries</dt>
                <dd className="nerd-stats__dim">
                  {stats.query_variants.map((q, i) => (
                    <span key={i}>
                      {i > 0 && <span className="nerd-stats__sep" aria-hidden="true">|</span>}
                      {q}
                    </span>
                  ))}
                </dd>
              </>
            )}
          </dl>

          {sources.length > 0 && (
            <ol className="nerd-stats__passages" aria-label={fullContext ? "Passages" : "Passages by rerank score"}>
              {shown.map((s, i) => {
                const isCited = cited.has(i);
                const title = s.description || s.file_name;
                return (
                  <li key={`${s.doc_id}:${s.page}:${i}`} className={isCited ? "is-cited" : undefined} title={`${title}, ${s.external ? "abstract (outside the library)" : `p. ${s.page}`} · score ${s.score}`}>
                    <span className="nerd-stats__rank">{i + 1}</span>
                    <span className="nerd-stats__track">
                      <span className="nerd-stats__fill" style={{ width: `${maxScore > 0 ? Math.max(2, (s.score / maxScore) * 100) : 0}%` }} />
                    </span>
                    <span className="nerd-stats__score">{s.score.toFixed(2)}</span>
                    <span className="nerd-stats__src">{title} <span className="nerd-stats__dim">p.{s.page}</span></span>
                    <span className="nerd-stats__cite">{isCited ? "✓" : ""}<span className="sr-only">{isCited ? "cited" : "not cited"}</span></span>
                  </li>
                );
              })}
            </ol>
          )}

          <div className="nerd-stats__foot">
            {hidden > 0 || allPassages ? (
              <button type="button" className="nerd-stats__link" onClick={() => setAllPassages((v) => !v)}>
                {allPassages ? "fewer" : `+${hidden} more`}
              </button>
            ) : <span />}
            <span className="nerd-stats__dim">
              {stats?.pipeline && (PIPELINE_LABEL[stats.pipeline] ?? stats.pipeline)}
              {stats?.pipeline && traceId && <span className="nerd-stats__sep" aria-hidden="true">·</span>}
              {traceId && (
                <button type="button" className="nerd-stats__link" onClick={copyTrace} title={`Copy trace id ${traceId}`}>
                  {copied ? "copied" : `trace ${traceId.slice(-8)}`}
                </button>
              )}
            </span>
          </div>
        </div>
      )}
    </div>
  );
}
