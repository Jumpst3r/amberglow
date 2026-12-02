import type { Citation } from "../../types/library";
import type { PdfDocument, TextContent, TextItem } from "./types";

type PositionedTextItem = TextItem & {
  transform?: unknown;
  width?: unknown;
  hasEOL?: unknown;
};

interface TextLine {
  text: string;
  x: number | null;
  y: number | null;
}

export function normalizeReferenceText(value: string): string {
  return value.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, " ").replace(/\s+/g, " ").trim();
}

export function extractReferenceDoi(value: string): string {
  const match = /\b10\.\d{4,9}\/[\w.()/:;-]+/i.exec(value);
  return match?.[0].replace(/[),.;]+$/, "").toLowerCase() ?? "";
}

function itemPosition(item: PositionedTextItem): { x: number; y: number; width: number } | null {
  if (!Array.isArray(item.transform) || item.transform.length < 6) return null;
  const x = Number(item.transform[4]);
  const y = Number(item.transform[5]);
  const width = Number(item.width ?? 0);
  if (!Number.isFinite(x) || !Number.isFinite(y)) return null;
  return { x, y, width: Number.isFinite(width) ? width : 0 };
}

/** Build visual text lines while preserving pdf.js's reading order. */
function textLines(content: TextContent): TextLine[] {
  const lines: TextLine[] = [];
  let current: TextLine | null = null;
  let previousEndX: number | null = null;

  for (const rawItem of content.items) {
    if (!("str" in rawItem)) continue;
    const item = rawItem as PositionedTextItem;
    const text = item.str.trim();
    if (!text) continue;
    const position = itemPosition(item);
    const startsNewLine = !current
      || !position
      || current.y === null
      || Math.abs(position.y - current.y) > 2.5
      || (previousEndX !== null && position.x < previousEndX - 4);

    if (startsNewLine) {
      current = { text, x: position?.x ?? null, y: position?.y ?? null };
      lines.push(current);
    } else {
      const line = current as TextLine;
      line.text += `${line.text.endsWith("-") ? "" : " "}${text}`;
    }
    previousEndX = position ? position.x + position.width : null;
    if (item.hasEOL === true) current = null;
  }
  return lines;
}

function markerNumber(value: string): number | null {
  const match = /^\s*(?:\[\s*(\d{1,4})\s*\]|(\d{1,4})[.)])(?:\s|$)/.exec(value);
  const number = Number(match?.[1] ?? match?.[2]);
  return Number.isFinite(number) && number > 0 ? number : null;
}

function bracketMarker(value: string): boolean {
  return /^\s*\[\s*\d{1,4}\s*\]/.test(value);
}

export interface DestinationPoint { x: number | null; y: number | null }

export function destinationPoint(destination: unknown): DestinationPoint {
  if (!Array.isArray(destination)) return { x: null, y: null };
  const modeValue = destination[1];
  const mode = typeof modeValue === "object" && modeValue && "name" in modeValue
    ? String((modeValue as { name: unknown }).name)
    : "";
  const finite = (value: unknown): number | null => {
    if (value === null || value === undefined) return null;
    const number = Number(value);
    return Number.isFinite(number) ? number : null;
  };
  if (mode === "XYZ") return { x: finite(destination[2]), y: finite(destination[3]) };
  if (mode === "FitH" || mode === "FitBH") return { x: null, y: finite(destination[2]) };
  if (mode === "FitR") return { x: finite(destination[2]), y: finite(destination[5]) };
  return { x: null, y: null };
}

function joinLines(parts: string[]): string {
  let out = "";
  for (const part of parts) {
    if (!out) { out = part; continue; }
    // A word broken across lines ("trans-" / "former") is one word again.
    if (/[a-z]-$/.test(out) && /^[a-z]/.test(part)) out = out.slice(0, -1) + part;
    else out += ` ${part}`;
  }
  return out;
}

