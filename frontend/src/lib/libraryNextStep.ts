/**
 * What the library suggests next, under the list, for a reader still
 * finding their feet.
 *
 * Two moments matter for whether someone comes back. The first is when their
 * first papers are indexed: the list alone does not say that the point is to
 * ask them something, so the library offers a question ("ask"). The second
 * is right after that first answer: the reader has just seen what a corpus is
 * good for, which is when bringing the rest of it in (Zotero, the extension)
 * is worth mentioning ("grow"). Before that it is a chore; much later it is
 * noise, so it stops once the library has grown on its own.
 *
 * Kept apart from the component so the choice can be tested without a DOM.
 */

import type { UserDocument } from "../types/library";
import { firstQuestionState } from "./firstQuestion";
import type { PendingConversationState } from "./askNavigation";

/** Where each suggestion's "not now" is remembered, per browser. */
export const NEXT_STEP_DISMISS_KEYS = {
  ask: "library-next-step-ask-dismissed",
  grow: "library-next-step-grow-dismissed",
} as const;

/** Which suggestions this browser has waved away. Unreadable storage reads as
 *  "not dismissed": the panel can always be waved away again. */
export function readNextStepDismissed(): { ask: boolean; grow: boolean } {
  const read = (key: string) => {
    try { return localStorage.getItem(key) === "1"; } catch { return false; }
  };
  return { ask: read(NEXT_STEP_DISMISS_KEYS.ask), grow: read(NEXT_STEP_DISMISS_KEYS.grow) };
}

/** A library this size has clearly been filled already: stop offering ways in. */
export const GROW_MAX_PAPERS = 25;

export type LibraryNextStep =
  | { kind: "ask"; question: PendingConversationState }
  /** Papers are listed but none is indexed yet: the question is on its way. */
  | { kind: "preparing" }
  | { kind: "grow" };

export interface NextStepInput {
  documents: UserDocument[];
  /** Chats this account has had; null while the list is still unknown. */
  conversationCount: number | null;
  /** Which suggestions the reader has waved away. */
  dismissed: { ask: boolean; grow: boolean };
  /** An import is still running. Without one, an unindexed library is not
   *  "on its way" — it is references with no PDFs — and nothing is promised. */
  importing?: boolean;
}

export function libraryNextStep({ documents, conversationCount, dismissed, importing = false }: NextStepInput): LibraryNextStep | null {
  // Unknown is not zero: a returning reader must never be asked for a first
  // question while their chat list is still loading.
  if (conversationCount === null || documents.length === 0) return null;
  if (conversationCount === 0) {
    if (dismissed.ask) return null;
    const question = firstQuestionState(documents);
    if (question) return { kind: "ask", question };
    // Listed but not yet searchable: say the question is coming, so the gap
    // between "my papers are here" and "I can ask" is not a silent one.
    return importing ? { kind: "preparing" } : null;
  }
  if (dismissed.grow || documents.length >= GROW_MAX_PAPERS) return null;
  return { kind: "grow" };
}
