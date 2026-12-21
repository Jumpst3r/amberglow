import { useCallback, useEffect, useRef, useState } from "react";
import { AI_CREDITS_EXHAUSTED, creditsBlockAnswers, creditsExhaustedMessage, emitAICreditsChanged, emitAICreditsRefused } from "../../lib/aiCredits";
import { useAICredits } from "../../hooks/useAICredits";
import AICreditsBlockedNote from "../AICreditsBlockedNote";
import ReactMarkdown from "react-markdown";
import AnswerLink, { MODEL_MARKDOWN_DISALLOWED } from "../conversation/AnswerLink";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import { rehypeKatexLazy, useKatexReady } from "../../lib/lazyKatex";
import { authFetch } from "../../lib/authFetch";
import { preprocessMath } from "../../utils/citationHelpers";

// Turn-by-turn chat with the paper open in reading mode. The backend hands the
// paper's full text (first 30 pages of a longer one) to the heavy model with
// every turn; nothing goes through retrieval. The transcript lives here in the
// browser and is re-sent each turn.

interface ChatMessage {
  role: "user" | "assistant";
  content: string;
}

interface PaperCoverage {
  totalPages: number;
  includedPages: number;
  truncated: boolean;
}

interface ChatSession {
  messages: ChatMessage[];
  coverage: PaperCoverage | null;
}

// Kept per document for the life of the tab, so closing the sidebar (or
// reading mode) and coming back to the same paper picks the chat back up.
const sessions = new Map<string, ChatSession>();

/** Mirrors paperChatMaxMessages on the server. */
const MAX_MESSAGES = 40;

const SUGGESTIONS = [
  "Summarize the main contributions",
  "Explain the method step by step",
  "What are the limitations?",
];

interface PaperChatPaneProps {
  docId: string;
}

