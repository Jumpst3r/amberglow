/**
 * Pre-processes Mermaid diagram code to fix common syntax errors that
 * cause "Syntax error in text".
 *
 * This is a syntax repair pass, NOT a security sanitizer: it inserts markup
 * (`<br/>`) rather than removing it. The security boundary for untrusted
 * diagram source is Mermaid's `securityLevel: "strict"` plus the SVG
 * allowlist in `mermaidSvg.ts`, applied to the rendered output.
 *
 * The repairs all work the same way: a label whose text contains a character
 * the grammar reserves is wrapped in double quotes, which is Mermaid's own
 * way of saying "this is text, not syntax". Escaping them to HTML entities
 * (`&#123;`) does not work under `securityLevel: "strict"`: Mermaid escapes
 * the ampersand and the reader sees a literal `&#123;`.
 *
 * In a flowchart (`flowchart` / `graph`), every label is read by shape:
 * `A[…]`, `A(…)`, `A{…}`, `A([…])`, `A((…))`, `A[(…)]`, `A[[…]]`, `A{{…}}`,
 * `A>…]`, `A[/…/]`, a subgraph title `subgraph id […]` and an edge label
 * `-->|…|`. A label ends at the closing bracket that is followed by what
 * may follow a node (an edge, `&`, `:::`, `;`, the end of the line), so
 * brackets and parentheses inside it are text: `A[Retry (after timeout)]`
 * and `A[CALL[EXIT]]` both come out quoted, and both draw. Labels are
 * quoted when they hold any of `( ) [ ] { } | "`, a newline, or a literal
 * `\n`; a newline (either form) becomes `<br/>`.
 *
 * Other diagram types keep the older, narrower repair: a `[…]` label that
 * holds `{`, `}`, `|` or a newline is quoted, and a `|…|` label holding a
 * brace is quoted.
 *
 * Labels that need no repair are left exactly as they were. That matters
 * beyond tidiness: `[*]` is the start/end state in a state diagram, and
 * quoting it would turn a diagram element into the text "*".
 */

/** Characters that force a label to be quoted, plus the newline forms (all diagram types). */
const NEEDS_QUOTING = /[{}|]|\n|\\n/;