/** The lines of one bibliography entry, starting at `start`. */
function referenceBlock(lines: TextLine[], start: number): string {
  const first = lines[start];
  const block: string[] = [first.text];
  const second = lines[start + 1];
  // Author-year bibliographies are usually set with a hanging indent: every
  // line after the first sits further right, so a line back at the first
  // line's x is the next entry.
  const hanging = markerNumber(first.text) === null
    && first.x !== null && second?.x != null && second.x > first.x + 3;
  let previousY = first.y;
  let firstGap: number | null = null;
  for (let index = start + 1; index < lines.length && block.length < 10; index += 1) {
    const line = lines[index];
    if (markerNumber(line.text) !== null) break;
    if (previousY !== null && line.y !== null) {
      const gap = previousY - line.y;
      // Moving up the page is a new column; a big drop is the next block.
      if (gap < -2 || gap > 28) break;
      if (gap > 2) {
        if (firstGap === null) firstGap = gap;
        else if (gap > firstGap * 1.45 + 0.5) break;
      }
    }
    if (first.x !== null && line.x !== null) {
      if (hanging && Math.abs(line.x - first.x) < 1.5) break;
      if (line.x < first.x - 8) break;
    }
    block.push(line.text);
    if (line.y !== null) previousY = line.y;
  }
  return joinLines(block).replace(/^\s*(?:\[\s*\d+\s*\]|\d+[.)])\s*/, "").replace(/\s+/g, " ").trim();
}

/** The line a destination points at: the nearest line at or just below it, in its column. */
function lineAtDestination(lines: TextLine[], point: DestinationPoint): number {
  if (point.y === null) return -1;
  let best = -1;
  let bestScore = Number.POSITIVE_INFINITY;
  for (let index = 0; index < lines.length; index += 1) {
    const line = lines[index];
    if (line.y === null) continue;
    // PDF y grows upwards and a link target sits at (or a little above) the
    // top of the line it names: a line above the target belongs to the
    // previous entry, so it never wins on being closer.
    const below = point.y - line.y;
    if (below < -3 || below > 60) continue;
    let score = Math.max(0, below);
    if (point.x !== null && line.x !== null) {
      // The other column of a two-column bibliography starts far to the left.
      if (line.x < point.x - 20) continue;
      score += Math.abs(line.x - point.x) * 0.5;
    }
    if (score < bestScore) { bestScore = score; best = index; }
  }
  return best;
}

/** Extract the bibliography entry targeted by an internal PDF link. */
export function referenceTextAtDestination(content: TextContent, destination: unknown, citationNumber: number | null): string {
  return referenceTextInLines(textLines(content), destinationPoint(destination), citationNumber);
}

function referenceTextInLines(lines: TextLine[], point: DestinationPoint, citationNumber: number | null): string {
  if (lines.length === 0) return "";

  // Numbered bibliographies give us a stronger signal than coordinates: many
  // publishers point every link at the top of the references page. A page can
  // also carry an unrelated "3." (a list in the body above the references),
  // so prefer the bracket style the bibliography uses and, among equals, the
  // candidate nearest the destination.
  if (citationNumber) {
    const candidates = lines
      .map((line, index) => ({ line, index }))
      .filter(({ line }) => markerNumber(line.text) === citationNumber);
    if (candidates.length > 0) {
      const usesBrackets = lines.some((line) => bracketMarker(line.text));
      const styled = usesBrackets ? candidates.filter(({ line }) => bracketMarker(line.text)) : candidates;
      const pool = styled.length > 0 ? styled : candidates;
      const distance = ({ line }: { line: TextLine }) => point.y !== null && line.y !== null ? Math.abs(point.y - line.y) : 0;
      const chosen = pool.reduce((a, b) => (distance(b) < distance(a) ? b : a));
      return referenceBlock(lines, chosen.index);
    }
  }

  const index = lineAtDestination(lines, point);
  return index >= 0 ? referenceBlock(lines, index) : "";
}

function tokenOverlap(reference: string, title: string): number {
  const referenceTokens = new Set(normalizeReferenceText(reference).split(" ").filter((token) => token.length > 2));
  const titleTokens = normalizeReferenceText(title).split(" ").filter((token) => token.length > 2);
  if (titleTokens.length < 3) return 0;
  const matches = titleTokens.filter((token) => referenceTokens.has(token)).length;
  return matches / titleTokens.length;
}

/** Match metadata to one extracted bibliography entry, independent of API row order. */
export function citationForReferenceText(reference: string, citations: Citation[]): Citation | null {
  const normalizedReference = normalizeReferenceText(reference);
  if (!normalizedReference) return null;
  const doi = extractReferenceDoi(reference);
  let best: Citation | null = null;
  let bestScore = 0;
  for (const citation of citations) {
    if (doi && citation.reference_doi.toLowerCase() === doi) return citation;
    const title = normalizeReferenceText(citation.parsed_title);
    if (title.length >= 14 && normalizedReference.includes(title)) {
      const score = 2 + title.length / 1000;
      if (score > bestScore) { best = citation; bestScore = score; }
      continue;
    }
    const overlap = tokenOverlap(reference, citation.parsed_title);
    if (overlap >= 0.72 && overlap > bestScore) { best = citation; bestScore = overlap; }
  }
  return best;
}

