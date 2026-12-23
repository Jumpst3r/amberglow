import type {
  AskAbout, CitationItem, CitedAnswer, MarkdownAnswer,
  ConversationData, Source, AnswerFormat, AnswerReference,
} from "../types/conversation";
import { captionText, figureSource } from "../lib/figures";

// ── Citation key ──────────────────────────────────────────────

export function citationKey(sourceIndex: number, verbatimQuote: string): string {
  return `${sourceIndex}\x00${verbatimQuote}`;
}

// ── Citation page ─────────────────────────────────────────────

/** The page a citation shows and opens: the page its quote is on, as the
 *  server found it, or else the cited passage's own page. Every view of a
 *  citation (its mark and preview, the reference list, the PDF it opens, the
 *  export) reads its page here, so they cannot disagree. */
export function citationPage(source: Pick<Source, "page">, page?: number): number {
  return typeof page === "number" && Number.isSafeInteger(page) && page > 0 ? page : source.page;
}

/** The server's page for each of an answer's quotes, by citationKey. */
export function citationPages(refs: Iterable<{ source_index: number; quote: string; page?: number }>): Map<string, number> {
  const pages = new Map<string, number>();
  for (const ref of refs) {
    if (ref.page && ref.page > 0) pages.set(citationKey(ref.source_index, ref.quote), ref.page);
  }
  return pages;
}

// ── Markdown citation regex ───────────────────────────────────

const CITATION_RE = /\[\^(\d+)\s*\|\s*(.*?)\]/g;
export const CITE_MARKER_RE = /\{cite:(\d+)\}/g;
// A marker together with the spaces in front of it. The model writes
// "where {cite:0}." but a citation mark belongs against the word it supports
// ("where¹."), not floating a space away from it. Only horizontal space is
// taken, so a marker that opens a line keeps its line.
const CITE_MARKER_WITH_SPACE_RE = /[ \t]*\{cite:(\d+)\}/g;

// ── Markdown answer parsing ───────────────────────────────────

export function parseCitationsFromMarkdown(md: string): {
  displayNumberMap: Map<string, number>;
  citedItems: CitationItem[];
} {
  const displayNumberMap = new Map<string, number>();
  const citedItems: CitationItem[] = [];
  let counter = 1;
  for (const match of md.matchAll(CITATION_RE)) {
    const sourceIndex = parseInt(match[1], 10);
    const quote = match[2];
    const key = citationKey(sourceIndex, quote);
    if (!displayNumberMap.has(key)) {
      displayNumberMap.set(key, counter);
      citedItems.push({ sourceIndex, verbatimQuote: quote, displayNum: counter });
      counter++;
    }
  }
  return { displayNumberMap, citedItems };
}

// ── Citation elements ─────────────────────────────────────────
// The renderer turns citation markers into <sup> elements in the markdown it
// hands to the HTML parser. Each carries the render's nonce, so the renderer
// can tell the citations it made from HTML the answer text itself contains
// (see AnswerRenderer's rehypeOwnHtmlOnly), which never becomes a citation.

/** A random token for one render; hex only, so it is safe in a pattern. */
export function makeRenderNonce(): string {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** The opening tag of a citation the renderer made, for one render's nonce. */
export function ownCitationTagRe(nonce: string): RegExp {
  return new RegExp(`^<sup data-cite="1" data-nonce="${nonce}" data-num="\\d+" data-src="\\d+" data-quote="[^"<>]*">$`);
}

/** The citation element for display number `num`, or "" for a malformed one. */
export function citationSupHtml(num: number, sourceIndex: unknown, quote: unknown, nonce: string): string {
  const src = typeof sourceIndex === "number" ? sourceIndex : parseInt(String(sourceIndex), 10);
  if (!Number.isSafeInteger(num) || num < 1 || !Number.isSafeInteger(src) || src < 0) return "";
  let encodedQuote: string;
  try {
    encodedQuote = encodeURIComponent(String(quote ?? ""));
  } catch {
    return ""; // a lone surrogate cannot be encoded
  }
  return `<sup data-cite="1" data-nonce="${nonce}" data-num="${num}" data-src="${src}" data-quote="${encodedQuote}">${num}</sup>`;
}

export function replaceCitationsWithElements(
  md: string,
  displayNumberMap: Map<string, number>,
  nonce: string,
): string {
  return md.replace(CITATION_RE, (_, idx, quote) => {
    const key = citationKey(parseInt(idx, 10), quote);
    const num = displayNumberMap.get(key);
    if (!num) return "";
    return citationSupHtml(num, idx, quote, nonce);
  });
}

// ── Cited answer parsing ──────────────────────────────────────

export function parseCitedAnswer(raw: string): CitedAnswer | null {
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw);
    if ("parts" in parsed) return parsed as CitedAnswer;
  } catch { /* not valid JSON */ }
  return null;
}

