import type { AgentStep } from "../hooks/useStreamingConversation";
import type { ReactNode } from "react";

export interface PendingQuery {
  kind: "pending";
  query: string;
  collections?: string[];
  collectionId?: string;
  previousQuery?: string;
  previousTLDR?: string;
  docId?: string;
  docTitle?: string;
  /** Hand-picked papers (multi-paper chat), searched alongside `collections`. */
  docIds?: string[];
  /** How the chosen scope reads, shown above the answer. */
  scopeLabel?: string;
  /** Enables the slower two-pass answer mode: draft, then an extended-reasoning self-critique revision. */
  selfCritique?: boolean;
}

/** Props for the custom <sup> component used by ReactMarkdown for citation rendering. */
export type SupComponentProps = {
  children?: ReactNode;
  node?: unknown;
  dataCite?: string;
  dataNum?: string;
  dataSrc?: string;
  dataQuote?: string;
  /** Set by rehypeMarkCitationsAfterFigures: the mark follows a number or a
   *  formula, so it is bracketed rather than read as an exponent. */
  dataAfterFigure?: string;
  "data-after-figure"?: string;
  "data-cite"?: string;
  "data-num"?: string;
  "data-src"?: string;
  "data-quote"?: string;
};

export interface Source {
  doc_id: string;
  file_name: string;
  page: number;
  text: string;
  score: number;
  authors?: string;
  description?: string;
  version?: string;
  /** A paper research found outside the library: `text` is its
   *  abstract, `doc_id` is "external:<doi>", and there is no PDF to open. */
  external?: boolean;
  doi?: string;
  venue?: string;
  url?: string;
  /** Set on a source that is a figure or table of its paper: `text` is its
   *  caption, with a table's own text below it. */
  figure?: SourceFigure;
}

/** A paper's figure or table, as an answer can show it. */
export interface SourceFigure {
  /** Names it inside its paper ("figure-2"). */
  key: string;
  kind: "figure" | "table";
  /** As printed: "Figure 2". */
  label: string;
  caption: string;
  /** The image's size in pixels. */
  width: number;
  height: number;
}

// --- Markdown answer types ---

export interface MarkdownAnswer {
  tldr: string;
  markdown: string;
}

// --- Cited answer types (structured output) ---

export interface AnswerReference {
  source_index: number;
  quote: string;
  /** The page the quote is printed on, set by the server when it verified
   *  the quote: the passage's own page, or its neighbour's when the quote
   *  comes from the text around it. Absent in older answers; read it through
   *  citationPage, which falls back to the source's page. */
  page?: number;
}

interface AnswerPart {
  markdown: string;
  references: AnswerReference[];
  /** The figures and tables shown below the part, as 1-based source numbers. */
  figures?: number[];
}

/** A question to ask after a reply (backend AnswerSuggestion): `label` is
 *  shown, `question` is asked. */
export interface AnswerSuggestion {
  label: string;
  question: string;
  doc_id?: string;
}

export interface CitedAnswer {
  tldr: string;
  parts: AnswerPart[];
  /** Questions to ask next. */
  suggestions?: AnswerSuggestion[];
}

// --------------------------------

/** The "stats for nerds" behind one answer (backend conversation.AnswerStats). */
export interface AnswerStats {
  pipeline?: "multi_doc" | "single_doc" | "full_context";
  /** Why the answer was researched before it was written; absent when it was not. */
  research_trigger?: "deepen" | "beyond_library" | "thin_evidence" | "no_evidence" | "requested";
  research_actions?: number;
  research_stop?: string;
  /** How it was researched, step by step, as shown while it was written
   *  (absent on answers that were not researched, and on older ones). */
  research_steps?: AgentStep[];
  external_papers?: number;
  query_variants?: string[];
  candidates?: number;
  reranked?: number;
  above_threshold?: number;
  in_context?: number;
  rerank_degraded?: boolean;
  critique_added?: number;
  papers_read?: number;
  citations_kept?: number;
  citations_recovered?: number;
  citations_dropped?: number;
  cite_markers_remapped?: number;
  cite_markers_invalid?: number;
  parts_dropped?: number;
  sections_dropped?: number;
  grounding_repair?: "ok" | "failed";
  usage?: { calls: number; input_tokens: number; output_tokens: number; billed_units?: number };
  timings?: Record<string, number>;
}

/** What a question was asked about, when the reader pointed at it (backend
 *  About): a passage of an answer, or a paper's figure or table. */
export interface AskAbout {
  text?: string;
  /** The turn the passage is from; known until the question is asked. */
  conversation_id?: string;
  doc_id?: string;
  /** Names the figure or table inside its paper ("figure-2"). */
  figure?: string;
  kind?: "figure" | "table";
  /** As printed: "Figure 2". */
  label?: string;
  /** The title of its paper. */
  paper?: string;
}

export interface ConversationData {
  id: string;
  query: string;
  about?: AskAbout;
  rewritten_query?: string;
  answer?: string;
  structured_answer?: string;
  /** How the reply ended ("grounded", "needs_clarification", …): sent with
   *  the live reply, not stored, so absent on a reloaded conversation. */
  status?: string;
  sources?: Source[];
  error?: string;
  message?: string;
  trace_id?: string;
  duration_ms?: number;
  /** Absent for conversations saved before stats were recorded. */
  stats?: AnswerStats;
  /** When the question was asked; sent with a shared conversation. */
  created_at?: string;
  /** The follow-ups saved under this conversation, oldest first: sent with
   *  the reader's own conversation, not with a shared one. */
  follow_ups?: ConversationData[];
}

export interface ActivePdf {
  docId: string;
  page: number;
  highlightText: string;
  /**
   * Different for every citation click. The source pane keeps one viewer per
   * paper and moves it to each new request, so a click on the passage already
   * open is still seen (and answered with a flash of its outline).
   */
  request?: number;
}

// --- Citation helpers (shared) ---

export interface CitationItem {
  sourceIndex: number;   // 1-based, into sources array
  verbatimQuote: string;
  displayNum: number;
  /** The quote's page from its reference (AnswerReference.page); read it
   *  through citationPage. */
  page?: number;
}

// --- Answer format detection ---

export type AnswerFormat = "markdown" | "cited" | null;