// ── Telling a citation from a jump to a figure, section or equation ─────

/** Named destinations that LaTeX (hyperref) and the big publishers give bibliography entries. */
const REFERENCE_DEST_NAME = /^(?:cite[.:]|bib(?:item)?[._:-]?\w|bb\d|cr\d|ref[._:-]?\d|r\d+$|b\d+$|reference)/i;
/** …and everything else they link to. */
const NAVIGATION_DEST_NAME = /^(?:fig|tab|sec|sub|ams|proof|para|chap|part|app|eq|amsmath|page|item|hfootnote|footnote|fn|thm|theorem|lem|def|cor|prop|rem|example|alg|lstlisting|listing|doc-start|outline|[sftea]\d{2,})/i;
/** The words a link to anything but a reference starts with. */
const NAVIGATION_SOURCE_TEXT = /^\W*(?:fig(?:ure)?s?|tab(?:le)?s?|sec(?:tion)?s?|§|eqs?\b|equations?|app(?:endix|endices)?\b|chap(?:ter)?s?|alg(?:orithm)?s?|thm|theorems?|lemmas?|def(?:inition)?s?|prop(?:osition)?s?|cor(?:ollary)?|footnotes?|listings?|pages?\b|p\.\s*\d)/i;
const REFERENCES_HEADING = /^(?:[0-9ivx]+\.?|[a-z]\.)?(?:references?|bibliography|literaturecited|citedliterature|workscited|referencesandnotes|notesandreferences|literatur|références|referencias)$/i;
const AFTER_REFERENCES_HEADING = /^(?:[0-9ivx]+\.?|[a-z]\.?)?(?:appendix|appendices|supplementary|supplemental|acknowledg)/i;
const NON_ENTRY_START = /^\W*(?:fig(?:ure)?|tab(?:le)?|algorithm|listing|theorem|lemma|proof|definition|equation|appendix)\b/i;

/** Text that reads like a bibliography entry rather than a caption or body text. */
export function looksLikeReferenceEntry(text: string): boolean {
  const compact = text.trim();
  if (compact.length < 20 || NON_ENTRY_START.test(compact)) return false;
  return /\b(?:1[6-9]|20)\d{2}[a-z]?\b/.test(compact)
    || /\bet al\b/i.test(compact)
    || /\b10\.\d{4,9}\//.test(compact)
    || /\b(?:arxiv|proceedings|proc\.|journal|conference|vol\.|pp\.)/i.test(compact);
}

export type ReferenceLinkSignal = "reference" | "navigation" | "unknown";

/** What a link's named destination ("cite.vaswani2017", "figure.3") says it points at. */
export function classifyDestinationName(name: string | null | undefined): ReferenceLinkSignal {
  if (!name) return "unknown";
  if (REFERENCE_DEST_NAME.test(name)) return "reference";
  if (NAVIGATION_DEST_NAME.test(name)) return "navigation";
  return "unknown";
}