/** In a flowchart, brackets, parentheses and quotes are syntax too. */
const FLOWCHART_NEEDS_QUOTING = /[(){}[\]|"]|\n|\\n/;

/** An edge label is one line and cannot hold `|`; the rest of the set applies. */
const EDGE_NEEDS_QUOTING = /[(){}[\]"]/;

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
 * quotes. Mermaid has no working escape for a double quote inside a quoted
 * label, and a visibly correct character beats a broken diagram.
 */
function quoteLabel(text: string): string {
  return '"' + text.replace(/"/g, "”") + '"';
}

export function sanitizeMermaidCode(code: string): string {
  return isFlowchart(code) ? repairFlowchart(code) : repairOther(code);
}

// ── Diagram type ────────────────────────────────────────────

/** The diagram's first keyword, past front matter, directives and comments. */
function isFlowchart(code: string): boolean {
  let rest = code.replace(/^\s*---\n[\s\S]*?\n---\s*\n/, "");
  rest = rest.replace(/^(?:\s*%%[^\n]*\n)*/, "");
  return /^\s*(?:flowchart|graph)\b/.test(rest);
}

// ── Flowcharts ──────────────────────────────────────────────

/** Node shapes, longest opener first; a shape may close more than one way. */
const SHAPES: ReadonlyArray<readonly [string, readonly string[]]> = [
  ["(((", [")))"]],
  ["([", ["])"]],
  ["[[", ["]]"]],
  ["[(", [")]"]],
  ["((", ["))"]],
  ["{{", ["}}"]],
  ["[/", ["/]", "\\]"]],
  ["[\\", ["\\]", "/]"]],
  ["[", ["]"]],
  ["(", [")"]],
  ["{", ["}"]],
  [">", ["]"]],
];

/** What may follow a node: the line's end, `;`, `&`, `:::class`, a comment or an edge. */
const AFTER_NODE = /^[ \t]*(?:$|\r?\n|;|&|:::|%%|--|-\.|==|~~|<-|<=|[ox](?:--|==|-\.))/;

/** The end of an arrow, right before an edge label's opening `|`. */
const ARROW_END = /(?:-{2,}>|-{3,}|={2,}>|={3,}|-\.+->?|--[ox]|={2}[ox]|~{3})\s*$/;

/** A subgraph line up to its title's `[`: `subgraph id [Title]`. */
const SUBGRAPH_HEAD = /^\s*subgraph\s+[^\s[\]"]+\s*$/;

/**
 * Where the label that starts at `from` ends: the first `closer` followed by
 * what may follow a node. A label that opens with a quote ends after it.
 */
function labelEnd(s: string, from: number, closer: string, oneLine: boolean): number {
  let at = from;
  const lead = s.slice(from).match(/^\s*"/);
  if (lead) {
    const close = s.indexOf('"', from + lead[0].length);
    if (close < 0) return -1;
    at = close + 1;
  }
  const eol = s.indexOf("\n", at);
  for (let i = s.indexOf(closer, at); i >= 0; i = s.indexOf(closer, i + 1)) {
    if (oneLine && eol >= 0 && i > eol) return -1;
    if (AFTER_NODE.test(s.slice(i + closer.length, i + closer.length + 8))) return i;
  }
  return -1;
}

function fixFlowchartLabel(label: string): string {
  if (ALREADY_QUOTED.test(label)) return /\n|\\n/.test(label) ? joinLines(label) : label;
  if (!FLOWCHART_NEEDS_QUOTING.test(label)) return label;
  return quoteLabel(joinLines(label));
}

function repairFlowchart(s: string): string {
  let out = "";
  let i = 0;
  const currentLine = () => out.slice(out.lastIndexOf("\n") + 1);
  while (i < s.length) {
    const c = s[i];

    // A comment runs to the end of its line.
    if (c === "%" && s[i + 1] === "%") {
      const eol = s.indexOf("\n", i);
      const end = eol < 0 ? s.length : eol;
      out += s.slice(i, end);
      i = end;
      continue;
    }

    // Quoted text, and the `A@{ … }` shape syntax, are copied as written.
    if (c === '"') {
      const close = s.indexOf('"', i + 1);
      const end = close < 0 ? s.length : close + 1;
      out += s.slice(i, end);
      i = end;
      continue;
    }
    if (c === "@" && s[i + 1] === "{") {
      const close = s.indexOf("}", i);
      const end = close < 0 ? s.length : close + 1;
      out += s.slice(i, end);
      i = end;
      continue;
    }

    // An edge label: `-->|text|`, on one line.
    if (c === "|" && ARROW_END.test(currentLine())) {
      const close = s.indexOf("|", i + 1);
      const eol = s.indexOf("\n", i);
      if (close > 0 && (eol < 0 || close < eol)) {
        const label = s.slice(i + 1, close);
        const fixed = !ALREADY_QUOTED.test(label) && EDGE_NEEDS_QUOTING.test(label) ? quoteLabel(label) : label;
        out += "|" + fixed + "|";
        i = close + 1;
        continue;
      }
    }

    // A node's label: the shape opens right after the node id, or after
    // `subgraph id ` for a subgraph title.
    const afterId = i > 0 && /\w/.test(s[i - 1]);
    const subgraphTitle = c === "[" && SUBGRAPH_HEAD.test(currentLine());
    if ((afterId || subgraphTitle) && "[({>".includes(c)) {
      let done = false;
      for (const [open, closers] of SHAPES) {
        if (!s.startsWith(open, i) || (subgraphTitle && open !== "[")) continue;
        const from = i + open.length;
        for (const closer of closers) {
          // `>` also ends an arrow, so its flag shape is read on one line only.
          const end = labelEnd(s, from, closer, open === ">");
          if (end < 0) continue;
          out += open + fixFlowchartLabel(s.slice(from, end)) + closer;
          i = end + closer.length;
          done = true;
          break;
        }
        if (done) break;
      }
      if (done) continue;
    }

    out += c;
    i++;
  }
  return out;
}

// ── Other diagram types ─────────────────────────────────────

function repairOther(code: string): string {
  // Step 1: rectangular [...] labels.
  // `[^\]]*` stops at the first `]` and (unlike `.`) matches newlines, so a
  // multi-line label is captured in one pass. Edge labels use `-->|label|`,
  // with pipes outside any brackets, so this never touches them.
  const step1 = code.replace(/\[([^\]]*)\]/g, (match, inner: string) => {
    if (!NEEDS_QUOTING.test(inner)) return match;
    if (ALREADY_QUOTED.test(inner)) return "[" + joinLines(inner) + "]";
    return "[" + quoteLabel(joinLines(inner)) + "]";
  });

  // Step 2: pipe-delimited labels (-->|label|).
  // Labels are quoted by now, but a quoted one may contain a `|` of its own,
  // so this pass must not treat that as a delimiter. Matching `|…|` pairs
  // that contain no quote character keeps it to real labels.
  return step1.replace(/\|([^|"]*)\|/g, (match, inner: string) => {
    if (!/[{}]/.test(inner)) return match;
    if (ALREADY_QUOTED.test(inner)) return match;
    return "|" + quoteLabel(inner) + "|";
  });
}