export function parseCitationsFromCitedAnswer(answer: CitedAnswer): {
  displayNumberMap: Map<string, number>;
  citedItems: CitationItem[];
} {
  const displayNumberMap = new Map<string, number>();
  const citedItems: CitationItem[] = [];
  let counter = 1;
  for (const part of answer.parts) {
    for (const ref of part.references) {
      const key = citationKey(ref.source_index, ref.quote);
      if (!displayNumberMap.has(key)) {
        displayNumberMap.set(key, counter);
        citedItems.push({ sourceIndex: ref.source_index, verbatimQuote: ref.quote, displayNum: counter, page: ref.page });
        counter++;
      }
    }
  }
  return { displayNumberMap, citedItems };
}

export function stripCiteMarkers(text: string): string {
  return text.replace(CITE_MARKER_RE, "");
}

/** Text with its `[^N|quote]` citation markers removed. */
export function stripCitations(text: string): string {
  return text.replace(CITATION_RE, "");
}

export function replaceCiteMarkersWithElements(
  md: string,
  references: AnswerReference[],
  displayNumberMap: Map<string, number>,
  nonce: string,
): string {
  return md.replace(CITE_MARKER_WITH_SPACE_RE, (whole: string, nStr: string, offset: number) => {
    // At the very start of a line, keep the marker's own position.
    const atLineStart = offset === 0 || md[offset - 1] === "\n";
    const lead = atLineStart ? whole.slice(0, whole.indexOf("{")) : "";
    const n = parseInt(nStr, 10);
    if (n < 0 || n >= references.length) return "";
    const ref = references[n];
    const key = citationKey(ref.source_index, ref.quote);
    const num = displayNumberMap.get(key);
    if (!num) return "";
    const sup = citationSupHtml(num, ref.source_index, ref.quote, nonce);
    return sup ? `${lead}${sup}` : "";
  });
}

// ── Answer format detection ───────────────────────────────────

export function detectAnswerFormat(raw: string): AnswerFormat {
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw);
    if ("parts" in parsed) return "cited";
    if ("markdown" in parsed) return "markdown";
  } catch { /* not valid JSON */ }
  return null;
}

export function parseMarkdownAnswer(raw: string): MarkdownAnswer | null {
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw);
    if ("markdown" in parsed) return parsed as MarkdownAnswer;
  } catch { /* not valid JSON */ }
  return null;
}

// ── Export to Markdown ────────────────────────────────────────

function appendFootnotes(lines: string[], citedItems: CitationItem[], sources: Source[]): void {
  if (citedItems.length > 0 && sources.length > 0) {
    lines.push("---\n");
    for (const item of citedItems) {
      const source = sources[item.sourceIndex - 1];
      if (!source) continue;
      const parts: string[] = [];
      if (source.authors) parts.push(source.authors);
      if (source.description) parts.push(source.description);
      if (source.version) parts.push(source.version);
      parts.push(`p. ${citationPage(source, item.page)}`);
      const label = parts.join(", ");
      lines.push(item.verbatimQuote ? `[^${item.displayNum}]: ${label} — "${item.verbatimQuote}"` : `[^${item.displayNum}]: ${label}`);
    }
    lines.push("");
  }
}

/** The figures and tables a part shows, as quoted lines: an export is text,
 *  and an image in it would need the reader's sign-in to load. */
function appendFigures(lines: string[], figures: number[] | undefined, sources: Source[]): void {
  for (const n of figures ?? []) {
    const source = figureSource(sources, n);
    if (!source) continue;
    const caption = captionText(source.figure);
    lines.push(`> **${source.figure.label}** (${source.description || source.file_name}, p. ${source.page})${caption ? `: ${caption}` : ""}`);
    lines.push("");
  }
}

/** What a question was asked about, as a quote above it. */
function appendAbout(lines: string[], about: AskAbout | undefined): void {
  const text = about?.figure ? [about.label, about.paper].filter(Boolean).join(", ") : about?.text;
  if (text) lines.push(`> ${text.replace(/\n+/g, "\n> ")}\n`);
}

