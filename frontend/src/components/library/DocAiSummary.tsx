import ReactMarkdown from "react-markdown";
import AnswerLink, { MODEL_MARKDOWN_DISALLOWED } from "../conversation/AnswerLink";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import { rehypeKatexLazy, useKatexReady } from "../../lib/lazyKatex";
import { normalizeMathDelimiters } from "../../lib/mathDelimiters";

/** One `## Heading` block of the generated summary. */
interface SummarySection {
  label: string;
  body: string;
}

/**
 * Splits the generated summary into its headed sections, so each can be set
 * as a labelled row. Returns an empty list for a summary with no headings,
 * which is then rendered as plain prose.
 */
function splitSummarySections(markdown: string): SummarySection[] {
  const sections: SummarySection[] = [];
  let current: SummarySection | null = null;
  for (const line of markdown.split("\n")) {
    const m = /^\s{0,3}#{1,3}\s+(.+?)\s*#*\s*$/.exec(line);
    if (m) {
      if (current) sections.push(current);
      current = { label: m[1].trim(), body: "" };
    } else if (current) {
      current.body += line + "\n";
    }
  }
  if (current) sections.push(current);
  return sections
    .map((sec) => ({ label: sec.label, body: sec.body.trim() }))
    .filter((sec) => sec.body !== "");
}

/**
 * The generated summary as the paper detail pane sets it. Shared with the
 * conversation's source pane so a paper reads the same wherever it is opened.
 */
export default function DocAiSummary({ summary }: { summary: string }) {
  // Math is set as answers set it (KaTeX, fetched once a formula appears);
  // re-render when it has arrived.
  useKatexReady();
  // Strip an outer code fence first (the LLM sometimes wraps the
  // whole summary in ```markdown … ```), then cut the Sample
  // Questions section. Doing this in the other order would remove
  // the closing fence with the slice, leaving an unterminated fence
  // that makes ReactMarkdown render the rest as raw text.
  let displaySummary = summary.trim().replace(/^(?:`{3,}|~{3,})[^\n]*\n([\s\S]*?)\n?(?:`{3,}|~{3,})\s*$/i, "$1").trim();
  const sqIdx = displaySummary.indexOf("## Sample Questions");
  if (sqIdx !== -1) displaySummary = displaySummary.slice(0, sqIdx).trimEnd();
  displaySummary = normalizeMathDelimiters(displaySummary);

  const md = (body: string) => (
    <ReactMarkdown
      remarkPlugins={[remarkGfm, remarkMath]}
      rehypePlugins={[rehypeKatexLazy]}
      disallowedElements={MODEL_MARKDOWN_DISALLOWED}
      components={{
        a: AnswerLink,
        h1: ({ children }) => <h3 className="doc-summary-heading">{children}</h3>,
        h2: ({ children }) => <h3 className="doc-summary-heading">{children}</h3>,
        h3: ({ children }) => <h3 className="doc-summary-heading">{children}</h3>,
        p: ({ children }) => <p className="doc-summary-text">{children}</p>,
      }}
    >
      {body}
    </ReactMarkdown>
  );

  // The summary normally has fixed headings (Overview, Methodology, Results,
  // Limitations), each set as a labelled row.
  const sections = splitSummarySections(displaySummary);
  if (sections.length === 0) return md(displaySummary);
  return (
    <dl className="doc-ai-rows">
      {sections.map((sec) => (
        <div className="doc-ai-row" key={sec.label}>
          <dt className="doc-ai-row__label">{sec.label}</dt>
          <dd className="doc-ai-row__body">{md(sec.body)}</dd>
        </div>
      ))}
    </dl>
  );
}
