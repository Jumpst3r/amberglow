/* eslint-disable react-refresh/only-export-components */
import { Fragment, type ReactNode, type ComponentPropsWithoutRef } from "react";
import RichText, { normalizeModelMarkdown, type RichTextProps } from "../RichText";
import rehypeRaw from "rehype-raw";
import rehypeSanitize, { defaultSchema } from "rehype-sanitize";
import { answerPre } from "./AnswerPre";
import AnswerFigures from "./AnswerFigure";
import AnswerLink from "./AnswerLink";
import { captionHighlight, figureSource, splitAtFigures } from "../../lib/figures";
import { splitForFade, type AnswerFade } from "../../hooks/useSmoothAnswer";
import { splitFencedCode } from "../../lib/mathDelimiters";
import {
  citationKey,
  citationPage,
  citationPages,
  citationSupHtml,
  makeRenderNonce,
  ownCitationTagRe,
  CITE_MARKER_RE,
  replaceCitationsWithElements,
  replaceCiteMarkersWithElements,
  stripCitations,
  stripCiteMarkers,
} from "../../utils/citationHelpers";
import type {
  SupComponentProps,
  Source,
  CitedAnswer,
  ActivePdf,
} from "../../types/conversation";

/** A click on a citation mark: the cited source (0-based), its quote, and
 *  the page the quote is on when the answer says (else the source's page). */
export type CiteClick = (zeroBasedIndex: number, verbatimQuote: string, page?: number) => void;

// ── HTML in the answer ──────────────────────────────────────
// Answer text comes from the model, or from an MCP client on a shared page,
// so HTML written into it is never trusted. Only the elements the renderer
// injects itself (citation sups and the streaming cursor, tagged with the
// render's nonce) are parsed as HTML, plus a few bare formatting tags models
// write (<br> in a table cell); any other HTML shows as the text it is.

interface RawNode {
  type: string;
  value?: string;
  children?: RawNode[];
}

const BARE_TAG_RE = /^<\/?(?:br|sub|sup|b|i|em|strong|kbd|u|s|del|ins|mark|small)\s*\/?>$/i;
const CLOSING_TAG_RE = /^<\/(?:sup|span)\s*>$/i;

function streamingCursorHtml(nonce: string): string {
  return `<span class="streaming-cursor" data-nonce="${nonce}"></span>`;
}

/** Runs before rehype-raw: raw HTML the renderer did not make becomes text. */
export function rehypeOwnHtmlOnly(nonce: string) {
  const ownCitation = ownCitationTagRe(nonce);
  const cursor = streamingCursorHtml(nonce);
  const cursorOpen = cursor.slice(0, cursor.indexOf("</span>"));
  const allowed = (v: string) =>
    ownCitation.test(v) || v === cursor || v === cursorOpen || BARE_TAG_RE.test(v) || CLOSING_TAG_RE.test(v);
  const walk = (node: RawNode) => {
    if (node.type === "raw" && !allowed(node.value ?? "")) node.type = "text";
    node.children?.forEach(walk);
  };
  return (tree: RawNode) => walk(tree);
}

// ── Sanitize schema ─────────────────────────────────────────
// Allow only the specific HTML elements we inject (citation sups and streaming
// cursor), plus intermediate math nodes (remark-math creates code elements with
// language-math class that rehype-katex then transforms). No images: an answer
// has no use for one, and its URL would be fetched with the reader's cookies.
export const sanitizeSchema = {
  ...defaultSchema,
  tagNames: [...(defaultSchema.tagNames || []).filter((t) => t !== "img"), "sup", "span"],
  attributes: {
    ...Object.fromEntries(Object.entries(defaultSchema.attributes ?? {}).filter(([tag]) => tag !== "img")),
    sup: ["dataCite", "dataNum", "dataSrc", "dataQuote"],
    span: [["className", "streaming-cursor"]],
    code: [
      ...(defaultSchema.attributes?.code || []),
      ["className", "language-math", "math-inline", "math-display"],
    ],
  },
};

/**
 * Tables scroll inside their own wrapper, so the <table> itself can keep
 * `display: table` and stretch its columns across the measure.
 */
function AnswerTable({
  // eslint-disable-next-line @typescript-eslint/no-unused-vars
  node,
  ...props
}: ComponentPropsWithoutRef<"table"> & { node?: unknown }) {
  return (
    <div className="answer-table" role="region" aria-label="Table" tabIndex={0}>
      <table {...props} />
    </div>
  );
}

// ── Citation marks that follow a figure ─────────────────────
interface HastNode {
  type: string;
  tagName?: string;
  value?: string;
  properties?: Record<string, unknown>;
  children?: HastNode[];
}

