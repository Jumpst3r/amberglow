import { forwardRef, useState } from "react";
import FollowUpStatus from "./FollowUpStatus";
import RichText from "../RichText";

import { renderCitedAnswer, renderMarkdownAnswer } from "./AnswerRenderer";
import ReferenceList from "./ReferenceList";
import CopyAnswerButton from "./CopyAnswerButton";
import FeedbackForm from "../FeedbackForm";
import NerdStats from "./NerdStats";
import StoppedPanel from "./StoppedPanel";
import ResearchTrail, { ResearchDeeperButton } from "./ResearchTrail";
import SuggestionPills from "./SuggestionPills";
import AboutCard from "./AboutCard";
import { replySuggestions } from "../../lib/replySuggestions";
import type { OpenTarget } from "./ActivityTimeline";
import { PipelineWarning } from "./ConversationHelpers";
import {
  citationPage,
  stripCiteMarkers,
  detectAnswerFormat,
  parseMarkdownAnswer,
  parseCitedAnswer,
  parseCitationsFromMarkdown,
  parseCitationsFromCitedAnswer,
  buildMarkdownExport,
} from "../../utils/citationHelpers";
import type { AskAbout, ConversationData, Source, ActivePdf, CitationItem } from "../../types/conversation";
import type { AgentStep, PipelineStage, StageStatus } from "../../hooks/useStreamingConversation";
import { usePreloadCitedPdfs } from "../../hooks/usePreloadCitedPdfs";
import type { AnswerFade } from "../../hooks/useSmoothAnswer";
import { polishQuery } from "../../utils/polishQuery";

/** A follow-up whose answer is still being written: the stream's state and
 *  what the reader can do meanwhile. */
export interface LiveFollowUp {
  /** The answer so far, as the reader sees it (smoothed). */
  markdown: string;
  /** A replacement fading in the streamed text (useSmoothAnswer). */
  fade?: AnswerFade | null;
  sources: Source[];
  displayNumberMap: Map<string, number>;
  /** Text is arriving. */
  streaming: boolean;
  /** Nothing of the answer yet: the status line stands in for it. */
  showStatus: boolean;
  error: { error?: string; message?: string } | null;
  stages: Record<PipelineStage, StageStatus>;
  agentSteps?: AgentStep[];
  startedAt?: number | null;
  critiqueIteration?: number | null;
  selfCritique?: boolean;
  /** The rail beside the answer lists the research steps (desktop). */
  trailInRail?: boolean;
  /** The reader pressed Stop. What had arrived of the answer stays. */
  stopped?: boolean;
  /** Ends research and answers from what it found. */
  onAnswerNow?: () => void;
  answerNowSent?: boolean;
  /** Absent when another try cannot help (out of AI credits). */
  onRetry?: () => void;
  /** Ask the question again, as asked or as edited, after Stop. */
  onAskAgain?: () => void;
  onSubmitEdit?: (query: string) => void;
}

interface FollowUpTurnProps {
  query: string;
  /** What the question is about, while it is answered; the saved answer
   *  says so itself. */
  about?: AskAbout | null;
  /** The saved answer, once it has landed. */
  followUp?: ConversationData | null;
  /** The stream, while the answer is written (ignored once followUp is set). */
  live?: LiveFollowUp | null;
  activePdf: ActivePdf | null;
  onCiteClick: (docId: string, page: number, highlightText: string) => void;
  /** The stream's warning about this answer (e.g. thin evidence), if any. */
  warning?: string | null;
  /** Opens a paper from the answer's research trail. */
  onOpenStepPaper: (target: OpenTarget) => void;
  /** Offered on the latest answer: research its question further. */
  onResearchDeeper?: () => void;
  /** Offered on the latest reply: ask one of its suggested questions as the
   *  next follow-up. Without it no suggestions are shown. */
  onAskSuggestion?: (question: string) => void;
  /** The turn just asked on this page: it holds a screen's room below its
   *  question, so the question can be brought to the top of the column when
   *  it is sent and the answer is written into space already there. */
  latest?: boolean;
}

// A follow-up has no "In short" box: it continues an answer the reader has
// just read, so a summary of its own only repeats the opening sentence. The
// model still writes one (the next turn's context carries it); the page and
// the export leave it out.

/**
 * One follow-up turn: its question and its answer, from the moment it is
 * sent until long after. The same element serves the answer being written
 * and the saved one that replaces it, so the turn is updated in place when
 * the answer lands: the text the reader is on stays where it is and nothing
 * above it moves.
 */
