/** Where a question goes when it is asked, whichever composer asked it.
 *
 * The desktop search bar and the phone's ask screen are different controls —
 * one is a hero field, the other a docked composer — but they start the same
 * conversation, and the shape of that hand-off (which collections, own or
 * shared, and the self-critique setting) is the part that must not drift
 * between them. */

export interface PendingConversationState {
  kind: "pending";
  query: string;
  collections?: string[];
  collectionId?: string;
  /** A single paper: the chat-with-paper pipeline. */
  docId?: string;
  docTitle?: string;
  /** Hand-picked papers, searched alongside `collections`. */
  docIds?: string[];
  /** How the scope reads, for the conversation header ("Transformers + 2 papers"). */
  scopeLabel?: string;
  selfCritique: boolean;
}

export function pendingConversationState(
  query: string,
  activeCollections: string[],
  selfCritique: boolean,
  docIds: string[] = [],
  scopeLabel?: string,
): PendingConversationState {
  // A single shared collection is addressed by its id; everything else goes
  // by name, and shared entries are dropped from that list.
  const activeSharedId =
    activeCollections.length === 1 && activeCollections[0].startsWith("shared:")
      ? activeCollections[0].replace("shared:", "")
      : undefined;

  // One paper and nothing else is a chat with that paper, which has its own
  // pipeline tuned for reading a single document closely.
  if (docIds.length === 1 && activeCollections.length === 0) {
    return { kind: "pending", query: query.trim(), docId: docIds[0], docTitle: scopeLabel, selfCritique };
  }

  return {
    kind: "pending",
    query: query.trim(),
    collections: activeSharedId ? undefined : activeCollections.filter((c) => !c.startsWith("shared:")),
    collectionId: activeSharedId,
    ...(docIds.length > 0 && !activeSharedId ? { docIds } : {}),
    ...(scopeLabel ? { scopeLabel } : {}),
    selfCritique,
  };
}