function isCitationSup(n: HastNode | undefined): boolean {
  return !!n && n.type === "element" && n.tagName === "sup" && n.properties?.dataCite != null;
}

function endsInFigure(n: HastNode | undefined): boolean {
  if (!n) return false;
  if (n.type === "text") return /\d$/.test(n.value ?? "");
  if (n.type !== "element") return false;
  const cls = n.properties?.className;
  return Array.isArray(cls) && cls.includes("katex");
}

/**
 * A citation number raised right after a number or a formula reads as an
 * exponent: "d_v = 64" cited as 2 shows "64²". This marks those citations so
 * they render bracketed ("64 [2]"), which no reader takes for a power. Runs
 * after KaTeX, so a formula is already the `katex` span it will be on screen.
 * A run of adjacent citations is marked together, so one set reads alike.
 */
function rehypeMarkCitationsAfterFigures() {
  const walk = (node: HastNode) => {
    const kids = node.children;
    if (!kids) return;
    let marking = false;
    for (let i = 0; i < kids.length; i++) {
      const child = kids[i];
      if (isCitationSup(child)) {
        marking = marking ? isCitationSup(kids[i - 1]) : endsInFigure(kids[i - 1]);
        if (marking) child.properties = { ...child.properties, dataAfterFigure: "1" };
      } else {
        marking = false;
        walk(child);
      }
    }
  };
  return (tree: HastNode) => walk(tree);
}

// ── Shared citation <sup> renderer factory ──────────────────
function decodeQuote(raw: string): string {
  try {
    return decodeURIComponent(raw);
  } catch {
    return "";
  }
}

function makeCitationSup(
  sources: Source[],
  onCiteClick: CiteClick,
  activePdf?: ActivePdf | null,
  pages?: Map<string, number>,
) {
  return function CitationSup({ children, ...props }: SupComponentProps) {
    const cite = props.dataCite ?? props["data-cite"];
    if (!cite) return <sup {...props}>{children}</sup>;
    const num = parseInt(props.dataNum ?? props["data-num"] ?? "0");
    const srcIdx = parseInt(props.dataSrc ?? props["data-src"] ?? "0");
    const quote = decodeQuote(props.dataQuote ?? props["data-quote"] ?? "");
    const source = srcIdx >= 1 && srcIdx <= sources.length ? sources[srcIdx - 1] : null;
    // The page the quote is on (citationPage), the same one the reference
    // list shows and the click opens.
    const page = source ? citationPage(source, pages?.get(citationKey(srcIdx, quote))) : 0;
    const isActive =
      activePdf !== null &&
      activePdf !== undefined &&
      source !== null &&
      source.doc_id === activePdf.docId &&
      page === activePdf.page &&
      quote === activePdf.highlightText;
    const title = source ? (source.description || source.file_name) : "";
    const afterFigure = !!(props.dataAfterFigure ?? props["data-after-figure"]);
    return (
      <sup
        className={`citation-ref${isActive ? " citation-ref--active" : ""}${afterFigure ? " citation-ref--after-figure" : ""}`}
        onClick={() => onCiteClick(srcIdx - 1, quote, page || undefined)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            onCiteClick(srcIdx - 1, quote, page || undefined);
          }
        }}
        // Read by CitationHoverCard; a native title tooltip was slow, plain
        // and cut long quotes off.
        data-num={num}
        data-tip-title={source ? title : undefined}
        data-tip-page={source && !source.external ? String(page) : undefined}
        data-tip-figure={source?.figure?.label}
        data-tip-external={source?.external ? "1" : undefined}
        data-tip-quote={source ? quote : undefined}
        role="button"
        tabIndex={0}
        aria-pressed={isActive}
        aria-label={source
          ? source.external
            ? `Reference ${num}: ${title}, abstract, not in your library`
            : `Reference ${num}: ${title}, ${source.figure ? `${source.figure.label}, ` : ""}page ${page}`
          : `Reference ${num}`}
      >
        {num}
      </sup>
    );
  };
}

// ── TL;DR box ───────────────────────────────────────────────
function TldrBox({ text }: { text: string }) {
  return (
    <div className="tldr-box">
      <span className="tldr-label">In short</span>
      <span className="tldr-text"><RichText text={text} inline /></span>
    </div>
  );
}

// The answer's rehype plugins around KaTeX: only its own citation HTML is
// parsed and kept, and citations after a formula are marked once it is set.
function answerPipeline(nonce: string) {
  return {
    rehypeBefore: [[rehypeOwnHtmlOnly, nonce], rehypeRaw, [rehypeSanitize, sanitizeSchema]],
    rehypeAfter: [rehypeMarkCitationsAfterFigures],
  } as NonNullable<RichTextProps["answer"]>;
}

