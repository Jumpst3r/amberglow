import { createContext } from "react";
import type { Source, SourceFigure } from "../types/conversation";

/** Where the image of a paper's figure or table is served. */
export type FigureImageUrl = (docId: string, key: string) => string;

/** The reader's own papers, and those shared with them. */
export const libraryFigureUrl: FigureImageUrl = (docId, key) =>
  `/api/documents/${encodeURIComponent(docId)}/figures/${encodeURIComponent(key)}`;

/** The papers a public conversation link shows; the link is the credential. */
export const sharedFigureUrl = (token: string): FigureImageUrl => (docId, key) =>
  `/api/share/conversation/${encodeURIComponent(token)}/figure/${encodeURIComponent(docId)}/${encodeURIComponent(key)}`;

/** How the answers below it load the figures they show. */
export const FigureImageContext = createContext<FigureImageUrl>(libraryFigureUrl);

/** The figure or table numbered `n` (1-based) in an answer's sources, or
 *  null when that source is not one. */
export function figureSource(sources: Source[], n: number): (Source & { figure: SourceFigure }) | null {
  const source = sources[n - 1];
  return source?.figure ? (source as Source & { figure: SourceFigure }) : null;
}

/** A caption without the label it opens with, which is set apart. */
export function captionText(figure: Pick<SourceFigure, "label" | "caption">): string {
  const caption = figure.caption.trim();
  if (!caption.toLowerCase().startsWith(figure.label.toLowerCase())) return caption;
  return caption.slice(figure.label.length).replace(/^[\s.:|–—-]+/, "");
}

/** The start of a caption, as the text to mark in the PDF: a long caption
 *  often runs past what the page's text layer keeps together. */
export function captionHighlight(caption: string): string {
  const text = caption.trim();
  if (text.length <= 200) return text;
  return text.slice(0, text.lastIndexOf(" ", 200) > 80 ? text.lastIndexOf(" ", 200) : 200);
}

// ── Size on the page ──────────────────────────────────────────
// Images are stored at 200 dpi, so their pixels say how large they were
// printed. The scales below are answer pixels per image pixel at the default
// text size; 0.48 is the size on paper.

/** What an item is shown at when there is room: a little over print size. */
const IDEAL_SCALE = 0.58;
/** What a tall item may shrink to, to keep to MAX_HEIGHT. */
const TALL_SCALE = 0.45;
const MAX_HEIGHT = 416;
/** What the items of one part may shrink to, to stand side by side. */
const PAIR_SCALE = 0.42;
/** Below this a table's text is too small to read: it scrolls instead. */
const LEAST_SCALE = 0.33;
/** A figure this many times wider than tall is a strip, which at the width
 *  of a phone would be a line: it scrolls like a table. */
const STRIP = 3;
/** The narrowest column a caption is set in beside an image. */
const LEAST_CAPTION = 184;
/** About what a character of a caption covers, in square pixels. */
const CAPTION_CHAR_AREA = 155;

export interface FigureSize {
  /** The width it is best shown at. */
  width: number;
  /** The width it may shrink to, to stand beside another. */
  paired: number;
  /** The width it never shrinks below, 0 when it always fits the column. */
  least: number;
}

/** How large to show a figure, in pixels at the default text size (16 px);
 *  null when its size is not known. The column may still be narrower. */
export function figureSize({ kind, width, height }: Pick<SourceFigure, "kind" | "width" | "height">): FigureSize | null {
  if (!(width > 0) || !(height > 0)) return null;
  const aspect = width / height;
  const best = Math.min(width * IDEAL_SCALE, Math.max(MAX_HEIGHT * aspect, width * TALL_SCALE));
  const scrolls = kind === "table" || aspect >= STRIP;
  return {
    width: Math.round(best),
    paired: Math.round(Math.min(best, width * PAIR_SCALE)),
    least: scrolls ? Math.round(width * LEAST_SCALE) : 0,
  };
}

/** The room a caption of `chars` characters needs beside an image shown at
 *  `size`, in pixels, so that it does not run on far below it. */
export function captionRoom(chars: number, { width }: FigureSize, figure: Pick<SourceFigure, "width" | "height">): number {
  const shownHeight = (width * figure.height) / figure.width;
  return Math.round(Math.max(LEAST_CAPTION, (chars * CAPTION_CHAR_AREA) / shownHeight));
}

// ── Figures in a streamed answer ──────────────────────────────
// A streamed answer is one growing text (useStreamingConversation), so a
// part's figures take their place in it as one block, "{fig:12,14}", which the
// renderer draws and which moves and fades with the blocks around it. Saved
// answers name their figures per part and never carry these.

export const figureMarker = (figures: number[]) => `{fig:${figures.join(",")}}`;

const FIGURE_BLOCK_RE = /(?:^|\n\n)\{fig:(\d+(?:,\d+)*)\}(?=\n\n|$)/g;

/** A streamed answer's text split at its figures: runs of text and the
 *  numbers of the figures shown together, in order. */
export function splitAtFigures(md: string): Array<{ text: string } | { figures: number[] }> {
  const out: Array<{ text: string } | { figures: number[] }> = [];
  let last = 0;
  for (const m of md.matchAll(FIGURE_BLOCK_RE)) {
    const text = md.slice(last, m.index);
    if (text.trim()) out.push({ text });
    out.push({ figures: m[1].split(",").map(Number) });
    last = m.index + m[0].length;
  }
  const rest = md.slice(last);
  if (rest.trim() || out.length === 0) out.push({ text: rest });
  return out;
}
