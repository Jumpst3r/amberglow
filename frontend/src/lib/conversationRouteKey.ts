/**
 * The key the /conversation/:id route mounts its page under.
 *
 * The route is one pattern for every conversation, so without a key React
 * reuses one page across them: a question started from an open chat (the
 * sidebar's first-question card, the paper-chat dialog) would render under the
 * previous answer, and its follow-ups would carry over. A new question or a
 * different saved chat therefore gets its own key, while a streamed answer
 * settling on its saved URL keeps the key it streamed under, so the page is
 * not remounted mid-reveal.
 */
export function conversationRouteKey(
  id: string | undefined,
  locationKey: string,
  state: unknown,
): string {
  const st = state as { kind?: string; streamKey?: string } | null;
  if (st?.kind === "pending") return `pending:${locationKey}`;
  if (st?.streamKey) return `pending:${st.streamKey}`;
  return `conv:${id ?? ""}`;
}
