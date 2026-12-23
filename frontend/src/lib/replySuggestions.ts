import { parseCitedAnswer } from "../utils/citationHelpers";
import type { ConversationData } from "../types/conversation";

export interface SuggestedQuestion {
  /** What the button shows. */
  label: string;
  /** What is asked when it is clicked. */
  question: string;
}

const MAX_SUGGESTIONS = 4;

/**
 * The questions offered after a reply: what follows from an answer, or what
 * the reader may have meant when it asked for a clearer question or found
 * too little. The server writes them into the structured answer (backend
 * next_questions.go, suggestions.go), so a reloaded conversation has them
 * too, and one from before they were written has none.
 */
export function replySuggestions(turn: Pick<ConversationData, "structured_answer"> | null | undefined): SuggestedQuestion[] {
  if (!turn?.structured_answer) return [];
  const raw = parseCitedAnswer(turn.structured_answer)?.suggestions;
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: SuggestedQuestion[] = [];
  for (const s of raw) {
    const question = typeof s?.question === "string" ? s.question.trim() : "";
    if (!question || seen.has(question)) continue;
    seen.add(question);
    const label = typeof s.label === "string" && s.label.trim() ? s.label.trim() : question;
    out.push({ label, question });
    if (out.length === MAX_SUGGESTIONS) break;
  }
  return out;
}
