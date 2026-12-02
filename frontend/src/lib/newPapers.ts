/**
 * Which papers in the library are still new to their owner.
 *
 * A paper arrives from an upload, a URL import, a Zotero run, the extension or
 * an agent, and once the ingest finishes it looks exactly like the hundred
 * papers that were already there. So the one thing a reader wants after an
 * import — where did it go, and what have I not looked at yet — was the
 * hardest question the shelf could answer.
 *
 * "New" here means precisely "never opened", which is the only definition that
 * can be cleared the way the reader expects: they open the paper and the marker
 * goes. It is not "added in the last N days", which would clear itself on a
 * timer whether or not anyone had read anything, and would keep marking a paper
 * the reader had already opened twice.
 *
 * The server owns the fact (`documents.opened_at`, NULL until the first open),
 * so the marker survives a reload and agrees across a reader's devices. What
 * this module adds is the reconciliation the list needs to feel immediate:
 * opening a paper drops its marker at once, from a set of this session's opens,
 * rather than after the write and the next poll have both landed.
 */
import type { UserDocument } from "../types/library";

/** The fields the marker is decided from. */
type MarkableDoc = Pick<UserDocument, "id" | "opened_at" | "imported_via">;

/** Imports that move a library the reader already has from elsewhere (a
 *  Zotero export, a .bib/.ris file). Its papers are not news to them: a
 *  library of hundreds would otherwise
 *  arrive with a marker on every row, burying the papers that really are new.
 *  `opened_at` stays NULL on them (it also feeds the discovery digest's
 *  "recently opened" signal, which a fake open would skew); the marker is
 *  simply not shown. */
const NOT_NEW_SOURCES = new Set(["zotero", "refimport"]);

/** True when the owner has never opened this paper. */
export function isUnopened(doc: Pick<UserDocument, "opened_at">): boolean {
  return !doc.opened_at;
}

/**
 * The papers to mark as new, out of everything the list is about to render.
 *
 * Three things take a paper out of the set:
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
