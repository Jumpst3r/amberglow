import type {
  CitationItem, CitedAnswer, MarkdownAnswer,
  ConversationData, Source, AnswerFormat, AnswerReference,
} from "../types/conversation";

// ── Citation key ──────────────────────────────────────────────

export function citationKey(sourceIndex: number, verbatimQuote: string): string {
  return `${sourceIndex}\x00${verbatimQuote}`;
}

// ── Math pre-processing ───────────────────────────────────────

export function preprocessMath(text: string): string {
  const parts = text.split(/(```[\s\S]*?```|`[^`]*?`)/g);
  return parts
    .map((part, i) => {
      if (i % 2 === 1) return part;
      let out = part.replace(/\\\[([\s\S]*?)\\\]/g, (_m, inner) => `$$${inner}$$`);
      out = out.replace(/\\\(([\s\S]*?)\\\)/g, (_m, inner) => `$${inner}$`);
      return out;
    })
    .join("");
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

export function replaceCitationsWithElements(
  md: string,
  displayNumberMap: Map<string, number>,
): string {
  return md.replace(CITATION_RE, (_, idx, quote) => {
    const key = citationKey(parseInt(idx, 10), quote);
    const num = displayNumberMap.get(key);
    if (!num) return "";
    const encodedQuote = encodeURIComponent(quote);
    return `<sup data-cite="1" data-num="${num}" data-src="${idx}" data-quote="${encodedQuote}">${num}</sup>`;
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
        citedItems.push({ sourceIndex: ref.source_index, verbatimQuote: ref.quote, displayNum: counter });
        counter++;
      }
    }
  }
  return { displayNumberMap, citedItems };
}

export function stripCiteMarkers(text: string): string {
  return text.replace(CITE_MARKER_RE, "");
}

export function replaceCiteMarkersWithElements(
  md: string,
  references: AnswerReference[],
  displayNumberMap: Map<string, number>,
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
    const encodedQuote = encodeURIComponent(ref.quote);
    return `${lead}<sup data-cite="1" data-num="${num}" data-src="${ref.source_index}" data-quote="${encodedQuote}">${num}</sup>`;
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
      parts.push(`p. ${source.page}`);
      const label = parts.join(", ");
      lines.push(item.verbatimQuote ? `[^${item.displayNum}]: ${label} — "${item.verbatimQuote}"` : `[^${item.displayNum}]: ${label}`);
    }
    lines.push("");
  }
}

export function buildMarkdownExport(
  data: ConversationData, format: AnswerFormat, mdAnswer: MarkdownAnswer | null,
  citedItems: CitationItem[],
  followUps: ConversationData[] = [], citedAnswer?: CitedAnswer | null,
): string {
  const lines: string[] = [];
  lines.push("## Query\n"); lines.push(data.query); lines.push("");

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
    lines.push("---\n"); lines.push("## Follow-up\n"); lines.push(fu.query); lines.push("");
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

/** A finished follow-up's cited passages, parsed the way its answer is shown. */
export function followUpCitations(fu: ConversationData): { sources: Source[]; citedItems: CitationItem[] } {
  const sources = fu.sources ?? [];
  if (!fu.structured_answer) return { sources, citedItems: [] };
  const format = detectAnswerFormat(fu.structured_answer);
  const cited = format === "cited" ? parseCitedAnswer(fu.structured_answer) : null;
  const md = format === "markdown" ? parseMarkdownAnswer(fu.structured_answer) : null;
  const { citedItems } = cited
    ? parseCitationsFromCitedAnswer(cited)
    : md
    ? parseCitationsFromMarkdown(md.markdown)
    : { citedItems: [] as CitationItem[] };
  return { sources, citedItems };
}
