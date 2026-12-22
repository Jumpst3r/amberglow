/* eslint-disable react-refresh/only-export-components */
import { Children, isValidElement, lazy, Suspense, useRef, useState, type ComponentPropsWithoutRef, type ReactNode } from "react";

// Mermaid and the SVG allowlist load with the first diagram, not with every
// page that shows model text.
const MermaidDiagram = lazy(() => import("../MermaidDiagram"));

type PreProps = ComponentPropsWithoutRef<"pre"> & { node?: unknown };

/** The text of a rendered element tree, as the source wrote it. */
function textOf(node: ReactNode): string {
  if (node == null || typeof node === "boolean") return "";
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(textOf).join("");
  if (isValidElement<{ children?: ReactNode }>(node)) return textOf(node.props.children);
  return "";
}

/** The diagram source when this `pre` holds a fenced `mermaid` block, else null. */
export function mermaidSource(children: ReactNode): string | null {
  const code = Children.toArray(children).find(isValidElement) as
    | { props: { className?: unknown; children?: ReactNode } }
    | undefined;
  const cls = code?.props.className;
  if (typeof cls !== "string" || !/(?:^|\s)language-mermaid(?:\s|$)/i.test(cls)) return null;
  return textOf(code!.props.children).trimEnd();
}

function DiagramPlaceholder() {
  return <div className="mermaid-wrapper"><div className="mermaid-diagram" /></div>;
}

/**
 * Model markdown's `pre`: a fenced `mermaid` block is drawn as a diagram,
 * any other fenced block is code with a copy button. RichText uses it for
 * every markdown text, so a diagram draws wherever model text is shown.
 */
// eslint-disable-next-line @typescript-eslint/no-unused-vars
export function AnswerPre({ children, node, ...preProps }: PreProps) {
  const source = mermaidSource(children);
  if (source !== null) {
    return (
      <Suspense fallback={<DiagramPlaceholder />}>
        <MermaidDiagram code={source} />
      </Suspense>
    );
  }
  return <CodeBlock preProps={preProps}>{children}</CodeBlock>;
}

/**
 * The same while the answer is still being written: a diagram's source may
 * be cut off mid-line, so it is drawn once the answer is finished.
 */
// eslint-disable-next-line @typescript-eslint/no-unused-vars
export function StreamingAnswerPre({ children, node, ...preProps }: PreProps) {
  if (mermaidSource(children) !== null) {
    return (
      <div className="mermaid-pending">
        The diagram appears when the answer is finished.
      </div>
    );
  }
  return <CodeBlock preProps={preProps}>{children}</CodeBlock>;
}

/**
 * The `pre` renderer for an answer. Both are fixed components, never made
 * per render: a new component type on every render would remount every
 * diagram (and draw it again) whenever the page re-renders.
 */
export function answerPre(isStreaming: boolean | undefined) {
  return isStreaming ? StreamingAnswerPre : AnswerPre;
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