export const FollowUpTurn = forwardRef<HTMLElement, FollowUpTurnProps>(function FollowUpTurn({
  query,
  about,
  followUp,
  live,
  activePdf,
  onCiteClick,
  warning,
  onOpenStepPaper,
  onResearchDeeper,
  onAskSuggestion,
  latest,
}, ref) {
  const [warningDismissed, setWarningDismissed] = useState(false);
  const [editing, setEditing] = useState(false);
  const saved = followUp ?? null;
  const askedAbout = (saved ? saved.about : about) ?? null;
  const stream = saved ? null : live ?? null;

  const fmt = saved?.structured_answer ? detectAnswerFormat(saved.structured_answer) : null;
  const citedAns = saved?.structured_answer ? parseCitedAnswer(saved.structured_answer) : null;
  const md = saved?.structured_answer ? parseMarkdownAnswer(saved.structured_answer) : null;
  const savedSources: Source[] = saved?.sources ?? [];
  const { displayNumberMap: savedDnm, citedItems: cited } = fmt === "cited" && citedAns
    ? parseCitationsFromCitedAnswer(citedAns)
    : fmt === "markdown" && md
    ? parseCitationsFromMarkdown(md.markdown)
    : { displayNumberMap: new Map<string, number>(), citedItems: [] as CitationItem[] };
  usePreloadCitedPdfs(cited, savedSources);

  const sources = stream ? stream.sources : savedSources;
  const citeClick = (idx: number, quote?: string, page?: number) => {
    const src = sources[idx];
    if (src) onCiteClick(src.doc_id, citationPage(src, page), quote ?? "");
  };
  const copyText = () => (saved ? buildMarkdownExport(saved, fmt, md, cited, [], citedAns) : "");

  const hasContent = !!stream && stream.markdown.length > 0;
  const error = stream?.error ?? null;
  // Said to screen readers when an answer asked for here has landed; the
  // wait before it has its own line (FollowUpStatus).
  const progress = saved && latest ? "Answer ready." : "";

  let body: React.ReactNode = null;
  if (saved) {
    body = fmt === "cited" && citedAns
      ? renderCitedAnswer({ ...citedAns, tldr: "" }, savedSources, savedDnm, citeClick, undefined, activePdf)
      : fmt === "markdown" && md
      ? renderMarkdownAnswer(md.markdown, "", savedSources, savedDnm, citeClick, false, activePdf)
      : saved.answer
      ? <RichText text={saved.answer} />
      : null;
  } else if (stream) {
    if (stream.showStatus) {
      body = (
        <FollowUpStatus
          stages={stream.stages}
          agentSteps={stream.agentSteps}
          startedAt={stream.startedAt}
          critiqueIteration={stream.critiqueIteration}
          selfCritique={stream.selfCritique}
          trailInRail={stream.trailInRail}
          onAnswerNow={stream.onAnswerNow}
          answerNowSent={stream.answerNowSent}
        />
      );
    } else if (hasContent) {
      body = renderMarkdownAnswer(
        stripCiteMarkers(stream.markdown),
        "",
        stream.sources,
        stream.displayNumberMap,
        citeClick,
        stream.streaming,
        activePdf,
        stream.streaming ? stream.fade : null,
      );
    }
  }

  return (
    <section
      className={`followup-section${latest ? " followup-section--latest" : ""}`}
      ref={ref}
      aria-busy={stream && !error && !stream.stopped ? true : undefined}
    >
      <div className="conversation-query conversation-query--followup" data-question={polishQuery(query)}>
        <span className="sr-only">Follow-up</span>
        {askedAbout && <AboutCard about={askedAbout} />}
        <p>{polishQuery(query)}</p>
      </div>
      <span className="sr-only" role="status" aria-live="polite">{progress}</span>
      {warning && !warningDismissed && (
        <PipelineWarning message={warning} onDismiss={() => setWarningDismissed(true)} />
      )}
      {/* A failure before any of the answer arrived has nothing to show
          but the error; one partway leaves what arrived readable above it. */}
      {(!error || hasContent) && (
        <div className="conversation-answer">
          <div className="answer-text" data-conversation={saved?.id || undefined}>{body}</div>
          {stream?.stopped && (
            <StoppedPanel
              query={query}
              partial={hasContent}
              editing={editing}
              onEdit={() => setEditing(true)}
              onCancelEdit={() => setEditing(false)}
              onAskAgain={() => { setEditing(false); stream.onAskAgain?.(); }}
              onSubmitEdit={(q) => { setEditing(false); stream.onSubmitEdit?.(q); }}
            />
          )}
          {saved && (
            <>
              <ReferenceList
                citedItems={cited}
                sources={savedSources}
                activePdf={activePdf}
                onOpenPdf={onCiteClick}
              />
              <ResearchTrail stats={saved.stats} onOpen={onOpenStepPaper} />
              <div className="answer-footer">
                {onResearchDeeper && (saved.stats?.pipeline === undefined || saved.stats.pipeline === "multi_doc") && (
                  <ResearchDeeperButton researched={!!saved.stats?.research_trigger} onClick={onResearchDeeper} />
                )}
                {saved.id && <FeedbackForm conversationId={saved.id} />}
                <CopyAnswerButton getText={copyText} label="Copy this answer" iconOnly />
                <NerdStats
                  stats={saved.stats}
                  sources={savedSources}
                  citedItems={cited}
                  durationMs={saved.duration_ms}
                  traceId={saved.trace_id}
                />
              </div>
              {onAskSuggestion && <SuggestionPills suggestions={replySuggestions(saved)} onSelect={onAskSuggestion} />}
            </>
          )}
        </div>
      )}
      {error && <FollowUpError message={error.message} onRetry={stream?.onRetry} />}
    </section>
  );
});

/** A saved follow-up (a reloaded thread). */
export function CompletedFollowUp({ followUp, ...rest }: Omit<FollowUpTurnProps, "query" | "live"> & { followUp: ConversationData }) {
  return <FollowUpTurn query={followUp.query} followUp={followUp} {...rest} />;
}

/** A follow-up that failed: one line in the turn, with another try. The
 *  conversation above it is untouched. */
function FollowUpError({ message, onRetry }: { message?: string; onRetry?: () => void }) {
  return (
    <div className="fu-error" role="alert">
      <svg className="fu-error__icon" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <circle cx="12" cy="12" r="10" />
        <line x1="12" y1="8" x2="12" y2="12" /><line x1="12" y1="16" x2="12.01" y2="16" />
      </svg>
      <span className="fu-error__msg">
        <span className="sr-only">This follow-up failed. </span>
        {message || "This follow-up could not be answered."}
      </span>
      {onRetry && (
        <button type="button" className="fu-error__retry" onClick={onRetry}>Try again</button>
      )}
    </div>
  );
}
