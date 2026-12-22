import { useId, useState } from "react";
import type { AnswerStats } from "../../types/conversation";
import { StepPapers, type OpenTarget } from "./ActivityTimeline";
import RichText from "../RichText";

/**
 * How a researched answer was put together, kept with it: each search and
 * action research took, what it found, and the papers it turned up, the
 * cited ones and those it read and set aside alike. While the answer is
 * written the rail shows the same steps live (ActivityTimeline); this is
 * what stays once it is done.
 *
 * Closed by default: one line under the answer says that it was researched
 * and how widely, and opens onto the steps.
 */

const REASON: Record<string, string> = {
  deepen: "The question needed more than one search.",
  beyond_library: "The question reached beyond your library.",
  thin_evidence: "The first search found too little to answer well.",
  no_evidence: "Your library had nothing that answered this.",
  requested: "You asked for this to be researched further.",
};

const STOP: Record<string, string> = {
  reader: "Stopped early: you asked for the answer.",
  timeout: "Stopped at the time research may take.",
  budget: "Stopped at the number of steps research may take.",
};

export default function ResearchTrail({ stats, onOpen }: { stats?: AnswerStats; onOpen: (t: OpenTarget) => void }) {
  const [open, setOpen] = useState(false);
  const bodyId = useId();
  const steps = stats?.research_steps ?? [];
  if (!stats?.research_trigger || steps.length === 0) return null;

  const papers = new Map<string, boolean>();
  for (const s of steps) for (const p of s.papers ?? []) papers.set(p.doc_id, !!p.external);
  const outside = [...papers.values()].filter(Boolean).length;
  const summary = [
    `${steps.length} step${steps.length === 1 ? "" : "s"}`,
    `${papers.size} paper${papers.size === 1 ? "" : "s"} found`,
    outside > 0 ? `${outside} outside your library` : "",
  ].filter(Boolean).join(" · ");
  const stopNote = stats.research_stop ? STOP[stats.research_stop] : undefined;

  return (
    <section className="research-trail" aria-label="How this answer was researched">
      <button
        type="button"
        className={`research-trail__toggle${open ? " research-trail__toggle--open" : ""}`}
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        aria-controls={bodyId}
      >
        <svg className="research-trail__chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <polyline points="9 18 15 12 9 6" />
        </svg>
        <span className="research-trail__title">Researched</span>
        <span className="research-trail__summary">{summary}</span>
      </button>
      {open && (
        <div id={bodyId} className="research-trail__body">
          {(REASON[stats.research_trigger] || stopNote) && (
            <p className="research-trail__reason">
              {[REASON[stats.research_trigger], stopNote].filter(Boolean).join(" ")}
            </p>
          )}
          <ol className="research-trail__steps">
            {steps.map((s) => (
              <li key={s.step} className={`research-trail__step research-trail__step--${s.status}`}>
                <p className="research-trail__label"><RichText text={s.label} mode="math" /></p>
                {s.result && <p className="research-trail__result">{s.result}</p>}
                {s.papers && s.papers.length > 0 && <StepPapers papers={s.papers} onOpen={onOpen} />}
              </li>
            ))}
          </ol>
        </div>
      )}
    </section>
  );
}

/** Offered under the latest answer of a library chat: researches its question
 *  again, more widely, as a follow-up. */
export function ResearchDeeperButton({ researched, onClick }: { researched: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      className="research-deeper"
      onClick={onClick}
      title="Search again more widely, follow citations and, if you allow it, look outside your library. Takes a minute or two."
    >
      <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <circle cx="11" cy="11" r="7" />
        <line x1="21" y1="21" x2="16.65" y2="16.65" />
        <line x1="11" y1="8" x2="11" y2="14" />
        <line x1="8" y1="11" x2="14" y2="11" />
      </svg>
      {researched ? "Research further" : "Research deeper"}
    </button>
  );
}
