import { useCallback, useEffect, useState, useRef } from "react";
import { AI_CREDITS_EXHAUSTED, creditsExhaustedMessage, emitAICreditsChanged, emitAICreditsRefused, isCreditsRefusal } from "../lib/aiCredits";
import { authFetch } from "../lib/authFetch";
import { aboutRequest } from "../lib/askAbout";
import { figureMarker } from "../lib/figures";
import type { AnswerStats, AskAbout, SourceFigure } from "../types/conversation";
import { useSmoothAnswer, type AnswerFade } from "./useSmoothAnswer";

export type PipelineStage =
  // The search index is starting after an idle spell (emitted only when slow).
  | "warming"
  | "contextualize"
  | "rewrite"
  | "search"
  | "rerank"
  // Instead of rewrite/search/rerank when a few short papers are read whole.
  | "read"
  | "generating"
  | "critique"
  // Evidence gathering after the first search, when the server decides one
  // search is not enough; a second "rerank" follows it.
  | "research";

export type StageStatus = "pending" | "running" | "done";

interface StreamSource {
  doc_id: string;
  file_name: string;
  page: number;
  section_heading?: string;
  text: string;
  score: number;
  authors?: string;
  description?: string;
  version?: string;
  external?: boolean;
  doi?: string;
  venue?: string;
  url?: string;
  figure?: SourceFigure;
}

/** A paper one step found (new passages only), for the activity timeline. */
export interface StepPaper {
  doc_id: string;
  title: string;
  authors?: string;
  year?: string;
  page?: number;
  passages: number;
  /** No earlier step found this paper. */
  new?: boolean;
  external?: boolean;
  url?: string;
}

/** One step of gathering evidence (the "agent_step" event): the first
 *  library search, and research's actions when the server researches. Sent
 *  when it starts and again, whole, under the same step number when it ends. */
export interface AgentStep {
  step: number;
  action: string;
  label: string;
  status: "running" | "done" | "failed" | "skipped";
  result?: string;
  papers?: StepPaper[];
}

/** How the question was read (the "plan" event). */
export interface StreamPlan {
  /** A follow-up resolved into a question of its own; "" otherwise. */
  standalone: string;
  queries: string[];
  intent: string;
  research: string;
}

interface StreamFinalData {
  id: string;
  query: string;
  rewritten_query?: string;
  structured_answer?: string;
  status?: string;
  sources?: StreamSource[];
  trace_id?: string;
  error?: string;
  message?: string;
  stats?: AnswerStats;
  about?: AskAbout;
}

interface StreamAnswerReference {
  source_index: number;
  quote: string;
  page?: number;
}

interface StreamState {
  stages: Record<PipelineStage, StageStatus>;
  sources: StreamSource[] | null;
  tldr: string | null;
  // Self-critique draft's summary, sent while the draft is checked.
  draft: string | null;
  markdownChunks: string;
  // The answer as the model writes it, before its quotes are checked: the
  // summary, and the text of the part being written (all of it, on paths
  // that check the answer only once it is whole). Verified text replaces it.
  pendingTldr: string | null;
  pendingMarkdown: string;
  // Per-part references from structured output (cited format)
  partReferences: StreamAnswerReference[][];
  finalData: StreamFinalData | null;
  // Non-fatal warning banner (e.g. reranking degraded to retrieval order).
  warning: string | null;
  error: { id?: string; query?: string; error: string; message: string } | null;
  // Server-assigned id, sent before any work starts ("started" event).
  conversationId: string | null;
  // 1-based self-critique revision currently running, when there is one.
  critiqueIteration: number | null;
  // When this attempt was sent (ms since epoch), for the elapsed timer.
  startedAt: number | null;
  // The evidence-gathering steps so far, in step order.
  agentSteps: AgentStep[];
  plan: StreamPlan | null;
  // Why the server went on researching (the research stage's reason).
  researchReason: string | null;
}

const INITIAL_STAGES: Record<PipelineStage, StageStatus> = {
  warming: "pending",
  contextualize: "pending",
  rewrite: "pending",
  search: "pending",
  rerank: "pending",
  read: "pending",
  generating: "pending",
  critique: "pending",
  research: "pending",
};