export function buildMarkdownExport(
  data: ConversationData, format: AnswerFormat, mdAnswer: MarkdownAnswer | null,
  citedItems: CitationItem[],
  followUps: ConversationData[] = [], citedAnswer?: CitedAnswer | null,
): string {
  const lines: string[] = [];
  lines.push("## Query\n"); appendAbout(lines, data.about); lines.push(data.query); lines.push("");

  if (format === "cited" && citedAnswer) {
    if (citedAnswer.tldr) { lines.push(`> **TL;DR** ${citedAnswer.tldr}`); lines.push(""); }
    lines.push("## Answer\n");
    for (const part of citedAnswer.parts) {
      let body = part.markdown;
      body = body.replace(CITE_MARKER_RE, (_, nStr) => {
        const n = parseInt(nStr, 10);
        if (n < 0 || n >= part.references.length) return "";
        const ref = part.references[n];
        const key = citationKey(ref.source_index, ref.quote);
        const item = citedItems.find((ci) => citationKey(ci.sourceIndex, ci.verbatimQuote) === key);
        return item ? `[^${item.displayNum}]` : "";
      });
      lines.push(body); lines.push("");
      appendFigures(lines, part.figures, data.sources ?? []);
    }
  } else if (format === "markdown" && mdAnswer) {
    if (mdAnswer.tldr) { lines.push(`> **TL;DR** ${mdAnswer.tldr}`); lines.push(""); }
    lines.push("## Answer\n");
    const body = mdAnswer.markdown.replace(CITATION_RE, (_, idx, quote) => {
      const key = citationKey(parseInt(idx, 10), quote);
      const item = citedItems.find((ci) => citationKey(ci.sourceIndex, ci.verbatimQuote) === key);
      return item ? `[^${item.displayNum}]` : "";
    });
    lines.push(body); lines.push("");
  }

  appendFootnotes(lines, citedItems, data.sources ?? []);

  for (const fu of followUps) {
    lines.push("---\n"); lines.push("## Follow-up\n"); appendAbout(lines, fu.about); lines.push(fu.query); lines.push("");
    const fuFmt = fu.structured_answer ? detectAnswerFormat(fu.structured_answer) : null;
    const fuCitedAns = fu.structured_answer ? parseCitedAnswer(fu.structured_answer) : null;
    const fuMd = fu.structured_answer ? parseMarkdownAnswer(fu.structured_answer) : null;
    const fuSrcs = fu.sources ?? [];

    // A follow-up continues the conversation; like the page, the export
    // gives it no summary of its own.
    if (fuFmt === "cited" && fuCitedAns) {
      lines.push("## Answer\n");
      const { citedItems: fuCI } = parseCitationsFromCitedAnswer(fuCitedAns);
      for (const part of fuCitedAns.parts) {
        let body = part.markdown;
        body = body.replace(CITE_MARKER_RE, (_, nStr) => {
          const n = parseInt(nStr, 10);
          if (n < 0 || n >= part.references.length) return "";
          const ref = part.references[n];
          const key = citationKey(ref.source_index, ref.quote);
          const item = fuCI.find((ci) => citationKey(ci.sourceIndex, ci.verbatimQuote) === key);
          return item ? `[^${item.displayNum}]` : "";
        });
        lines.push(body); lines.push("");
        appendFigures(lines, part.figures, fuSrcs);
      }
      appendFootnotes(lines, fuCI, fuSrcs);
    } else if (fuFmt === "markdown" && fuMd) {
      lines.push("## Answer\n");
      const { citedItems: fuCI } = parseCitationsFromMarkdown(fuMd.markdown);
      const body = fuMd.markdown.replace(CITATION_RE, (_, idx, quote) => {
        const key = citationKey(parseInt(idx, 10), quote);
        const item = fuCI.find((ci) => citationKey(ci.sourceIndex, ci.verbatimQuote) === key);
        return item ? `[^${item.displayNum}]` : "";
      });
      lines.push(body); lines.push("");
      appendFootnotes(lines, fuCI, fuSrcs);
    } else if (fu.answer) {
      lines.push("## Answer\n"); lines.push(fu.answer); lines.push("");
    }
  }

  return lines.join("\n");
}

export function downloadMarkdown(content: string, filename: string) {
  const blob = new Blob([content], { type: "text/markdown;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url; a.download = filename;
  document.body.appendChild(a); a.click();
  document.body.removeChild(a); URL.revokeObjectURL(url);
}

// ── Shared (read-only) reference list ─────────────────────────

/** The references a shared conversation lists under its answer: the answer's
 *  own citations, numbered as its superscripts are (numbering every retrieved
 *  passage 1…N would put a different paper under the number a reader clicked).
 *  Only an answer with no parsed citations (an older, plain one) falls back to
 *  listing its sources in rank order. */
export function sharedReferenceItems(citedItems: CitationItem[], sources: Source[]): CitationItem[] {
  if (citedItems.length > 0) return citedItems;
  return sources.map((source, index) => ({
    sourceIndex: index + 1,
    verbatimQuote: source.text || "",
    displayNum: index + 1,
  }));
}

/** The passages a saved answer cites, in the order it cites them. */
export function citedItemsOf(structuredAnswer: string | undefined): CitationItem[] {
  if (!structuredAnswer) return [];
  if (detectAnswerFormat(structuredAnswer) === "cited") {
    const parsed = parseCitedAnswer(structuredAnswer);
    return parsed ? parseCitationsFromCitedAnswer(parsed).citedItems : [];
  }
  const parsed = parseMarkdownAnswer(structuredAnswer);
  return parsed ? parseCitationsFromMarkdown(parsed.markdown).citedItems : [];
}
