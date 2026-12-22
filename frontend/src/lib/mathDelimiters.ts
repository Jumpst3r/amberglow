/**
 * Prepares model markdown for remark-math, which reads `$…$` and `$$…$$`.
 *
 * - Model text sometimes writes math in LaTeX's own delimiters, `\(…\)` and
 *   `\[…\]`. Markdown reads `\(` as an escaped bracket, so "\(\tau = 0.2\)"
 *   shows as "(\tau = 0.2)": these are rewritten into `$…$` and `$$…$$`.
 * - remark-math reads any two `$` as inline math, so "costs $500 and under
 *   $1000" shows "500 and under" as a formula. A single `$` is kept as a math
 *   delimiter only by Pandoc's rule: the opening `$` is followed by a
 *   non-space character, and the closing `$` (the next unescaped `$`) is
 *   preceded by a non-space character and not followed by a digit. Every other
 *   `$` is escaped as `\$`, so it shows as text. `$$…$$` is left alone.
 *
 * Code spans, fenced code (an unclosed fence runs to the end, as it does while
 * an answer streams in), `[^N|quote]` citation markers and escapes such as
 * `\$` are copied unchanged.
 */
export function normalizeMathDelimiters(markdown: string): string {
  const s = markdown;
  let out = "";
  let i = 0;
  while (i < s.length) {
    const c = s[i];

    if ((c === "`" || c === "~") && atLineStart(s, i)) {
      const end = fencedCodeEnd(s, i);
      if (end > 0) {
        out += s.slice(i, end);
        i = end;
        continue;
      }
    }

    if (c === "`") {
      const end = codeSpanEnd(s, i);
      out += s.slice(i, end);
      i = end;
      continue;
    }

    if (c === "[") {
      CITATION_MARKER.lastIndex = i;
      const m = CITATION_MARKER.exec(s);
      if (m) {
        out += m[0];
        i += m[0].length;
        continue;
      }
    }

    if (c === "\\") {
      LATEX_MATH.lastIndex = i;
      const m = LATEX_MATH.exec(s);
      if (m) {
        out += m[1] !== undefined ? `$$${m[1].trim()}$$` : `$${m[2].trim()}$`;
        i += m[0].length;
        continue;
      }
      // Any other escape, \$ included, stays as written.
      out += s.slice(i, i + 2);
      i += 2;
      continue;
    }

    if (c === "$") {
      if (s[i + 1] === "$") {
        const close = findUnescaped(s, "$$", i + 2);
        const end = close < 0 ? i + 2 : close + 2;
        out += s.slice(i, end);
        i = end;
        continue;
      }
      const close = inlineMathClose(s, i);
      if (close > 0) {
        out += s.slice(i, close + 1);
        i = close + 1;
        continue;
      }
      out += "\\$";
      i += 1;
      continue;
    }

    out += c;
    i += 1;
  }
  return out;
}

/** A run of plain text, or a formula with its delimiters taken off. */
/**
 * Markdown cut into prose and fenced code blocks, in order; joined back it
 * is the input. A fenced block (an unclosed one runs to the end, as it does
 * while an answer streams in) is one segment, fences included, so a pass
 * meant for prose can leave code and diagrams exactly as written.
 */
export function splitFencedCode(markdown: string): { text: string; fenced: boolean }[] {
  const out: { text: string; fenced: boolean }[] = [];
  let from = 0;
  for (let i = 0; i < markdown.length; i++) {
    const c = markdown[i];
    if ((c !== "`" && c !== "~") || !atLineStart(markdown, i)) continue;
    const end = fencedCodeEnd(markdown, i);
    if (end <= 0) continue;
    if (i > from) out.push({ text: markdown.slice(from, i), fenced: false });
    out.push({ text: markdown.slice(i, end), fenced: true });
    from = end;
    i = end - 1;
  }
  if (from < markdown.length) out.push({ text: markdown.slice(from), fenced: false });
  return out;
}

export type MathSegment =
  | { kind: "text"; text: string }
  | { kind: "math"; tex: string; display: boolean };

/**
 * Plain text, such as a quote from a paper or an abstract from a catalogue,
 * split into its text and its formulas by the rules normalizeMathDelimiters
 * applies to markdown: `$…$` by Pandoc's rule, `$$…$$`, `\(…\)` and `\[…\]`.
 * Plain text has no code spans or citation markers, so backticks and brackets
 * are text. Every other backslash escape (`\$` included) is left in the text
 * as written, for the caller to read.
 */