// ── Citation marks and fenced blocks ────────────────────────
// A citation mark becomes HTML in prose only. Inside a fenced block (code, a
// mermaid diagram) HTML is text: a mark there would reach the diagram source
// as a `<sup …>` string and break it, so it is dropped, and the citation is
// placed on the prose instead (attachOrphanSups).

/** `md` with `prose` applied outside fenced blocks and `code` inside them. */
function inProse(md: string, prose: (t: string) => string, code: (t: string) => string): string {
  return splitFencedCode(md).map((seg) => (seg.fenced ? code(seg.text) : prose(seg.text))).join("");
}

/** Whether `md` ends in a fenced block (closed or still open). */
function endsInFence(md: string): boolean {
  return splitFencedCode(md.replace(/\s+$/, "")).at(-1)?.fenced ?? false;
}

/** The prose of `md`, its fenced blocks left out. */
function proseOf(md: string): string {
  return splitFencedCode(md).filter((seg) => !seg.fenced).map((seg) => seg.text).join("\n");
}

// ── Orphan citation placement ───────────────────────────────
// A fenced block (code, mermaid) that closes a part must stay intact: a
// <sup> appended to its closing ``` turns the fence into text and the whole
// tail of the answer renders as escaped HTML inside the code block.
/** Offset where the part's trailing fenced block opens, or -1 if it ends in prose. */
function trailingFenceStart(markdown: string): number {
  const lines = markdown.replace(/\s+$/, "").split("\n");
  let offset = 0;
  let open: { marker: string; offset: number } | null = null;
  let lastClosedAt = -1;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const m = line.match(/^\s{0,3}(`{3,}|~{3,})/);
    if (m) {
      if (!open) open = { marker: m[1], offset };
      else if (m[1][0] === open.marker[0] && m[1].length >= open.marker.length && !line.slice(m[0].length).trim()) {
        if (i === lines.length - 1) lastClosedAt = open.offset;
        open = null;
      }
    }
    offset += line.length + 1;
  }
  return lastClosedAt;
}

/**
 * Attach citations that have no {cite:N} marker to the end of the part's
 * prose (academic style: "text¹"). Sentence punctuation stays after the sups
 * so no gap is stranded. When the part ends in a fenced block the sups go on
 * the prose before it; a part that is only a fence gets them as a paragraph.
 */
export function attachOrphanSups(markdown: string, sups: string): string {
  const start = trailingFenceStart(markdown);
  if (start >= 0) {
    const head = markdown.slice(0, start);
    const tail = markdown.slice(start);
    if (!head.trim()) return `${markdown.replace(/\s+$/, "")}\n\n${sups}`;
    return `${attachOrphanSups(head.replace(/\s+$/, ""), sups)}\n\n${tail}`;
  }
  const trailing = markdown.match(/([.!?;:,]+)\s*$/);
  if (trailing && trailing.index !== undefined) {
    return markdown.slice(0, trailing.index) + sups + trailing[1];
  }
  return markdown.replace(/\s+$/, "") + sups;
}

// ── Figures and tables ──────────────────────────────────────
/** The figures and tables a part shows, given by their numbers in the
 *  answer's sources. A number that is not one (its paper was read again
 *  since) is left out. */
function renderFigures(numbers: number[], sources: Source[], onCiteClick: CiteClick): ReactNode {
  const items = numbers.flatMap((n) => {
    const source = figureSource(sources, n);
    return source
      ? [{ source, onOpen: () => onCiteClick(n - 1, captionHighlight(source.figure.caption), source.page) }]
      : [];
  });
  return items.length > 0 ? <AnswerFigures items={items} /> : null;
}

// ── renderCitedAnswer ───────────────────────────────────────
export function renderCitedAnswer(
  answer: CitedAnswer,
  sources: Source[],
  displayNumberMap: Map<string, number>,
  onCiteClick: CiteClick,
  isStreaming?: boolean,
  activePdf?: ActivePdf | null,
): ReactNode {
  const nonce = makeRenderNonce();
  const pages = citationPages(answer.parts.flatMap((p) => p.references));
  // The answer's text is one document, broken only where a part shows a
  // figure or table.
  const runs: Array<{ parts: string[]; figures: number[] }> = [{ parts: [], figures: [] }];
  for (const part of answer.parts) {
    // Math first, while the part is still markdown: the citation marks put in
    // below are HTML whose quotes must reach the page as written.
    let processed = inProse(
      normalizeModelMarkdown(part.markdown),
      (prose) => replaceCiteMarkersWithElements(prose, part.references, displayNumberMap, nonce),
      stripCiteMarkers,
    );
    // Append any references that have no matching {cite:N} marker in the
    // prose (one inside a diagram or code block cannot show there).
    const usedIndices = new Set<number>();
    for (const match of proseOf(part.markdown).matchAll(CITE_MARKER_RE)) {
      usedIndices.add(parseInt(match[1], 10));
    }
    const orphanSups: string[] = [];
    for (let i = 0; i < part.references.length; i++) {
      if (!usedIndices.has(i)) {
        const ref = part.references[i];
        const key = citationKey(ref.source_index, ref.quote);
        const num = displayNumberMap.get(key);
        const sup = num ? citationSupHtml(num, ref.source_index, ref.quote, nonce) : "";
        if (sup) orphanSups.push(sup);
      }
    }
    if (orphanSups.length > 0) {
      processed = attachOrphanSups(processed, orphanSups.join(" "));
    }
    const run = runs[runs.length - 1];
    run.parts.push(processed);
    run.figures = (part.figures ?? []).filter((n) => figureSource(sources, n));
    if (run.figures.length > 0) runs.push({ parts: [], figures: [] });
  }
  const components = {
    pre: answerPre(isStreaming),
    table: AnswerTable,
    sup: makeCitationSup(sources, onCiteClick, activePdf, pages),
    a: AnswerLink,
  };

  return (
    <div className={`structured-answer${isStreaming ? " structured-answer--streaming" : ""}`}>
      {/* The summary leads: the model writes it first, so it is on screen
          before the body starts streaming and nothing below it moves. */}
      {answer.tldr && <TldrBox text={answer.tldr} />}
      {runs.map((run, i) => (
        <Fragment key={i}>
          {(run.parts.length > 0 || i === 0) && (
            <RichText text={run.parts.join("\n\n")} answer={answerPipeline(nonce)} components={components} />
          )}
          {renderFigures(run.figures, sources, onCiteClick)}
        </Fragment>
      ))}
    </div>
  );
}

// ── renderMarkdownAnswer ────────────────────────────────────
// fade, while a streamed answer replaces text the reader may be reading
// (useSmoothAnswer): its first blocks stay put and the rest is drawn in an
// animated wrapper, fading out what goes or fading in what replaces it.
export function renderMarkdownAnswer(
  md: string,
  tldr: string,
  sources: Source[],
  displayNumberMap: Map<string, number>,
  onCiteClick: CiteClick,
  isStreaming?: boolean,
  activePdf?: ActivePdf | null,
  fade?: AnswerFade | null,
): ReactNode {
  const nonce = makeRenderNonce();
  const split = fade ? splitForFade(md, fade) : null;
  const prose = (text: string, withCursor: boolean) => {
    let processed = inProse(
      normalizeModelMarkdown(text),
      (prose) => replaceCitationsWithElements(prose, displayNumberMap, nonce),
      stripCitations,
    );
    // The cursor is HTML, so it goes after prose only: in a fenced block it
    // would show as text, and on a closing fence's line it unmakes the fence.
    if (withCursor && !endsInFence(processed)) processed += streamingCursorHtml(nonce);
    return (
      <RichText
        text={processed}
        answer={answerPipeline(nonce)}
        components={{
          pre: answerPre(isStreaming),
          table: AnswerTable,
          sup: makeCitationSup(sources, onCiteClick, activePdf),
          a: AnswerLink,
        }}
      />
    );
  };

  const markdown = (text: string, withCursor: boolean) => {
    const runs = splitAtFigures(text);
    return runs.map((run, i) => (
      <Fragment key={i}>
        {"figures" in run
          ? renderFigures(run.figures, sources, onCiteClick)
          : prose(run.text, withCursor && i === runs.length - 1)}
      </Fragment>
    ));
  };

  // The same element order with or without a fade, so the text that stays
  // is updated in place rather than drawn again.
  return (
    <div className={`structured-answer${isStreaming ? " structured-answer--streaming" : ""}`}>
      {tldr && <TldrBox text={tldr} />}
      {markdown(split ? split.head : md, !!isStreaming && !split)}
      {split && fade && (
        <div className="answer-fade">
          {markdown(split.settled, !!isStreaming && !split.fading)}
          {split.fading && (
            <div className={`answer-fade__${fade.phase}`} aria-hidden={fade.phase === "out" || undefined}>
              {markdown(split.fading, !!isStreaming && fade.phase === "in")}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

