import { useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { warmSearch } from "../../lib/warmSearch";
import { useAICredits } from "../../hooks/useAICredits";
import { creditsBlockAnswers } from "../../lib/aiCredits";
import { aboutName } from "../../lib/askAbout";
import type { AskAbout } from "../../types/conversation";
import AICreditsBlockedNote from "../AICreditsBlockedNote";
import AboutCard from "./AboutCard";

/**
 * Placeholder while a saved conversation loads. It has the loaded page's
 * shape — back link, question, answer column and the source rail beside it —
 * so nothing moves when the content arrives. stillWriting is for a chat whose
 * answer the server is still producing (the reader left its page mid-stream).
 */
export function ConversationSkeleton({ stillWriting = false }: { stillWriting?: boolean }) {
  return (
    <div className="conversation-page conversation-page--with-viewer conversation-page--loading page-enter" aria-busy="true">
      <div className="conversation-content">
        <div className="skeleton skeleton-tag" style={{ width: "3.5rem", marginBottom: "1.5rem" }} />
        <div style={{ marginBottom: "2rem" }}>
          <div className="skeleton skeleton-line" style={{ width: "4rem", height: "0.6875rem", marginBottom: "0.5rem" }} />
          <div className="skeleton skeleton-heading" style={{ width: "65%" }} />
        </div>
        <div style={{ marginBottom: "2rem", maxWidth: "var(--answer-measure, 68ch)" }}>
          <div className="skeleton skeleton-line" style={{ width: "3.5rem", height: "0.6875rem", marginBottom: "0.75rem" }} />
          {stillWriting && (
            <p className="conversation-still-writing" role="status">
              Still writing this answer. It will appear here as soon as it is ready.
            </p>
          )}
          <div className="skeleton skeleton-line skeleton-line--full" />
          <div className="skeleton skeleton-line skeleton-line--long" />
          <div className="skeleton skeleton-line skeleton-line--full" />
          <div className="skeleton skeleton-line skeleton-line--medium" />
          <div className="skeleton skeleton-line" style={{ width: "55%", marginBottom: "1rem" }} />
          <div className="skeleton skeleton-line skeleton-line--full" />
          <div className="skeleton skeleton-line skeleton-line--long" />
          <div className="skeleton skeleton-line skeleton-line--medium" />
        </div>
      </div>
      <div className="pdf-viewer-pane" aria-hidden="true" />
    </div>
  );
}

/** Send becomes Stop where it stands: a click this soon after sending is the
 *  second half of a double click, not a change of mind. */
const STOP_GUARD_MS = 400;

/** Most lines the composer grows to before it scrolls. */
const COMPOSER_MAX_LINES = 6;

/**
 * The follow-up composer. One element for the life of the page, and the same
 * to look at throughout: while an answer is written (busy) the next question
 * can be typed, and the send button is Stop. Enter then keeps the draft and
 * says when it can go. The caret stays in the field after sending, on a
 * device with a keyboard at hand; a phone's on-screen keyboard is put away,
 * as it would cover the answer.
 *
 * Enter sends and Shift+Enter starts a new line, as on the Ask screen.
 */
export function FollowUpBar({ onSubmit, busy = false, onStop, about = null, onClearAbout }: {
  onSubmit: (query: string) => void;
  busy?: boolean;
  onStop?: () => void;
  /** What the next question is about, shown above it. */
  about?: AskAbout | null;
  onClearAbout?: () => void;
}) {
  const [query, setQuery] = useState("");
  // Enter was pressed on a draft while an answer was being written.
  const [held, setHeld] = useState(false);
  const { credits } = useAICredits();
  const outOfCredits = creditsBlockAnswers(credits);
  const inputRef = useRef<HTMLTextAreaElement | null>(null);

  // Grows with what is typed, up to a few lines. Empty, it is one line
  // whatever its placeholder would wrap to.
  useLayoutEffect(() => {
    const el = inputRef.current;
    if (!el) return;
    el.style.height = "";
    if (!query) return;
    const line = parseFloat(getComputedStyle(el).lineHeight) || 20;
    const pad = parseFloat(getComputedStyle(el).paddingTop) + parseFloat(getComputedStyle(el).paddingBottom) || 0;
    el.style.height = `${Math.min(el.scrollHeight, line * COMPOSER_MAX_LINES + pad)}px`;
  }, [query]);

  // Pointing at something is the start of a question. In the click's own
  // turn, so that a phone opens its keyboard.
  useLayoutEffect(() => {
    if (about) inputRef.current?.focus({ preventScroll: true });
  }, [about]);

  const removeAbout = () => {
    onClearAbout?.();
    inputRef.current?.focus({ preventScroll: true });
  };

  const sentAt = useRef(0);
  const hasKeyboard = () => !window.matchMedia || window.matchMedia("(pointer: fine)").matches;

  const send = () => {
    const q = query.trim();
    if (!q || (outOfCredits && !busy)) return;
    if (busy) {
      setHeld(true);
      return;
    }
    sentAt.current = Date.now();
    setHeld(false);
    setQuery("");
    if (hasKeyboard()) inputRef.current?.focus({ preventScroll: true });
    else inputRef.current?.blur();
    onSubmit(q);
  };

  const stop = () => {
    if (Date.now() - sentAt.current < STOP_GUARD_MS) return;
    onStop?.();
    if (hasKeyboard()) inputRef.current?.focus({ preventScroll: true });
  };

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    send();
  };

  // The answer being written may be the one that used the credits up: Stop
  // stays in reach until it is done.
  if (outOfCredits && !busy) return <AICreditsBlockedNote credits={credits} className="followup-bar__credits" />;

  const showHeld = held && busy && !!query.trim();

  return (
    <form className={`followup-bar${about ? " followup-bar--about" : ""}`} onSubmit={handleSubmit}>
      {about && <AboutCard about={about} onRemove={removeAbout} />}
      <textarea
        ref={inputRef}
        rows={1}
        value={query}
        onChange={(e) => { warmSearch(); setHeld(false); setQuery(e.target.value); }}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            send();
          } else if (e.key === "Escape" && about) {
            e.preventDefault();
            removeAbout();
          }
        }}
        placeholder={about ? `Ask about ${aboutName(about)}…` : "Ask a follow-up question…"}
        aria-label="Ask a follow-up question"
        enterKeyHint="send"
      />
      <span className="followup-bar__held" role="status">
        {showHeld ? "Send it once this answer is done" : ""}
      </span>
      {busy ? (
        <button key="stop" type="button" className="followup-bar__stop" onClick={stop} aria-label="Stop answering" title="Stop answering">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
            <rect x="3" y="3" width="18" height="18" rx="4" />
          </svg>
        </button>
      ) : (
        <button key="send" type="submit" aria-label="Send" disabled={!query.trim()}>
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <line x1="22" y1="2" x2="11" y2="13" />
            <polygon points="22 2 15 22 11 13 2 9 22 2" />
          </svg>
        </button>
      )}
    </form>
  );
}

/** A non-fatal note about how an answer was produced (the stream's "warning"
 *  event), shown above the answer it concerns. */
export function PipelineWarning({ message, onDismiss }: { message: string; onDismiss: () => void }) {
  return (
    <div className="pipeline-warning" role="status">
      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
        <line x1="12" y1="9" x2="12" y2="13" />
        <line x1="12" y1="17" x2="12.01" y2="17" />
      </svg>
      <span>{message}</span>
      <button type="button" className="pipeline-warning__dismiss" onClick={onDismiss} aria-label="Dismiss warning">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" /></svg>
      </button>
    </div>
  );
}
