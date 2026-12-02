/**
 * Pre-processes Mermaid diagram code to fix common syntax errors that
 * cause "Syntax error in text" in Mermaid v11.
 *
 * This is a syntax repair pass, NOT a security sanitizer — it inserts markup
 * (`<br/>`) rather than removing it. The security boundary for untrusted
 * diagram source is Mermaid's `securityLevel: "strict"` plus the SVG
 * allowlist in `mermaidSvg.ts`, applied to the rendered output.
 *
 * The repairs all work the same way: a label whose text contains a character
 * the flowchart grammar reserves is wrapped in double quotes, which is
 * Mermaid's own way of saying "this is text, not syntax". The earlier version
 * escaped those characters to HTML entities (`&#123;`) instead. That worked
 * only while `securityLevel` was `"loose"`; under `"strict"` Mermaid escapes
 * the ampersand, and the reader sees a literal `&#123;` in the diagram.
 *
 * What gets repaired:
 *
 * 1. **Multi-line node labels** – Mermaid does not allow a literal newline
 *    inside a `[…]` label. Continuation lines are joined with `<br/>`, which
 *    Mermaid renders as a line break in SVG text labels.
 *
 * 2. **Literal `\n` escape sequences inside `[…]` labels** – models sometimes
 *    emit `\n` as the two characters backslash-n rather than a newline. These
 *    become `<br/>` too, so the label wraps instead of showing the escape.
 *
 * 3. **Curly braces inside `[…]` labels** – `{` and `}` open a diamond node,
 *    so a label like `g^{A(z)}` fails to parse. Quoting the label makes them
 *    ordinary characters.
 *
 * 4. **Pipe characters inside `[…]` labels** – `|` delimits an edge label, so
 *    `[M = M + |C_i|]` confuses the parser. Quoting fixes it the same way.
 *
 * 5. **Curly braces inside pipe-delimited edge labels** – `-->|Send {tg_j}|`
 *    has the same problem, and takes the same quotes.
 *
 * Labels that need no repair are left exactly as they were. That matters
 * beyond tidiness: `[*]` is the start/end state in a state diagram, and
 * quoting it would turn a diagram element into the text "*".
 */

/** Characters that force a label to be quoted, plus the newline forms. */
const NEEDS_QUOTING = /[{}|]|\n|\\n/;

/** A label the model already quoted, which must not be quoted twice. */
const ALREADY_QUOTED = /^\s*".*"\s*$/s;

/**
 * Converts the two newline forms to `<br/>`. Any indentation following a real
 * newline goes with it, so a wrapped label does not pick up the source's
 * leading whitespace.
 */
function joinLines(text: string): string {
  return text.replace(/\\n/g, "<br/>").replace(/\n[ \t]*/g, "<br/>");
}

/**
 * Wraps text in double quotes so Mermaid reads it as literal text. A `"` in
 * the text itself would close the quoting early, so those become typographic
 * quotes — Mermaid has no working escape for a double quote inside a quoted
 * label, and a visibly correct character beats a broken diagram.
 */
function quoteLabel(text: string): string {
  return '"' + text.replace(/"/g, "”") + '"';
}

export function sanitizeMermaidCode(code: string): string {
  // Step 1: rectangular [...] node labels.
  // `[^\]]*` stops at the first `]` and (unlike `.`) matches newlines, so a
  // multi-line label is captured in one pass. Edge labels use `-->|label|`,
  // with pipes outside any brackets, so this never touches them.
  const step1 = code.replace(/\[([^\]]*)\]/g, (match, inner: string) => {
    if (!NEEDS_QUOTING.test(inner)) return match;
    if (ALREADY_QUOTED.test(inner)) return "[" + joinLines(inner) + "]";
    return "[" + quoteLabel(joinLines(inner)) + "]";
  });

  // Step 2: pipe-delimited edge labels (-->|label|).
  // Node labels are quoted by now, but a quoted one may contain a `|` of its
  // own, so this pass must not treat that as an edge-label delimiter. Matching
  // `|…|` pairs that contain no quote character keeps it to real edge labels.
  return step1.replace(/\|([^|"]*)\|/g, (match, inner: string) => {
    if (!/[{}]/.test(inner)) return match;
    if (ALREADY_QUOTED.test(inner)) return match;
    return "|" + quoteLabel(inner) + "|";
  });
}
