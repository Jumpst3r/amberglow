import type { QuestionChip } from "../components/QuestionChips";
import { parseCitedAnswer } from "../utils/citationHelpers";
import type { ConversationData } from "../types/conversation";

/** The replies that come with suggested questions (backend suggestions.go). */
const SUGGESTION_STATUSES = new Set(["needs_clarification", "insufficient_evidence"]);
const MAX_SUGGESTIONS = 4;

/**
 * The questions offered under a reply that asked for a clearer question or
 * found too little evidence. They are stored in the structured answer, so a
 * reloaded conversation has them too; its status is only known on the live
 * reply, and when it is, other replies show none.
 */
export function replySuggestions(turn: Pick<ConversationData, "status" | "structured_answer"> | null | undefined): QuestionChip[] {
  if (!turn?.structured_answer) return [];
  if (turn.status && !SUGGESTION_STATUSES.has(turn.status)) return [];
  const raw = parseCitedAnswer(turn.structured_answer)?.suggestions;
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: QuestionChip[] = [];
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