export default function PaperChatPane({ docId }: PaperChatPaneProps) {
  const { credits } = useAICredits();
  const outOfCredits = creditsBlockAnswers(credits);
  // Re-render with KaTeX once an answer with math has loaded it (lib/lazyKatex).
  useKatexReady();
  const [messages, setMessages] = useState<ChatMessage[]>(() => sessions.get(docId)?.messages ?? []);
  const [coverage, setCoverage] = useState<PaperCoverage | null>(() => sessions.get(docId)?.coverage ?? null);
  const [input, setInput] = useState("");
  const [streaming, setStreaming] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const controllerRef = useRef<AbortController | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLTextAreaElement | null>(null);

  useEffect(() => {
    sessions.set(docId, { messages, coverage });
  }, [docId, messages, coverage]);

  // Abort an in-flight answer when the pane goes away.
  useEffect(() => () => controllerRef.current?.abort(), []);

  useEffect(() => {
    const el = scrollRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [messages]);

  useEffect(() => { inputRef.current?.focus(); }, []);

  const send = useCallback(async (text: string) => {
    const question = text.trim();
    if (!question || streaming) return;
    // A failed turn leaves a trailing user message with no answer; the retry
    // replaces it rather than sending two questions in a row.
    const base = messages.length > 0 && messages[messages.length - 1].role === "user"
      ? messages.slice(0, -1)
      : messages;
    const history: ChatMessage[] = [...base, { role: "user", content: question }];
    setMessages(history);
    setInput("");
    setError(null);
    setStreaming(true);

    const controller = new AbortController();
    controllerRef.current = controller;
    let answer = "";
    let failed: string | null = null;

    try {
      const response = await authFetch(`/api/user/documents/${docId}/chat`, {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ messages: history }),
        signal: controller.signal,
      });
      if (!response.ok || !response.body) {
        let message = response.status === 429
          ? "You're sending messages too quickly. Wait a moment and try again."
          : "Something went wrong. Try again.";
        try {
          const body = await response.json();
          if (body?.code === AI_CREDITS_EXHAUSTED) {
            message = creditsExhaustedMessage(body);
            emitAICreditsRefused();
          }
          else if (response.status !== 429 && typeof body?.error === "string") message = body.error;
        } catch { /* not JSON */ }
        throw new Error(message);
      }

      const reader = response.body.getReader();
      const decoder = new TextDecoder();
      let buffer = "";
      let done = false;
      while (!done) {
        const { value, done: eof } = await reader.read();
        if (eof) break;
        buffer += decoder.decode(value, { stream: true });
        const blocks = buffer.split("\n\n");
        buffer = blocks.pop()!;
        for (const block of blocks) {
          let event = "";
          let data = "";
          for (const line of block.split("\n")) {
            if (line.startsWith("event: ")) event = line.slice(7);
            else if (line.startsWith("data: ")) data = line.slice(6);
          }
          if (!event || !data) continue; // heartbeat comment
          let parsed: Record<string, unknown>;
          try { parsed = JSON.parse(data); } catch { continue; }
          if (event === "meta") {
            setCoverage({
              totalPages: Number(parsed.total_pages) || 0,
              includedPages: Number(parsed.included_pages) || 0,
              truncated: Boolean(parsed.truncated),
            });
          } else if (event === "delta") {
            answer += String(parsed.content ?? "");
            const partial = answer;
            setMessages([...history, { role: "assistant", content: partial }]);
          } else if (event === "error") {
            failed = String(parsed.message ?? "Something went wrong.");
            if (parsed.code === AI_CREDITS_EXHAUSTED) emitAICreditsRefused();
            done = true;
          } else if (event === "done") {
            done = true;
          }
        }
      }
      if (!failed && !answer) failed = "The answer was cut off. Please try again.";
    } catch (err) {
      if ((err as { name?: string }).name === "AbortError") return;
      failed = err instanceof Error ? err.message : "Failed to reach the server.";
    } finally {
      if (controllerRef.current === controller) controllerRef.current = null;
      setStreaming(false);
      emitAICreditsChanged();
    }

    if (failed) {
      // Keep the question on screen so it can be retried, but drop any partial
      // answer: it would otherwise be sent back as if the model had said it.
      setMessages(history);
      setError(failed);
    }
  }, [docId, messages, streaming]);

  const stop = useCallback(() => {
    controllerRef.current?.abort();
    controllerRef.current = null;
    // A stopped answer stays in the transcript as far as it got; a stop before
    // the first token leaves the question for the next send to replace.
    setStreaming(false);
  }, []);

  const reset = useCallback(() => {
    controllerRef.current?.abort();
    controllerRef.current = null;
    setStreaming(false);
    setMessages([]);
    setError(null);
    setInput("");
    inputRef.current?.focus();
  }, []);

  const lastIsUnanswered = messages.length > 0 && messages[messages.length - 1].role === "user";
  const atLimit = messages.length >= MAX_MESSAGES - 1;

  return (
    <div className="paper-chat">
      <div className="paper-chat-messages" ref={scrollRef} aria-live="polite">
        {messages.length === 0 && (
          <div className="paper-chat-empty">
            <p className="paper-chat-empty-title">Ask anything about this paper</p>
            <p className="paper-chat-empty-sub">
              Uses the first 30 pages.
            </p>
            <div className="paper-chat-suggestions">
              {SUGGESTIONS.map((s) => (
                <button key={s} className="paper-chat-suggestion" onClick={() => send(s)}>
                  {s}
                </button>
              ))}
            </div>
          </div>
        )}

        {coverage?.truncated && messages.length > 0 && (
          <div className="paper-chat-notice" role="note">
            This document has {coverage.totalPages} pages. Answers use only the first {coverage.includedPages}.
          </div>
        )}

        {messages.map((m, i) => (
          <div key={i} className={`paper-chat-msg paper-chat-msg--${m.role}`}>
            {m.role === "assistant" ? (
              <div className="paper-chat-md">
                <ReactMarkdown remarkPlugins={[remarkGfm, remarkMath]} rehypePlugins={[rehypeKatexLazy]} disallowedElements={MODEL_MARKDOWN_DISALLOWED} components={{ a: AnswerLink }}>
                  {preprocessMath(m.content)}
                </ReactMarkdown>
              </div>
            ) : (
              <div className="paper-chat-user-text">{m.content}</div>
            )}
          </div>
        ))}

        {streaming && lastIsUnanswered && (
          <div className="paper-chat-msg paper-chat-msg--assistant">
            <span className="paper-chat-typing" aria-label="Reading the paper">
              <span /><span /><span />
            </span>
          </div>
        )}

        {error && (
          <div className="paper-chat-error" role="alert">
            <span>{error}</span>
            {lastIsUnanswered && !outOfCredits && (
              <button
                className="paper-chat-retry"
                onClick={() => send(messages[messages.length - 1].content)}
              >
                Retry
              </button>
            )}
          </div>
        )}
      </div>

      <form
        className="paper-chat-composer"
        onSubmit={(e) => { e.preventDefault(); send(input); }}
      >
        {outOfCredits && !streaming ? (
          <AICreditsBlockedNote credits={credits} />
        ) : atLimit ? (
          <div className="paper-chat-limit">
            This chat has reached its length limit.
            <button type="button" className="paper-chat-retry" onClick={reset}>Start a new chat</button>
          </div>
        ) : (
          <>
            <textarea
              ref={inputRef}
              className="paper-chat-input"
              value={input}
              rows={2}
              placeholder="Ask about this paper…"
              aria-label="Message"
              onChange={(e) => setInput(e.target.value)}
              onKeyDown={(e) => {
                // Keep reading-mode shortcuts (N, arrows, Esc) from firing while typing.
                e.stopPropagation();
                if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  send(input);
                }
              }}
            />
            <div className="paper-chat-actions">
              {messages.length > 0 && (
                <button type="button" className="paper-chat-new" onClick={reset} disabled={streaming}>
                  New chat
                </button>
              )}
              {streaming ? (
                <button type="button" className="paper-chat-send" onClick={stop}>Stop</button>
              ) : (
                <button type="submit" className="paper-chat-send" disabled={!input.trim()}>Send</button>
              )}
            </div>
          </>
        )}
      </form>
    </div>
  );
}
