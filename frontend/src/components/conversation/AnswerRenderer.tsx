/* eslint-disable react-refresh/only-export-components */
import { useRef, useState, type ReactNode, type ComponentPropsWithoutRef } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import { rehypeKatexLazy } from "../../lib/lazyKatex";
import rehypeRaw from "rehype-raw";
import rehypeSanitize, { defaultSchema } from "rehype-sanitize";
import MermaidDiagram from "../MermaidDiagram";
import AnswerLink from "./AnswerLink";
import { splitForFade, type AnswerFade } from "../../hooks/useSmoothAnswer";
import {
  citationKey,
  citationSupHtml,
  makeRenderNonce,
  ownCitationTagRe,
  preprocessMath,
  CITE_MARKER_RE,
  replaceCitationsWithElements,
  replaceCiteMarkersWithElements,
} from "../../utils/citationHelpers";
import type {
  SupComponentProps,
  Source,
  CitedAnswer,
  ActivePdf,
} from "../../types/conversation";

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

// ── Mermaid pre-renderer ────────────────────────────────────
/**
 * Returns a ReactMarkdown `pre` component renderer that intercepts fenced
 * `mermaid` code blocks and delegates them to MermaidDiagram. All other
 * pre/code blocks pass through unchanged.
 */
function makeMermaidPreRenderer(isStreaming: boolean | undefined) {
  return function MermaidPre({
    children,
    // eslint-disable-next-line @typescript-eslint/no-unused-vars
    node,
    ...preProps
  }: ComponentPropsWithoutRef<"pre"> & { node?: unknown }) {
    const child = Array.isArray(children) ? children[0] : children;
    const childProps =
      child != null && typeof child === "object" && "props" in child
        ? (child as { props?: { className?: string; children?: ReactNode } }).props
        : undefined;
    if (childProps?.className?.includes("language-mermaid")) {
      const code = String(childProps.children ?? "").trimEnd();
      if (isStreaming) {
        return (
          <div className="mermaid-pending">
            The diagram appears when the answer is finished.
          </div>
        );
      }
      return <MermaidDiagram code={code} />;
    }
    return <CodeBlock preProps={preProps}>{children}</CodeBlock>;
  };
}

/** A fenced code block with a copy button that sits in its top-right corner. */
function CodeBlock({ preProps, children }: { preProps: ComponentPropsWithoutRef<"pre">; children: ReactNode }) {
  const preRef = useRef<HTMLPreElement | null>(null);
  const [copied, setCopied] = useState(false);
  const copy = () => {
    const text = preRef.current?.innerText ?? "";
    void navigator.clipboard?.writeText(text.replace(/\n$/, "")).then(() => {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    });
  };
  return (
    <div className="answer-code">
      <pre ref={preRef} {...preProps}>{children}</pre>
      <button type="button" className="answer-code__copy" onClick={copy} aria-label={copied ? "Copied" : "Copy code"} title="Copy code">
        {copied ? (
          <svg className="check-draw" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12" /></svg>
        ) : (
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2" ry="2" /><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" /></svg>
        )}
      </button>
    </div>
  );
}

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
  onCiteClick: (zeroBasedIndex: number, verbatimQuote: string) => void,
  activePdf?: ActivePdf | null,
) {
  return function CitationSup({ children, ...props }: SupComponentProps) {
    const cite = props.dataCite ?? props["data-cite"];
    if (!cite) return <sup {...props}>{children}</sup>;
    const num = parseInt(props.dataNum ?? props["data-num"] ?? "0");
    const srcIdx = parseInt(props.dataSrc ?? props["data-src"] ?? "0");
    const quote = decodeQuote(props.dataQuote ?? props["data-quote"] ?? "");
    const source = srcIdx >= 1 && srcIdx <= sources.length ? sources[srcIdx - 1] : null;
    const isActive =
      activePdf !== null &&
      activePdf !== undefined &&
      source !== null &&
      source.doc_id === activePdf.docId &&
      source.page === activePdf.page &&
      quote === activePdf.highlightText;
    const title = source ? (source.description || source.file_name) : "";
    const afterFigure = !!(props.dataAfterFigure ?? props["data-after-figure"]);
    return (
      <sup
        className={`citation-ref${isActive ? " citation-ref--active" : ""}${afterFigure ? " citation-ref--after-figure" : ""}`}
        onClick={() => onCiteClick(srcIdx - 1, quote)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            onCiteClick(srcIdx - 1, quote);
          }
        }}
        // Read by CitationHoverCard; a native title tooltip was slow, plain
        // and cut long quotes off.
        data-num={num}
        data-tip-title={source ? title : undefined}
        data-tip-page={source && !source.external ? String(source.page) : undefined}
        data-tip-external={source?.external ? "1" : undefined}
        data-tip-quote={source ? quote : undefined}
        role="button"
        tabIndex={0}
        aria-pressed={isActive}
        aria-label={source
          ? source.external
            ? `Reference ${num}: ${title}, abstract, not in your library`
            : `Reference ${num}: ${title}, page ${source.page}`
          : `Reference ${num}`}
      >
        {num}
      </sup>
    );
  };
}

