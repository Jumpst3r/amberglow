import { splitMath, type MathSegment } from "./mathDelimiters";

/**
 * Text that comes from a source rather than from the model: a passage quoted
 * from a paper, an abstract from a catalogue. It is plain text, not markdown,
 * but abstracts are often written in LaTeX, so its formulas are set as
 * formulas and the LaTeX that is not math reads as what it means:
 *
 * - `\emph{x}`, `\textit{x}`, `\textbf{x}` (and the other text-style
 *   commands, `{\em x}`, `{\bf x}`, …) show as `x`;
 * - `\%`, `\&`, `\_`, `\#`, `\$`, `\{` and `\}` show as the character;
 * - a `~` tie between two words (`Fig.~3`) is a non-breaking space; a `~`
 *   before a number ("~10 ms") still means "about" and stays;
 * - `---` is an em dash and `--` an en dash, except in a command-line flag
 *   (`--verbose`) or an arrow (`-->`);
 * - ``` ``quoted'' ``` uses curly quotes.
 *
 * None of this touches math, a link, or a code span written in backticks.
 */
export function prepareSourceText(text: string): MathSegment[] {
  const segments = splitMath(text);
  const state: CommandState = { depth: 0, open: [] };
  const out: MathSegment[] = [];
  for (const seg of segments) {
    if (seg.kind === "math") {
      out.push(seg);
      continue;
    }
    const t = punctuation(unwrapCommands(seg.text, state));
    if (t) out.push({ kind: "text", text: t });
  }
  return out;
}

/** The source text as it reads with no formulas set (see prepareSourceText). */
export function sourceTextPlain(segments: MathSegment[]): string {
  return segments.map((s) => (s.kind === "text" ? s.text : s.tex)).join("");
}

// ── Text-style commands ───────────────────────────────────────

// A command's braces may hold a formula, so they can open in one text
// segment and close in another: the brace depth carries across segments.
interface CommandState {
  depth: number;
  /** The depth outside each unwrapped command's braces, innermost last. */
  open: number[];
}

const TEXT_COMMAND = /\\(?:emph|textit|textbf|textrm|textsf|texttt|textsc|textsl|textup|textnormal|textmd|underline|mbox|text)\s*\{/y;
const STYLE_GROUP = /\{\\(?:em|it|bf|sc|sl|rm|sf|tt|itshape|bfseries|scshape)(?![A-Za-z])\s*/y;
const ESCAPED = new Set(["%", "&", "_", "#", "$", "{", "}"]);

function unwrapCommands(t: string, state: CommandState): string {
  let out = "";
  let i = 0;
  while (i < t.length) {
    const c = t[i];
    if (c === "\\") {
      TEXT_COMMAND.lastIndex = i;
      const m = TEXT_COMMAND.exec(t);
      if (m) {
        state.open.push(state.depth);
        state.depth++;
        i += m[0].length;
        continue;
      }
      if (ESCAPED.has(t[i + 1])) {
        out += t[i + 1];
        i += 2;
        continue;
      }
      out += c;
      i++;
      continue;
    }
    if (c === "{") {
      STYLE_GROUP.lastIndex = i;
      const m = STYLE_GROUP.exec(t);
      if (m) {
        state.open.push(state.depth);
        state.depth++;
        i += m[0].length;
        continue;
      }
      state.depth++;
      out += c;
      i++;
      continue;
    }
    if (c === "}") {
      if (state.open.length && state.open[state.open.length - 1] === state.depth - 1) {
        state.open.pop();
        state.depth--;
        i++;
        continue;
      }
      if (state.depth > 0) state.depth--;
      out += c;
      i++;
      continue;
    }
    out += c;
    i++;
  }
  return out;
}

// ── Dashes, ties and quotes ───────────────────────────────────

// Links and code spans are copied as written.
const PROTECTED = /(https?:\/\/\S+|www\.\S+|`[^`\n]+`)/;
const SPACE = /\s/;

function punctuation(t: string): string {
  const quoted = t.replace(/``/g, "\u201c").replace(/''/g, "\u201d");
  return quoted
    .split(PROTECTED)
    .map((part, i) => (i % 2 === 1 ? part : dashesAndTies(part)))
    .join("");
}

function dashesAndTies(t: string): string {
  return t
    .replace(/---/g, "\u2014")
    .replace(/--(?![->])/g, (m, offset: number, s: string) => {
      const before = s[offset - 1];
      const flag = (before === undefined || SPACE.test(before)) && /[A-Za-z]/.test(s[offset + 2] ?? "");
      return flag || before === "-" || before === "<" || before === "!" ? m : "\u2013";
    })
    .replace(/~/g, (m, offset: number, s: string) => {
      const before = s[offset - 1];
      const after = s[offset + 1];
      const tie = before !== undefined && after !== undefined && !SPACE.test(before) && !SPACE.test(after) && before !== "/";
      return tie ? "\u00a0" : m;
    });
}