export function initialState(): StreamState {
  return {
    stages: { ...INITIAL_STAGES },
    sources: null,
    draft: null,
    tldr: null,
    markdownChunks: "",
    pendingTldr: null,
    pendingMarkdown: "",
    partReferences: [],
    finalData: null,
    warning: null,
    error: null,
    conversationId: null,
    critiqueIteration: null,
    startedAt: null,
    agentSteps: [],
    plan: null,
    researchReason: null,
  };
}

// The Stop button. A streamed answer keeps running on the server when its
// connection drops (so leaving the page does not lose it); stopping it is an
// explicit request.
function cancelOnServer(id: string): void {
  authFetch(`/api/conversation/${encodeURIComponent(id)}/cancel`, {
    method: "POST",
    credentials: "include",
  }).catch(() => {});
}

// Answer now: research stops and the answer is written from what it found.
function answerNowOnServer(id: string): void {
  authFetch(`/api/conversation/${encodeURIComponent(id)}/answer-now`, {
    method: "POST",
    credentials: "include",
  }).catch(() => {});
}

export function useStreamingConversation(
  query: string | null,
  collections?: string[],
  signal?: AbortSignal,
  previousQuery?: string,
  previousTLDR?: string,
  parentId?: string,
  docId?: string,
  collectionId?: string,
  selfCritique?: boolean,
  docIds?: string[],
  /** Research the question whatever the first search finds (Research deeper). */
  research?: boolean,
  /** What the question is about, when the reader pointed at it. A change of
   *  it alone does not ask again; retry does. */
  about?: AskAbout | null,
): StreamState & { answerFade: AnswerFade | null; abort: () => void; cancel: () => void; retry: () => void; answerNow: () => void; answerNowSent: boolean } {
  const [state, setState] = useState<StreamState>(initialState);
  // A new question never shows, or finishes with, the answer to the one
  // before it: the state is cleared as the question changes, not in the
  // effect below, which runs after the page has already seen it. When the
  // question is taken away its answer stays, as the page may still show it.
  const [stateQuery, setStateQuery] = useState(query);
  if (stateQuery !== query) {
    setStateQuery(query);
    if (query) setState(initialState());
  }
  const [attempt, setAttempt] = useState(0);
  const [answerNowSent, setAnswerNowSent] = useState(false);
  const controllerRef = useRef<AbortController | null>(null);
  const idRef = useRef<string | null>(null);

  useEffect(() => {
    if (!query) return;
    // Each query, and each retry of one, starts from a clean slate.
    idRef.current = null;
    setState({ ...initialState(), startedAt: Date.now() });
    setAnswerNowSent(false);

    const controller = new AbortController();
    controllerRef.current = controller;
    const combinedSignal = signal ?? controller.signal;
    // Set once the server has said how the answer ended ("done" or "error").
    let ended = false;
    const onEvent = (event: string, data: Record<string, unknown>) => {
      if (event === "done" || event === "error") ended = true;
      // Whichever way it ended, the answer spent credits.
      if (event === "done" || event === "error") emitAICreditsChanged();
      // Run out partway: every composer closes at once.
      if (event === "error" && isCreditsRefusal(data)) emitAICreditsRefused();
      if (event === "started" && typeof data.id === "string") idRef.current = data.id;
      dispatchEvent(event, data, setState);
    };
    // A stream that stops without saying how is a dropped connection, not an
    // answer: without this the page would sit on its loading state forever.
    const lost = () => {
      if (ended || combinedSignal.aborted) return;
      setState((prev) => ({
        ...prev,
        error: {
          error: "connection_lost",
          message: "Connection dropped. If the answer completes, it will appear in your chats.",
        },
      }));
    };

    const run = async () => {
      let response: Response;
      try {
        response = await authFetch("/api/conversation/stream", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          credentials: "include",
          body: JSON.stringify({
            query,
            ...(collections && collections.length > 0 ? { collections } : {}),
            ...(collectionId ? { collection_id: collectionId } : {}),
            ...(previousQuery ? { previous_query: previousQuery } : {}),
            ...(previousTLDR ? { previous_tldr: previousTLDR } : {}),
            ...(parentId ? { parent_id: parentId } : {}),
            ...(docId ? { doc_id: docId } : {}),
            ...(!docId && docIds && docIds.length > 0 ? { doc_ids: docIds } : {}),
            ...(selfCritique ? { self_critique: true } : {}),
            ...(research ? { research: true } : {}),
            ...(about ? { about: aboutRequest(about) } : {}),
          }),
          signal: combinedSignal,
        });
      } catch (err) {
        if ((err as { name?: string }).name === "AbortError") return;
        setState((prev) => ({
          ...prev,
          error: { error: "llm_error", message: "Couldn't reach the server. Check your connection." },
        }));
        return;
      }

      if (!response.ok || !response.body) {
        const body = response.status === 429 ? await response.json().catch(() => null) : null;
        const outOfCredits = body?.code === AI_CREDITS_EXHAUSTED;
        if (outOfCredits) emitAICreditsRefused();
        setState((prev) => ({
          ...prev,
          error: {
            error: outOfCredits ? AI_CREDITS_EXHAUSTED : response.status === 429 ? "rate_limited" : "llm_error",
            message: outOfCredits
              ? creditsExhaustedMessage(body)
              : response.status === 429
                ? "Too many questions at once. Wait a moment and try again."
                : "Couldn't start this answer. Try again.",
          },
        }));
        return;
      }

      const reader = response.body.getReader();
      const decoder = new TextDecoder();
      let buffer = "";

      for (;;) {
        let result: ReadableStreamReadResult<Uint8Array>;
        try {
          result = await reader.read();
        } catch {
          break;
        }
        if (result.done) break;

        buffer += decoder.decode(result.value, { stream: true });

        // Parse complete SSE messages from the buffer.
        // SSE format: "event: <type>\ndata: <json>\n\n"
        const parts = buffer.split("\n\n");
        buffer = parts.pop()!; // keep incomplete trailing part

        for (const block of parts) {
          let eventType = "";
          let data = "";
          for (const line of block.split("\n")) {
            if (line.startsWith("event: ")) {
              eventType = line.slice(7);
            } else if (line.startsWith("data: ")) {
              data = line.slice(6);
            }
          }
          if (!eventType || !data) continue;

          try {
            onEvent(eventType, JSON.parse(data));
          } catch {
            // skip malformed data
          }
        }
      }
      lost();
    };

    // Sent on the next tick, not now. The server does not stop when the
    // connection closes, so a request opened and at once abandoned (React
    // StrictMode mounts every effect twice in development) would still run
    // the whole pipeline and save a duplicate chat. Cleanup before the tick
    // means the request is never sent.
    const startTimer = window.setTimeout(run, 0);

    // Leaving the page closes the connection only: the server finishes and
    // saves the answer. cancel() is what stops it.
    return () => { window.clearTimeout(startTimer); controller.abort(); controllerRef.current = null; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, attempt]);

  const abort = useCallback(() => { controllerRef.current?.abort(); }, []);
  const cancel = useCallback(() => {
    if (idRef.current) cancelOnServer(idRef.current);
    controllerRef.current?.abort();
  }, []);
  const retry = useCallback(() => {
    controllerRef.current?.abort();
    setAttempt((n) => n + 1);
  }, []);
  const answerNow = useCallback(() => {
    if (!idRef.current) return;
    answerNowOnServer(idRef.current);
    setAnswerNowSent(true);
  }, []);

  // Consumers see the provisional text as part of the answer: it shows as
  // soon as it is written, and verified text replaces it.
  // Smoothed, so text being read is never just swapped (useSmoothAnswer).
  const visible = useSmoothAnswer(visibleAnswer(state), state.startedAt);
  return { ...state, tldr: visible.tldr, markdownChunks: visible.markdown, answerFade: visible.fade, abort, cancel, retry, answerNow, answerNowSent };
}

