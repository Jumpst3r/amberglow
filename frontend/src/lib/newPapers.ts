/**
 * Which papers in the library are still new to their owner.
 *
 * "New" means "never opened", so the marker clears when the reader opens the
 * paper, not on a timer, and never sits on a paper they have already read.
 *
 * The server owns the fact (`documents.opened_at`, NULL until the first open),
 * so the marker survives a reload and agrees across devices. This module
 * also honours this session's opens, so opening a paper drops its marker at
 * once rather than after the write and the next poll have landed.
 */
import type { UserDocument } from "../types/library";

/** The fields the marker is decided from. */
type MarkableDoc = Pick<UserDocument, "id" | "opened_at" | "imported_via">;

/** Imports that move a library the reader already has from elsewhere (a
 *  Zotero export, a .bib/.ris file). Their papers are not news, and marking
 *  hundreds of rows would bury the ones that are. `opened_at` stays NULL on
 *  them (it also feeds the discovery digest's "recently opened" signal, which
 *  a fake open would skew); the marker is simply not shown. */
const NOT_NEW_SOURCES = new Set(["zotero", "refimport"]);

/** True when the owner has never opened this paper. */
export function isUnopened(doc: Pick<UserDocument, "opened_at">): boolean {
  return !doc.opened_at;
}

/**
 * The papers to mark as new, out of everything the list is about to render.
 *
 * A paper is left out when:
 *
 *   - it has been opened before, which is what `opened_at` records;
 *   - it was opened in this session, which the server may not have reflected
 *     back yet — the list must not re-mark a paper the reader just closed;
 *   - it came over in a Zotero or .bib/.ris import (see NOT_NEW_SOURCES);
 *   - it belongs to someone else's shared collection. `opened_at` is the
 *     owning library's own record, and a reader looking at a collaborator's
 *     paper cannot clear it, so a marker there would be a badge that never
 *     goes away however many times they read it.
 */
export function newPaperIds(
  docs: readonly MarkableDoc[],
  openedInSession: ReadonlySet<string> = new Set(),
  foreignDocIds: ReadonlySet<string> = new Set(),
): Set<string> {
  const ids = new Set<string>();
  for (const doc of docs) {
    if (!isUnopened(doc)) continue;
    if (openedInSession.has(doc.id)) continue;
    if (foreignDocIds.has(doc.id)) continue;
    if (doc.imported_via && NOT_NEW_SOURCES.has(doc.imported_via)) continue;
    ids.add(doc.id);
  }
  return ids;
}
