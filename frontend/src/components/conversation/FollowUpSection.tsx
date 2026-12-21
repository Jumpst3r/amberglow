import { forwardRef, useState } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import { rehypeKatexLazy, useKatexReady } from "../../lib/lazyKatex";

import { renderCitedAnswer, renderMarkdownAnswer } from "./AnswerRenderer";
import AnswerLink, { MODEL_MARKDOWN_DISALLOWED } from "./AnswerLink";
import ReferenceList from "./ReferenceList";
import CopyAnswerButton from "./CopyAnswerButton";
import FeedbackForm from "../FeedbackForm";
import NerdStats from "./NerdStats";
import StoppedPanel from "./StoppedPanel";
import ResearchTrail, { ResearchDeeperButton } from "./ResearchTrail";
import type { OpenTarget } from "./ActivityTimeline";
import { PipelineWarning } from "./ConversationHelpers";
import {
  preprocessMath,
  stripCiteMarkers,
  detectAnswerFormat,
  parseMarkdownAnswer,
  parseCitedAnswer,
  parseCitationsFromMarkdown,
  parseCitationsFromCitedAnswer,
  buildMarkdownExport,
} from "../../utils/citationHelpers";
import type { ConversationData, Source, ActivePdf, CitationItem } from "../../types/conversation";
import type { AgentStep, PipelineStage, StageStatus } from "../../hooks/useStreamingConversation";
import { usePreloadCitedPdfs } from "../../hooks/usePreloadCitedPdfs";
import type { AnswerFade } from "../../hooks/useSmoothAnswer";
import { polishQuery } from "../../utils/polishQuery";

interface CompletedFollowUpProps {
  followUp: ConversationData;
  activePdf: ActivePdf | null;
  onCiteClick: (docId: string, page: number, highlightText: string) => void;
  /** The stream's warning about this answer (e.g. thin evidence), if any. */
  warning?: string | null;
  /** Opens a paper from the answer's research trail. */
  onOpenStepPaper: (target: OpenTarget) => void;
  /** Offered on the latest answer: research its question further. */
  onResearchDeeper?: () => void;
}

// A follow-up has no "In short" box: it continues an answer the reader has
// just read, so a summary of its own only repeats the opening sentence. The
// model still writes one (the next turn's context carries it); the page and
// the export leave it out.

export function CompletedFollowUp({ followUp: fu, activePdf, onCiteClick, warning, onOpenStepPaper, onResearchDeeper }: CompletedFollowUpProps) {
  // Re-render with KaTeX once an answer with math has loaded it (lib/lazyKatex).
  useKatexReady();
  const [warningDismissed, setWarningDismissed] = useState(false);
  const fuFmt = fu.structured_answer ? detectAnswerFormat(fu.structured_answer) : null;
  const fuCitedAns = fu.structured_answer ? parseCitedAnswer(fu.structured_answer) : null;
  const fuMd = fu.structured_answer ? parseMarkdownAnswer(fu.structured_answer) : null;
  const fuSrcs: Source[] = fu.sources ?? [];
  const { displayNumberMap: fuDnm, citedItems: fuCited } = fuFmt === "cited" && fuCitedAns
    ? parseCitationsFromCitedAnswer(fuCitedAns)
    : fuFmt === "markdown" && fuMd
    ? parseCitationsFromMarkdown(fuMd.markdown)
    : { displayNumberMap: new Map<string, number>(), citedItems: [] as CitationItem[] };
  usePreloadCitedPdfs(fuCited, fuSrcs);
  const fuCiteClick = (idx: number, quote?: string) => {
    const src = fuSrcs[idx];
    if (src) onCiteClick(src.doc_id, src.page, quote ?? "");
  };

  const copyText = () => buildMarkdownExport(fu, fuFmt, fuMd, fuCited, [], fuCitedAns);

  return (
    <div className="followup-section">
      <div className="conversation-query conversation-query--followup" data-question={polishQuery(fu.query)}>
        <span className="sr-only">Follow-up</span>
        <p>{polishQuery(fu.query)}</p>
      </div>
      {warning && !warningDismissed && (
        <PipelineWarning message={warning} onDismiss={() => setWarningDismissed(true)} />
      )}
      <div className="conversation-answer">
        <div className="answer-text">
          {fuFmt === "cited" && fuCitedAns
            ? renderCitedAnswer({ ...fuCitedAns, tldr: "" }, fuSrcs, fuDnm, fuCiteClick, undefined, activePdf)
            : fuFmt === "markdown" && fuMd
            ? renderMarkdownAnswer(fuMd.markdown, "", fuSrcs, fuDnm, fuCiteClick, false, activePdf)
            : fu.answer
            ? <ReactMarkdown remarkPlugins={[remarkGfm, remarkMath]} rehypePlugins={[rehypeKatexLazy]} disallowedElements={MODEL_MARKDOWN_DISALLOWED} components={{ a: AnswerLink }}>{preprocessMath(fu.answer)}</ReactMarkdown>
            : null}
        </div>
        <ReferenceList
          citedItems={fuCited}
          sources={fuSrcs}
          activePdf={activePdf}
          onOpenPdf={onCiteClick}
        />
        <ResearchTrail stats={fu.stats} onOpen={onOpenStepPaper} />
        <div className="answer-footer">
          {onResearchDeeper && (fu.stats?.pipeline === undefined || fu.stats.pipeline === "multi_doc") && (
            <ResearchDeeperButton researched={!!fu.stats?.research_trigger} onClick={onResearchDeeper} />
          )}
          {fu.id && <FeedbackForm conversationId={fu.id} />}
          <CopyAnswerButton getText={copyText} label="Copy this answer" iconOnly />
          <NerdStats
            stats={fu.stats}
            sources={fuSrcs}
            citedItems={fuCited}
            durationMs={fu.duration_ms}
            traceId={fu.trace_id}
          />
        </div>
      </div>
    </div>
  );
}

