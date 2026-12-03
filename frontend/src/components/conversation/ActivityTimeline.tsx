import { useEffect, useRef } from "react";
import type { AgentStep, PipelineStage, StageStatus, StepPaper, StreamPlan } from "../../hooks/useStreamingConversation";
import { displayTitle, formatPages, passagePreview } from "../../lib/sourceDisplay";
import { timelineNodes, type NodeState } from "../../lib/activityTimeline";

/**
 * The source rail while an answer is written: what the pipeline is doing,
 * as a timeline that grows as it goes. How the question was read, each
 * search with the papers it turned up (library and, when research looks
 * outside, OpenAlex), the shortlist the answer is written from, then the
 * writing itself. Every paper is clickable from the moment it appears.
 */

/** A paper of the final shortlist (the stream's "sources" event). */
export interface ShortlistPaper {
  doc_id: string;
  title: string;
  text?: string;
  page: number;
  pages: number[];
  passages: number;
  external?: boolean;
  url?: string;
}

export interface OpenTarget {
  docId: string;
  page: number;
  url?: string;
}

const STEP_PAPERS_SHOWN = 5;

function paperMeta(p: StepPaper): string {
  const who = [shortAuthors(p.authors), p.year].filter(Boolean).join(", ");
  if (p.external) return [who, "abstract · not in your library"].filter(Boolean).join(" · ");
  const where = p.page ? `p. ${p.page}` : "";
  const count = p.passages > 1 ? `${p.passages} passages` : "";
  return [who, where, count].filter(Boolean).join(" · ");
}

function shortAuthors(authors?: string): string {
  if (!authors) return "";
  const list = authors.split(/,|;| and /).map((a) => a.trim()).filter(Boolean);
  if (list.length === 0) return "";
  const last = (name: string) => name.split(/\s+/).pop() ?? name;
  return list.length > 2 ? `${last(list[0])} et al.` : list.map(last).join(" & ");
}

function NodeMark({ state }: { state: NodeState }) {
  return (
    <span className="timeline__mark" aria-hidden="true">
      <span className="timeline__node">
        {state === "done" && (
          <svg width="9" height="9" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3.5" strokeLinecap="round" strokeLinejoin="round">
            <polyline points="20 6 9 17 4 12" />
          </svg>
        )}
      </span>
      <span className="timeline__line" />
    </span>
  );
}

function StepPapers({ papers, onOpen }: { papers: StepPaper[]; onOpen: (t: OpenTarget) => void }) {
  const shown = papers.slice(0, STEP_PAPERS_SHOWN);
  return (
    <ul className="timeline__papers">
      {shown.map((p, i) => {
        const title = displayTitle(p.title);
        return (
          <li key={p.doc_id}>
            <button
              type="button"
              className={`timeline__paper${p.external ? " timeline__paper--external" : ""}`}
              style={{ animationDelay: `${Math.min(i, 5) * 40}ms` }}
              onClick={() => onOpen({ docId: p.doc_id, page: p.page ?? 1, url: p.url })}
              aria-label={p.external ? `Open the page of ${title} (not in your library)` : `Open ${title}${p.page ? ` at page ${p.page}` : ""}`}
            >
              <span className="timeline__paper-title">{title}</span>
              <span className="timeline__paper-meta">
                {!p.new && <span className="timeline__paper-again">seen above · </span>}
                {paperMeta(p)}
              </span>
            </button>
          </li>
        );
      })}
      {papers.length > shown.length && (
        <li className="timeline__papers-more">and {papers.length - shown.length} more</li>
      )}
    </ul>
  );
}

