/**
 * The question the getting-started panel offers to ask first. It names what
 * it is about and is scoped to exactly that: a generic "What does this paper
 * claim?" across a library of several papers refers to nothing, and the first
 * answer comes back vague.
 *
 * Kept apart from the component so the choice can be tested without a DOM.
 */

import type { UserDocument } from "../types/library";
import { pendingConversationState, type PendingConversationState } from "./askNavigation";
import { EXAMPLE_COLLECTION_NAME, EXAMPLE_PAPERS, examplePaperFileName, type ExamplePaper } from "./exampleCollection";
import { isWebPage } from "./workKind";

/** The first question about a web page. A page makes no claims backed by
 *  evidence the way a paper does, so it is asked what it says. */
const WEB_PAGE_QUESTION = (title: string) => `What are the key points of "${title}"?`;

/** Whether a first question is the one asked about a web page, so the panel
 *  can call it "this page" rather than "this paper". */
export function isWebPageQuestion(query: string): boolean {
  return /^What are the key points of "/.test(query);
}

/** How the panel refers to the one paper its question is about. "This paper"
 *  only means something while there is no other: beside several it is the
 *  newest, which is the one firstQuestionState picks. */
export function firstQuestionSubject(documentCount: number, web: boolean): string {
  const noun = web ? "page" : "paper";
  return documentCount === 1 ? `this ${noun}` : `your newest ${noun}`;
}

/** What the example shelf is asked first. Shown before the shelf is loaded
 *  too, so the offer says what it leads to.
 *
 *  It names two shelf papers, each of which answers its half in its own
 *  text: SOSD-Net learns depth jointly with segmentation from one RGB image,
 *  EGFNet fuses a thermal image with the RGB one. A question about "these
 *  papers" in general ("how did they build on one another?") has no passage
 *  that answers it, so retrieval falls under the evidence gate and the first
 *  answer is the library-only refusal. */
export const EXAMPLE_FIRST_QUESTION = "How do SOSD-Net and EGFNet each add a second cue to RGB images for scene parsing?";

/** A paper whose text is searchable. A reference imported from a .bib or .ris
 *  file without its PDF is listed in the library but has nothing to answer
 *  from, so it must not be what the first question is about. */
export function isIndexed(doc: Pick<UserDocument, "chunk_count">): boolean {
  return (doc.chunk_count ?? 0) > 0;
}

function inCollection(doc: UserDocument, name: string): boolean {
  const paths = doc.collections?.length ? doc.collections : doc.collection ? [doc.collection] : [];
  return paths.includes(name);
}

/** Whether a library paper is this example paper, by the arXiv id its import
 *  left in the source URL or file name, or failing those by title. */
function isExamplePaper(doc: UserDocument, paper: ExamplePaper): boolean {
  if (doc.source_url?.includes(paper.arxivId)) return true;
  if (doc.file_name === examplePaperFileName(paper)) return true;
  return (doc.description ?? "").trim().toLowerCase() === paper.title.toLowerCase();
}

function paperTitle(doc: UserDocument): string {
  const raw = (doc.description || doc.file_name || "").replace(/\.pdf$/i, "").trim();
  return raw.length > 90 ? `${raw.slice(0, 88).trim()}…` : raw;
}

/**
 * Where the first question goes, or null when nothing in the reader's own
 * library is indexed yet.
 *
 * Preference order: a shared collection the reader is looking at; the example
 * shelf, asked as a collection so the answer compares papers; otherwise the
 * most recently added indexed paper, asked about on its own.
 */
export function firstQuestionState(
  documents: UserDocument[],
  shared?: { id: string; name: string },
): PendingConversationState | null {
  if (shared) {
    return pendingConversationState(
      `What are the main contributions of the papers in ${shared.name}?`,
      [`shared:${shared.id}`],
      true,
    );
  }

  const indexed = documents.filter(isIndexed);
  if (indexed.length === 0) return null;

  // The example question names two of the example papers, so it is asked only
  // when both are on the shelf. Matching the shelf's name alone would hand it
  // to anyone who called a collection of their own "Scene understanding".
  const onShelf = indexed.filter((d) => inCollection(d, EXAMPLE_COLLECTION_NAME));
  const asked = EXAMPLE_PAPERS.filter((p) => p.shortName && EXAMPLE_FIRST_QUESTION.includes(p.shortName));
  if (asked.length > 0 && asked.every((p) => onShelf.some((d) => isExamplePaper(d, p)))) {
    return pendingConversationState(
      EXAMPLE_FIRST_QUESTION,
      [EXAMPLE_COLLECTION_NAME],
      true,
    );
  }

  // A paper is the better first question when there is one: web pages are
  // asked about only in a library that holds nothing else.
  const newest = (list: UserDocument[]) => [...list].sort((a, b) => (b.created_at ?? "").localeCompare(a.created_at ?? ""))[0];
  const papers = indexed.filter((d) => !isWebPage(d));
  const latest = newest(papers.length > 0 ? papers : indexed);
  const title = paperTitle(latest);
  const web = isWebPage(latest);
  return pendingConversationState(
    web
      ? (title ? WEB_PAGE_QUESTION(title) : "What are the key points of this page?")
      : title ? `What are the main claims of "${title}", and what evidence supports them?` : "What are the main claims of this paper, and what evidence supports them?",
    [],
    true,
    [latest.id],
    title || undefined,
  );
}