// ── Streaming skeleton ──────────────────────────────────────
function StreamingSkeleton() {
  return (
    <div className="streaming-skeleton">
      <div className="skeleton skeleton-line skeleton-line--full" />
      <div className="skeleton skeleton-line skeleton-line--long" />
      <div className="skeleton skeleton-line skeleton-line--medium" />
    </div>
  );
}

// ── TL;DR box ───────────────────────────────────────────────
function TldrBox({ text }: { text: string }) {
  return (
    <div className="tldr-box">
      <span className="tldr-label">In short</span>
      <span className="tldr-text">{text}</span>
    </div>
  );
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

// ── renderCitedAnswer ───────────────────────────────────────
export function renderCitedAnswer(
  answer: CitedAnswer,
  sources: Source[],
  displayNumberMap: Map<string, number>,
  onCiteClick: (zeroBasedIndex: number, verbatimQuote: string) => void,
  isStreaming?: boolean,
  activePdf?: ActivePdf | null,
): ReactNode {
  const nonce = makeRenderNonce();
  const processedParts: string[] = [];
  for (const part of answer.parts) {
    let processed = replaceCiteMarkersWithElements(part.markdown, part.references, displayNumberMap, nonce);
    // Append any references that have no matching {cite:N} marker in the markdown.
    const usedIndices = new Set<number>();
    for (const match of part.markdown.matchAll(CITE_MARKER_RE)) {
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
    processedParts.push(processed);
  }
  const fullMarkdown = preprocessMath(processedParts.join("\n\n"));

  return (
    <div className={`structured-answer${isStreaming ? " structured-answer--streaming" : ""}`}>
      {/* The summary leads: the model writes it first, so it is on screen
          before the body starts streaming and nothing below it moves. */}
      {answer.tldr && <TldrBox text={answer.tldr} />}
      <ReactMarkdown
        remarkPlugins={[remarkGfm, remarkMath]}
        rehypePlugins={[[rehypeOwnHtmlOnly, nonce], rehypeRaw, [rehypeSanitize, sanitizeSchema], rehypeKatexLazy, rehypeMarkCitationsAfterFigures]}
        components={{
          pre: makeMermaidPreRenderer(isStreaming),
          table: AnswerTable,
          sup: makeCitationSup(sources, onCiteClick, activePdf),
          a: AnswerLink,
        }}
      >
        {fullMarkdown}
      </ReactMarkdown>
      {isStreaming && <StreamingSkeleton />}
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
  onCiteClick: (zeroBasedIndex: number, verbatimQuote: string) => void,
  isStreaming?: boolean,
  activePdf?: ActivePdf | null,
  fade?: AnswerFade | null,
): ReactNode {
  const nonce = makeRenderNonce();
  const split = fade ? splitForFade(md, fade) : null;
  const markdown = (text: string, withCursor: boolean) => {
    let processed = replaceCitationsWithElements(preprocessMath(text), displayNumberMap, nonce);
    if (withCursor) processed += streamingCursorHtml(nonce);
    return (
      <ReactMarkdown
        remarkPlugins={[remarkGfm, remarkMath]}
        rehypePlugins={[[rehypeOwnHtmlOnly, nonce], rehypeRaw, [rehypeSanitize, sanitizeSchema], rehypeKatexLazy, rehypeMarkCitationsAfterFigures]}
        components={{
          pre: makeMermaidPreRenderer(isStreaming),
          table: AnswerTable,
          sup: makeCitationSup(sources, onCiteClick, activePdf),
          a: AnswerLink,
        }}
      >
        {processed}
      </ReactMarkdown>
    );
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
      {isStreaming && <StreamingSkeleton />}
    </div>
  );
}