/** What the visible text of a link ("Figure 3", "[12]") says it points at. */
export function classifySourceText(text: string): ReferenceLinkSignal {
  const compact = text.replace(/\s+/g, " ").trim();
  if (!compact) return "unknown";
  if (NAVIGATION_SOURCE_TEXT.test(compact)) return "navigation";
  if (/^\[?\s*\d{1,4}(?:\s*[,–-]\s*\d{1,4})*\s*\]?$/.test(compact) && !/^\(/.test(compact)) return "reference";
  if (/\b(?:1[6-9]|20)\d{2}[a-z]?\b/.test(compact) || /\bet al\b/i.test(compact)) return "reference";
  return "unknown";
}

/** The citation number a link's visible text names: "4" in "[3, 4]" when only 4 is linked. */
export function citationNumberFromText(text: string): number | null {
  const compact = text.replace(/\s+/g, " ").trim();
  if (!compact || /\b(?:1[6-9]|20)\d{2}\b/.test(compact)) return null;
  const match = /\d{1,3}/.exec(compact);
  return match ? Number(match[0]) : null;
}

function normalizedHeading(text: string): string {
  return text.toLowerCase().replace(/[^\p{L}\p{N}.]+/gu, "").replace(/\.$/, "");
}

const pageLineCache = new WeakMap<object, Map<number, Promise<TextLine[]>>>();

function pageLines(pdf: PdfDocument, pageNumber: number): Promise<TextLine[]> {
  let cache = pageLineCache.get(pdf);
  if (!cache) { cache = new Map(); pageLineCache.set(pdf, cache); }
  let lines = cache.get(pageNumber);
  if (!lines) {
    lines = pdf.getPage(pageNumber)
      .then((page) => page.getTextContent())
      .then((content) => textLines(content as TextContent));
    // A failed read is retried on the next click rather than remembered.
    lines.catch(() => cache.delete(pageNumber));
    cache.set(pageNumber, lines);
  }
  return lines;
}

/** How far back from a destination to look for the bibliography's heading. */
const HEADING_LOOKBACK_PAGES = 30;

/**
 * Whether a destination lies inside the bibliography: below a "References"
 * heading, with no appendix heading in between.
 */
async function bibliographyContext(pdf: PdfDocument, pageNumber: number, point: DestinationPoint): Promise<"inside" | "outside" | "unknown"> {
  const first = Math.max(1, pageNumber - HEADING_LOOKBACK_PAGES);
  for (let page = pageNumber; page >= first; page -= 1) {
    const lines = await pageLines(pdf, page);
    for (let index = lines.length - 1; index >= 0; index -= 1) {
      const line = lines[index];
      if (page === pageNumber && point.y !== null && line.y !== null && line.y < point.y - 3) continue;
      const heading = normalizedHeading(line.text);
      if (heading.length > 40) continue;
      if (REFERENCES_HEADING.test(heading)) return "inside";
      if (AFTER_REFERENCES_HEADING.test(heading) && line.text.length < 60) return "outside";
    }
  }
  return "unknown";
}

export interface InternalLinkInput {
  /** 1-based page the link leads to. */
  pageNumber: number;
  /** The explicit destination array pdf.js resolved. */
  dest: unknown;
  /** The named destination, when the link has one. */
  destName?: string | null;
  /** The page the link was clicked on, 1-based. */
  sourcePageNumber?: number | null;
  /** The text the link's rectangle covers. */
  sourceText?: string;
  citationNumber?: number | null;
}

export type InternalLinkTarget =
  | { kind: "reference"; rawReference: string }
  | { kind: "navigate" };

/**
 * Decide whether an internal link is a citation (open the reference card) or
 * an ordinary jump (to a figure, a section, an equation, a footnote), and for
 * a citation read the bibliography entry it points at.
 */
export async function resolveInternalLink(pdf: PdfDocument, input: InternalLinkInput): Promise<InternalLinkTarget> {
  const byName = classifyDestinationName(input.destName);
  const bySource = classifySourceText(input.sourceText ?? "");
  if (byName === "navigation" || (byName === "unknown" && bySource === "navigation")) return { kind: "navigate" };

  let lines: TextLine[];
  try {
    lines = await pageLines(pdf, input.pageNumber);
  } catch {
    return { kind: "navigate" };
  }
  const point = destinationPoint(input.dest);
  const rawReference = referenceTextInLines(lines, point, input.citationNumber ?? null);
  if (!rawReference) return byName === "reference" ? { kind: "reference", rawReference: "" } : { kind: "navigate" };
  if (byName === "reference") return { kind: "reference", rawReference };

  // A link to somewhere on the same page is a footnote or a nearby float.
  if (input.sourcePageNumber && input.sourcePageNumber === input.pageNumber && bySource !== "reference") return { kind: "navigate" };
  if (NON_ENTRY_START.test(rawReference)) return { kind: "navigate" };

  const context = await bibliographyContext(pdf, input.pageNumber, point).catch(() => "unknown" as const);
  if (context === "outside") return { kind: "navigate" };
  if (context === "inside") return looksLikeReferenceEntry(rawReference) || bySource === "reference"
    ? { kind: "reference", rawReference }
    : { kind: "navigate" };
  return bySource === "reference" && looksLikeReferenceEntry(rawReference)
    ? { kind: "reference", rawReference }
    : { kind: "navigate" };
}
