/* eslint-disable react-refresh/only-export-components */
import { memo, useMemo, type ReactNode } from "react";
import ReactMarkdown, { type Components, type Options } from "react-markdown";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import { rehypeKatexLazy, useKatexReady } from "../lib/lazyKatex";
import { normalizeMathDelimiters } from "../lib/mathDelimiters";
import { prepareSourceText, sourceTextPlain } from "../lib/sourceText";
import AnswerLink, { MODEL_MARKDOWN_DISALLOWED } from "./conversation/AnswerLink";
import { AnswerPre } from "./conversation/AnswerPre";

type PluggableList = NonNullable<Options["rehypePlugins"]>;

/**
 * Every piece of text the model wrote or a source supplied is drawn through
 * here, so math, markdown and LaTeX read the same wherever they appear.
 *
 * - `mode="markdown"` (the default) is model prose: GitHub-flavoured markdown
 *   with math, `\(…\)` and stray `$` fixed first (normalizeMathDelimiters).
 *   No raw HTML and no images. A fenced `mermaid` block draws as a diagram
 *   and any other fenced block as code with a copy button (AnswerPre).
 *   `inline` keeps the result phrasing content
 *   (no paragraphs, lists or headings), for a line such as "In short".
 * - `mode="math"` is source text, a quote or an abstract: plain text in which
 *   only formulas are set. Nothing else is read as markdown (`*`, `_`, `#`, a
 *   list number at the start of a line all stay as written), and the LaTeX
 *   that is not math reads as what it means (prepareSourceText). The result
 *   is always phrasing content, so it can sit inside a `<p>` or a `<span>`.
 *
 * KaTeX is fetched only once some text has a formula (lib/lazyKatex): until
 * then a formula shows as its source, and every RichText re-renders when it
 * lands.
 */
export interface RichTextProps {
  text: string;
  mode?: "markdown" | "math";
  /** Markdown mode: phrasing content only, for one line or a label. */
  inline?: boolean;
  /** Markdown mode: element renderers, over the defaults (links open safely). */
  components?: Components;
  /**
   * The answer renderer's own hooks: rehype plugins run before and after
   * KaTeX (its citation HTML and how citations sit after a formula), on text
   * it already passed through `normalizeModelMarkdown` part by part.
   */
  answer?: { rehypeBefore: PluggableList; rehypeAfter: PluggableList };
}

/** Model markdown made ready for the renderer; for text RichText gets with `answer`. */
export function normalizeModelMarkdown(markdown: string): string {
  return normalizeMathDelimiters(markdown);
}

// Inline markdown: blocks are unwrapped into their text.
const INLINE_DISALLOWED = [
  ...MODEL_MARKDOWN_DISALLOWED,
  "h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "li", "blockquote", "pre", "hr",
  "table", "thead", "tbody", "tr", "th", "td",
];

function Phrase({ children }: { children?: ReactNode }) {
  return <>{children}</>;
}

const MATH_COMPONENTS: Components = { p: Phrase };
const MATH_DISALLOWED = [...MODEL_MARKDOWN_DISALLOWED, "a"];
const MD_REMARK: PluggableList = [remarkGfm, remarkMath];
const MATH_REMARK: PluggableList = [remarkMath];
const KATEX_ONLY: PluggableList = [rehypeKatexLazy];

function RichTextImpl({ text, mode = "markdown", inline = false, components, answer }: RichTextProps) {
  // Re-render once KaTeX has loaded: the markdown below is parsed again,
  // this time with KaTeX in place.
  useKatexReady();
  const prenormalized = !!answer;
  const prepared = useMemo(
    () => (mode === "math"
      ? sourceTextMarkdown(text)
      : { markdown: prenormalized ? text : normalizeModelMarkdown(text), plain: null }),
    [text, mode, prenormalized],
  );

  if (mode === "math") {
    if (prepared.plain !== null) return <>{prepared.plain}</>;
    return (
      <ReactMarkdown
        remarkPlugins={MATH_REMARK}
        rehypePlugins={KATEX_ONLY}
        disallowedElements={MATH_DISALLOWED}
        unwrapDisallowed
        components={MATH_COMPONENTS}
      >
        {prepared.markdown}
      </ReactMarkdown>
    );
  }

  const rehypePlugins = answer ? [...answer.rehypeBefore, rehypeKatexLazy, ...answer.rehypeAfter] : KATEX_ONLY;
  return (
    <ReactMarkdown
      remarkPlugins={MD_REMARK}
      rehypePlugins={rehypePlugins}
      disallowedElements={inline ? INLINE_DISALLOWED : MODEL_MARKDOWN_DISALLOWED}
      unwrapDisallowed={inline}
      components={{ a: AnswerLink, ...(inline ? { p: Phrase } : { pre: AnswerPre }), ...components }}
    >
      {prepared.markdown}
    </ReactMarkdown>
  );
}

const RichText = memo(RichTextImpl);
export default RichText;

// ── Source text as markdown ───────────────────────────────────

const MD_PUNCTUATION = /[!-/:-@[-`{-~]/g;

/**
 * Source text as the markdown that renders it: every ASCII punctuation mark
 * outside a formula is backslash-escaped, which CommonMark always reads as
 * the mark itself, so only the formulas are markup. Text without a formula
 * needs no markdown at all and comes back as `plain`.
 */
export function sourceTextMarkdown(text: string): { markdown: string; plain: string | null } {
  const segments = prepareSourceText(text);
  if (!segments.some((s) => s.kind === "math")) return { markdown: "", plain: sourceTextPlain(segments) };
  let markdown = "";
  for (const [i, seg] of segments.entries()) {
    if (seg.kind === "text") {
      // One paragraph: a blank line would start a block, and leading space
      // an indented code block.
      let t = seg.text.replace(/\n\s*\n/g, "\n");
      if (i === 0) t = t.replace(/^\s+/, "");
      markdown += t.replace(MD_PUNCTUATION, "\\$&");
      continue;
    }
    // Inline math may not hold a blank line; the formula's own line breaks
    // mean nothing to KaTeX.
    const tex = seg.tex.replace(/\s*\n\s*/g, " ").trim();
    if (!tex.includes("$")) markdown += `$${tex}$`;
    else if (!tex.includes("$$")) markdown += `$$ ${tex} $$`;
    else markdown += tex.replace(MD_PUNCTUATION, "\\$&");
  }
  return { markdown, plain: null };
}
