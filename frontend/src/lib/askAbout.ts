import { createContext } from "react";
import type { AskAbout, Source, SourceFigure } from "../types/conversation";

/** Points the composer at something in an answer; null where nothing can be
 *  asked (a shared page, no AI credits left). */
export const AskAboutContext = createContext<((about: AskAbout) => void) | null>(null);

/** The server keeps this much of a passage (backend about.go). */
const MAX_PASSAGE = 1200;

/** Elements that end a line of text when copied. */
const BLOCKS = "p, li, tr, h1, h2, h3, h4, h5, h6, blockquote, pre";

export function aboutFigure(source: Source & { figure: SourceFigure }): AskAbout {
  const { figure } = source;
  return {
    doc_id: source.doc_id,
    figure: figure.key,
    kind: figure.kind,
    label: figure.label,
    paper: source.description || source.file_name,
  };
}

/** What is sent to the server, which looks the rest up itself. */
export function aboutRequest(about: AskAbout) {
  return about.figure
    ? { doc_id: about.doc_id, figure: about.figure }
    : { text: about.text, conversation_id: about.conversation_id };
}

/** What it is, in a few words: "Figure 2", "this passage". */
export function aboutName(about: AskAbout): string {
  return about.figure ? about.label || "this figure" : "this passage";
}

/**
 * The text of a piece of an answer as it was written: without citation
 * numbers, controls and figures, and with formulas as TeX rather than the
 * characters they are drawn with.
 */
export function passageText(piece: DocumentFragment): string {
  piece.querySelectorAll("sup.citation-ref, button, svg, figure, .answer-figures").forEach((el) => el.remove());
  piece.querySelectorAll(".katex").forEach((el) => {
    const tex = el.querySelector("annotation")?.textContent;
    el.querySelectorAll(".katex-mathml").forEach((m) => m.remove());
    el.replaceWith(tex ? `$${tex.trim()}$` : el.textContent ?? "");
  });
  piece.querySelectorAll("td, th").forEach((el) => el.append(" "));
  piece.querySelectorAll(BLOCKS).forEach((el) => el.append("\n"));
  const text = (piece.textContent ?? "")
    .split("\n")
    .map((line) => line.replace(/\s+/g, " ").replace(/ ([.,;:])/g, "$1").trim())
    .filter(Boolean)
    .join("\n");
  return text.length <= MAX_PASSAGE ? text : `${text.slice(0, MAX_PASSAGE - 1).trimEnd()}…`;
}

const WORD = /[\p{L}\p{N}]/u;

/** The range with the words it starts or ends inside of taken whole. */
function wholeWords(range: Range): Range {
  const out = range.cloneRange();
  const { startContainer: from, endContainer: to } = range;
  if (from instanceof Text) {
    let i = range.startOffset;
    while (i > 0 && WORD.test(from.data[i] ?? "") && WORD.test(from.data[i - 1])) i--;
    out.setStart(from, i);
  }
  if (to instanceof Text) {
    let i = range.endOffset;
    while (i > 0 && i < to.data.length && WORD.test(to.data[i - 1]) && WORD.test(to.data[i])) i++;
    out.setEnd(to, i);
  }
  return out;
}

/** The passage selected in a saved answer under `root`, or null. */
export function selectedPassage(root: HTMLElement, selection: Selection | null): { about: AskAbout; range: Range } | null {
  if (!selection || selection.isCollapsed || selection.rangeCount === 0) return null;
  const range = selection.getRangeAt(0);
  const node = range.commonAncestorContainer;
  const answer = (node instanceof Element ? node : node.parentElement)?.closest<HTMLElement>(".answer-text[data-conversation]");
  if (!answer || !root.contains(answer)) return null;
  const text = passageText(wholeWords(range).cloneContents());
  // A stray letter or a dash is a slip of the pointer.
  if (!/[\p{L}\p{N}]{2}/u.test(text)) return null;
  return { about: { text, conversation_id: answer.dataset.conversation }, range };
}