function dispatchEvent(
  event: string,
  data: Record<string, unknown>,
  setState: React.Dispatch<React.SetStateAction<StreamState>>
) {
  setState((prev) => reduceStreamEvent(prev, event, data));
}

/** Applies one server event to the stream state. */
export function reduceStreamEvent(prev: StreamState, event: string, data: Record<string, unknown>): StreamState {
  switch (event) {
    case "started":
      return { ...prev, conversationId: (data.id as string) ?? null };
    case "stage":
      return {
        ...prev,
        stages: { ...prev.stages, [data.stage as string]: data.status as StageStatus },
        critiqueIteration: typeof data.iteration === "number" ? data.iteration : prev.critiqueIteration,
        researchReason: data.stage === "research" && typeof data.reason === "string" ? data.reason : prev.researchReason,
      };
    case "plan":
      return { ...prev, plan: parsePlan(data) };
    case "sources":
      return { ...prev, sources: data as unknown as StreamSource[] };
    case "draft":
      return { ...prev, draft: (data.tldr as string) ?? null };
    case "tldr_pending":
      return typeof data.tldr === "string" ? { ...prev, pendingTldr: data.tldr } : prev;
    case "part_pending":
      return typeof data.chunk === "string" ? { ...prev, pendingMarkdown: prev.pendingMarkdown + data.chunk } : prev;
    case "pending_reset":
      return data.scope === "answer"
        ? { ...prev, pendingMarkdown: "", pendingTldr: null }
        : { ...prev, pendingMarkdown: "" };
    case "tldr":
      return { ...prev, tldr: data.tldr as string, pendingTldr: null };
    case "markdown_delta":
      // A verified part: it replaces its provisional copy.
      return { ...prev, markdownChunks: prev.markdownChunks + (data.chunk as string), pendingMarkdown: "" };
    case "part_end": {
      // The figures and tables shown below the part.
      const figures = (Array.isArray(data.figures) ? data.figures : []).filter((n): n is number => Number.isSafeInteger(n));
      return {
        ...prev,
        markdownChunks: figures.length > 0 ? `${prev.markdownChunks}\n\n${figureMarker(figures)}` : prev.markdownChunks,
        partReferences: [...prev.partReferences, (data.references ?? []) as StreamAnswerReference[]],
      };
    }
    case "agent_step":
      return { ...prev, agentSteps: upsertAgentStep(prev.agentSteps, data as unknown as AgentStep) };
    case "warning":
      return { ...prev, warning: data.message as string };
    case "done":
      return { ...prev, finalData: data as unknown as StreamFinalData, pendingMarkdown: "", pendingTldr: null };
    case "error":
      return { ...prev, error: data as unknown as StreamState["error"], pendingMarkdown: "", pendingTldr: null };
  }
  return prev;
}