export function splitMath(s: string): MathSegment[] {
  const out: MathSegment[] = [];
  let text = "";
  const math = (tex: string, display: boolean) => {
    if (text) out.push({ kind: "text", text });
    text = "";
    out.push({ kind: "math", tex, display });
  };
  let i = 0;
  while (i < s.length) {
    const c = s[i];
    if (c === "\\") {
      LATEX_MATH.lastIndex = i;
      const m = LATEX_MATH.exec(s);
      if (m) {
        math((m[1] ?? m[2]).trim(), m[1] !== undefined);
        i += m[0].length;
        continue;
      }
      text += s.slice(i, i + 2);
      i += 2;
      continue;
    }
    if (c === "$") {
      if (s[i + 1] === "$") {
        const close = findUnescaped(s, "$$", i + 2);
        const tex = close < 0 ? "" : s.slice(i + 2, close).trim();
        if (tex) {
          math(tex, true);
          i = close + 2;
        } else {
          text += "$$";
          i += 2;
        }
        continue;
      }
      const close = inlineMathClose(s, i, false);
      if (close > 0) {
        math(s.slice(i + 1, close), false);
        i = close + 1;
        continue;
      }
    }
    text += c;
    i += 1;
  }
  if (text) out.push({ kind: "text", text });
  return out;
}

// The app's citation marker, `[^3|quoted passage]`: its quote is matched
// against the source as written, so nothing in it may change.
const CITATION_MARKER = /\[\^\d+\s*\|.*?\]/y;
// `\[…\]` (group 1) or `\(…\)` (group 2).
const LATEX_MATH = /\\\[([\s\S]+?)\\\]|\\\(([\s\S]+?)\\\)/y;
const FENCE_OPEN = / {0,3}(`{3,}|~{3,})/y;

function atLineStart(s: string, i: number): boolean {
  let j = i - 1;
  while (j >= 0 && s[j] === " ") j--;
  return (j < 0 || s[j] === "\n") && i - j - 1 <= 3;
}

/** End of the fenced code block opening at i, or 0 if i opens none. */
function fencedCodeEnd(s: string, i: number): number {
  const lineStart = s.lastIndexOf("\n", i - 1) + 1;
  FENCE_OPEN.lastIndex = lineStart;
  const m = FENCE_OPEN.exec(s);
  if (!m || lineStart + m[0].length - m[1].length !== i) return 0;
  const fence = m[1];
  // A backtick fence's info string may not contain a backtick.
  const firstLineEnd = s.indexOf("\n", i);
  if (fence[0] === "`" && s.slice(i + fence.length, firstLineEnd < 0 ? s.length : firstLineEnd).includes("`")) return 0;
  if (firstLineEnd < 0) return s.length;
  const closing = new RegExp(`\\n {0,3}${fence[0] === "`" ? "`" : "~"}{${fence.length},}[ \\t]*(?=\\n|$)`, "g");
  closing.lastIndex = firstLineEnd;
  const close = closing.exec(s);
  return close ? close.index + close[0].length : s.length;
}

/** End of the code span opening at i; an unmatched backtick run is text. */
function codeSpanEnd(s: string, i: number): number {
  let n = 0;
  while (s[i + n] === "`") n++;
  let j = i + n;
  while (j < s.length) {
    const k = s.indexOf("`", j);
    if (k < 0) break;
    let m = 0;
    while (s[k + m] === "`") m++;
    if (m === n) return k + m;
    j = k + m;
  }
  return i + n;
}

function findUnescaped(s: string, needle: string, from: number): number {
  for (let j = from; j < s.length; j++) {
    if (s[j] === "\\") {
      j++;
      continue;
    }
    if (s.startsWith(needle, j)) return j;
  }
  return -1;
}

const SPACE = /\s/;
const DIGIT = /[0-9]/;

/**
 * Index of the `$` closing the inline math that the `$` at i opens, or -1 if
 * it opens none. The closer is the next unescaped `$` in the same paragraph,
 * before any code span or citation marker (in markdown; plain text has none).
 */
function inlineMathClose(s: string, i: number, markdown = true): number {
  const next = s[i + 1];
  if (next === undefined || SPACE.test(next)) return -1;
  for (let j = i + 1; j < s.length; j++) {
    const c = s[j];
    if (c === "\\") {
      j++;
      continue;
    }
    if (markdown && c === "`") return -1;
    if (markdown && c === "[" && s[j + 1] === "^") return -1;
    if (c === "\n") {
      let k = j + 1;
      while (s[k] === " " || s[k] === "\t") k++;
      if (k >= s.length || s[k] === "\n") return -1;
    }
    if (c === "$") {
      if (SPACE.test(s[j - 1])) return -1;
      const after = s[j + 1];
      if (after !== undefined && DIGIT.test(after)) return -1;
      return j;
    }
  }
  return -1;
}