function Shortlist({ papers, onOpen }: { papers: ShortlistPaper[]; onOpen: (t: OpenTarget) => void }) {
  const passages = papers.reduce((n, p) => n + p.passages, 0);
  const max = papers.reduce((n, p) => Math.max(n, p.passages), 1);
  return (
    <>
      <p className="timeline__detail">
        {passages} passage{passages === 1 ? "" : "s"} from {papers.length} paper{papers.length === 1 ? "" : "s"}. Open one to read along.
      </p>
      <ul className="rail-found__list">
        {papers.map((p, i) => (
          <li key={p.doc_id}>
            <button
              type="button"
              className="rail-found__item"
              style={{ animationDelay: `${Math.min(i, 6) * 50}ms` }}
              onClick={() => onOpen({ docId: p.doc_id, page: p.page, url: p.url })}
              aria-label={p.external ? `Open the page of ${p.title} (not in your library)` : `Open ${p.title} at page ${p.page}`}
            >
              <span className="rail-found__icon" aria-hidden="true">
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round">
                  <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
                  <polyline points="14 2 14 8 20 8" />
                </svg>
              </span>
              <span className="rail-found__body">
                <span className="rail-found__name">{p.title}</span>
                {p.text && <span className="rail-found__snippet">{passagePreview(p.text)}</span>}
                <span className="rail-found__meta">
                  <span className="rail-found__strength" aria-hidden="true">
                    <span style={{ width: `${Math.round((p.passages / max) * 100)}%` }} />
                  </span>
                  {p.external
                    ? "Abstract · not in your library"
                    : <>{p.passages} passage{p.passages === 1 ? "" : "s"} · {formatPages(p.pages)}</>}
                </span>
              </span>
              <span className="rail-found__open" aria-hidden="true">
                Open
                <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><polyline points="9 18 15 12 9 6" /></svg>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </>
  );
}

export function ActivityTimeline({
  plan,
  stages,
  agentSteps,
  researchReason,
  shortlist,
  critiqueIteration,
  onOpen,
}: {
  plan: StreamPlan | null;
  stages: Record<PipelineStage, StageStatus>;
  agentSteps: AgentStep[];
  researchReason: string | null;
  shortlist: ShortlistPaper[];
  critiqueIteration?: number | null;
  onOpen: (target: OpenTarget) => void;
}) {
  const nodes = timelineNodes({ plan, stages, agentSteps, researchReason, shortlistCount: shortlist.length, critiqueIteration });

  // Keep the newest entry in view while the reader has not scrolled up.
  const scroller = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const signature = nodes.map((n) => `${n.id}:${n.state}:${n.step?.papers?.length ?? 0}`).join("|");
  useEffect(() => {
    const el = scroller.current;
    if (el && pinned.current) el.scrollTop = el.scrollHeight;
  }, [signature]);

  const papersFound = new Set(agentSteps.flatMap((s) => (s.papers ?? []).map((p) => p.doc_id))).size;

  return (
    <div
      className="rail-found timeline"
      ref={scroller}
      onScroll={(e) => {
        const el = e.currentTarget;
        pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48;
      }}
    >
      <div className="rail-found__head">
        <p className="rail-found__title">How this answer is coming together</p>
        {papersFound > 0 && (
          <span className="rail-found__count">
            {papersFound} paper{papersFound === 1 ? "" : "s"} found
          </span>
        )}
      </div>
      <ol className="timeline__list" aria-label="Progress">
        {nodes.map((n) => (
          <li key={n.id} className={`timeline__item timeline__item--${n.state} timeline__item--${n.kind}`}>
            <NodeMark state={n.state} />
            <div className="timeline__body">
              <p className="timeline__title">{n.title}</p>
              {n.kind === "shortlist" ? (
                <Shortlist papers={shortlist} onOpen={onOpen} />
              ) : (
                <>
                  {n.detail && <p className="timeline__detail">{n.detail}</p>}
                  {n.queries && (
                    <ul className="timeline__queries" aria-label="Searches">
                      {n.queries.map((q) => <li key={q}>{q}</li>)}
                    </ul>
                  )}
                  {n.step?.papers && n.step.papers.length > 0 && !n.collapsed && (
                    <StepPapers papers={n.step.papers} onOpen={onOpen} />
                  )}
                </>
              )}
            </div>
          </li>
        ))}
      </ol>
    </div>
  );
}