// A citation marker the model is still writing ("{cit", "{cite:1"), held
// back until it closes so it never flashes on screen.
const OPEN_CITE_MARKER_RE = /[[{](?:c(?:i(?:t(?:e(?:\s*:[\d\s,;]*)?)?)?)?)?$/;
// Marker spellings the server rewrites to "{cite:N}" on verification
// ("[cite: 2]", "{cite:0,1}"): hidden, so the verified copy matches.
const LOOSE_CITE_MARKER_RE = /[[{]\s*cite\s*:\s*\d+(?:\s*[,;]\s*\d+)*\s*[\]}]/g;

/** What the reader sees of the answer so far: the verified text, then the
 *  part still being written. */
export function visibleAnswer(state: Pick<StreamState, "tldr" | "pendingTldr" | "markdownChunks" | "pendingMarkdown">): { tldr: string | null; markdown: string } {
  const pending = state.pendingMarkdown
    .replace(LOOSE_CITE_MARKER_RE, (m) => (/^\{cite:\d+\}$/.test(m) ? m : ""))
    .replace(OPEN_CITE_MARKER_RE, "");
  return { tldr: state.tldr ?? state.pendingTldr, markdown: state.markdownChunks + pending };
}

/** Records an action's event: a new step is appended, a known one updated. */
export function upsertAgentStep(steps: AgentStep[], step: AgentStep): AgentStep[] {
  if (typeof step?.step !== "number" || typeof step.label !== "string") return steps;
  const i = steps.findIndex((s) => s.step === step.step);
  if (i < 0) return [...steps, step].sort((a, b) => a.step - b.step);
  const next = steps.slice();
  next[i] = step;
  return next;
}

/** Reads the "plan" event, tolerating missing fields. */
export function parsePlan(data: Record<string, unknown>): StreamPlan {
  const str = (v: unknown) => (typeof v === "string" ? v : "");
  const queries = Array.isArray(data.queries) ? data.queries.filter((q): q is string => typeof q === "string" && q.trim() !== "") : [];
  return { standalone: str(data.standalone), queries, intent: str(data.intent), research: str(data.research) };
}