interface ActiveFollowUpProps {
  query: string;
  markdownChunks: string;
  /** A replacement fading in the streamed text (useSmoothAnswer). */
  fade?: AnswerFade | null;
  markdownText: string;
  sources: Source[];
  displayNumberMap: Map<string, number>;
  streaming: boolean;
  showOverlay: boolean;
  error: { message?: string } | null;
  warning?: string | null;
  activePdf: ActivePdf | null;
  stages: Record<PipelineStage, StageStatus>;
  onCiteClick: (zeroBasedIndex: number, verbatimQuote?: string) => void;
  LivePipelineStatus: React.ComponentType<{
    stages: Record<PipelineStage, StageStatus>;
    onStop?: () => void;
    sources?: Source[] | null;
    startedAt?: number | null;
    critiqueIteration?: number | null;
    selfCritique?: boolean;
    draft?: string | null;
    foundInRail?: boolean;
    agentSteps?: AgentStep[];
    onAnswerNow?: () => void;
    answerNowSent?: boolean;
  }>;
  startedAt?: number | null;
  critiqueIteration?: number | null;
  selfCritique?: boolean;
  draft?: string | null;
  agentSteps?: AgentStep[];
  /** The rail beside the answer shows the progress timeline (desktop). */
  foundInRail?: boolean;
  /** The reader pressed Stop before any of the answer arrived. */
  stopped?: boolean;
  onStop?: () => void;
  /** Ends research and answers from what it found. */
  onAnswerNow?: () => void;
  answerNowSent?: boolean;
  onRetry?: () => void;
  /** Ask the question again, as asked or as edited, after Stop. */
  onAskAgain?: () => void;
  onSubmitEdit?: (query: string) => void;
}

export const ActiveFollowUp = forwardRef<HTMLDivElement, ActiveFollowUpProps>(function ActiveFollowUp({
  query,
  markdownChunks,
  fade,
  markdownText,
  sources,
  displayNumberMap,
  streaming,
  showOverlay,
  error,
  warning,
  activePdf,
  stages,
  onCiteClick,
  LivePipelineStatus,
  startedAt,
  critiqueIteration,
  selfCritique,
  draft,
  agentSteps,
  foundInRail,
  stopped,
  onStop,
  onAnswerNow,
  answerNowSent,
  onRetry,
  onAskAgain,
  onSubmitEdit,
}, ref) {
  // Re-render with KaTeX once an answer with math has loaded it (lib/lazyKatex).
  useKatexReady();
  const [editing, setEditing] = useState(false);
  const [warningDismissed, setWarningDismissed] = useState(false);
  const hasContent = markdownChunks.length > 0;
  return (
    <div className="followup-section" ref={ref}>
      <div className="conversation-query conversation-query--followup" data-question={polishQuery(query)}>
        <span className="sr-only">Follow-up</span>
        <p>{polishQuery(query)}</p>
      </div>
      {warning && !warningDismissed && (
        <PipelineWarning message={warning} onDismiss={() => setWarningDismissed(true)} />
      )}
      {/* A failure before any of the answer arrived has nothing to show
          but the error; one partway leaves what arrived readable above it. */}
      {(!error || hasContent) && (
        <div className="conversation-answer">
          <div className="answer-text">
            {stopped && !hasContent ? (
              <StoppedPanel
                query={query}
                editing={editing}
                onEdit={() => setEditing(true)}
                onCancelEdit={() => setEditing(false)}
                onAskAgain={() => { setEditing(false); onAskAgain?.(); }}
                onSubmitEdit={(q) => { setEditing(false); onSubmitEdit?.(q); }}
              />
            ) : showOverlay ? (
              <LivePipelineStatus
                stages={stages}
                onStop={onStop}
                onAnswerNow={onAnswerNow}
                answerNowSent={answerNowSent}
                sources={sources.length > 0 ? sources : null}
                startedAt={startedAt}
                critiqueIteration={critiqueIteration}
                selfCritique={selfCritique}
                draft={draft}
                foundInRail={foundInRail}
                agentSteps={agentSteps}
              />
            ) : hasContent ? (
              renderMarkdownAnswer(
                stripCiteMarkers(markdownText || markdownChunks),
                "",
                sources,
                displayNumberMap,
                onCiteClick,
                streaming,
                activePdf,
                streaming ? fade : null,
              )
            ) : null}
          </div>
        </div>
      )}
      {error && (
        <div className="conversation-error-card">
          <div className="error-icon error-icon--danger">
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <polygon points="7.86 2 16.14 2 22 7.86 22 16.14 16.14 22 7.86 22 2 16.14 2 7.86 7.86 2" />
              <line x1="12" y1="8" x2="12" y2="12" /><line x1="12" y1="16" x2="12.01" y2="16" />
            </svg>
          </div>
          <h3>Follow-up failed</h3>
          <p>{error.message || "Try rephrasing your question."}</p>
          {onRetry && (
            <button type="button" className="conversation-error__btn" onClick={onRetry}>Try again</button>
          )}
        </div>
      )}
    </div>
  );
});
