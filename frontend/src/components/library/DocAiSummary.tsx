import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";

/** One `## Heading` block of the generated summary. */
interface SummarySection {
  label: string;
  body: string;
}

/**
 * Splits the generated summary into its headed sections so the pane can set
 * each one as a labelled row — the label in the margin, the prose beside it —
 * rather than as a run of headings the eye has to re-find on every scroll.
 *
 * Returns an empty list for a summary with no headings at all, which is the
 * signal to render it as plain prose instead.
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
  // Strip an outer code fence first (the LLM sometimes wraps the
  // whole summary in ```markdown … ```), then cut the Sample
  // Questions section. Doing this in the other order would remove
  // the closing fence with the slice, leaving an unterminated fence
  // that makes ReactMarkdown render the rest as raw text.
  let displaySummary = summary.trim().replace(/^(?:`{3,}|~{3,})[^\n]*\n([\s\S]*?)\n?(?:`{3,}|~{3,})\s*$/i, "$1").trim();
  const sqIdx = displaySummary.indexOf("## Sample Questions");
  if (sqIdx !== -1) displaySummary = displaySummary.slice(0, sqIdx).trimEnd();

  const md = (body: string) => (
    <ReactMarkdown
      remarkPlugins={[remarkGfm]}
      components={{
        h1: ({ children }) => <h3 className="doc-summary-heading">{children}</h3>,
        h2: ({ children }) => <h3 className="doc-summary-heading">{children}</h3>,
        h3: ({ children }) => <h3 className="doc-summary-heading">{children}</h3>,
        p: ({ children }) => <p className="doc-summary-text">{children}</p>,
      }}
    >
      {body}
    </ReactMarkdown>
  );

  // The generated summary comes back under fixed headings —
  // Overview, Methodology, Results, Limitations — so each one
  // is set as a labelled row rather than a heading in the flow.
  // A summary that arrived without headings is prose, and is
  // rendered as prose.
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
