// ── Fuzzy matching ────────────────────────────────────────────
//
// Library search is a filter people type into while they are looking at the
// list, so it has to forgive the way titles are actually written down:
// punctuation ("AEX-Notify" vs "aex notify"), partial words ("notif"), a
// dropped character ("notfy"). A plain `includes` answers none of those, and a
// pure subsequence match answers all of them far too generously — "art" would
// hit half a library.
//
// So the matcher is a ladder: each rung is a weaker kind of evidence and scores
// lower than the one above it. The score is what orders the results, and the
// bottom rung is deliberately hard to reach, because a loose match that ranks
// first is worse than no match at all.

/** Lowercase, strip diacritics, and reduce every separator to a single space. */
export function normalizeText(input: string): string {
  return input
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, " ")
    .trim();
}

/** Levenshtein distance, abandoned as soon as it cannot come in under `max`. */
export function boundedEditDistance(a: string, b: string, max: number): number {
  if (a === b) return 0;
  if (Math.abs(a.length - b.length) > max) return max + 1;
  // Two rolling rows — the full matrix is never needed for a distance-only answer.
  let prev = new Array<number>(b.length + 1);
  let cur = new Array<number>(b.length + 1);
  for (let j = 0; j <= b.length; j++) prev[j] = j;
  for (let i = 1; i <= a.length; i++) {
    cur[0] = i;
    let rowMin = cur[0];
    for (let j = 1; j <= b.length; j++) {
      const cost = a.charCodeAt(i - 1) === b.charCodeAt(j - 1) ? 0 : 1;
      cur[j] = Math.min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + cost);
      if (cur[j] < rowMin) rowMin = cur[j];
    }
    if (rowMin > max) return max + 1;
    const swap = prev; prev = cur; cur = swap;
  }
  return prev[b.length];
}

/** How much slack a token of this length earns. Short words get none: at three
 *  characters, one edit is a different word. */
function editBudget(len: number): number {
  if (len >= 8) return 2;
  if (len >= 4) return 1;
  return 0;
}

/** True when `query` is a subsequence of `text` (same order, gaps allowed). */
function isSubsequence(query: string, text: string): boolean {
  let qi = 0;
  for (let ti = 0; ti < text.length && qi < query.length; ti++) {
    if (text.charCodeAt(ti) === query.charCodeAt(qi)) qi++;
  }
  return qi === query.length;
}

/** Length of the longest run of query characters matched back-to-back in the
 *  text. A subsequence that stays together is a real match; one scattered a
 *  character at a time across a title is noise. */
function longestRun(query: string, text: string): number {
  let qi = 0;
  let run = 0;
  let best = 0;
  let prevTi = -2;
  for (let ti = 0; ti < text.length && qi < query.length; ti++) {
    if (text.charCodeAt(ti) === query.charCodeAt(qi)) {
      run = ti === prevTi + 1 ? run + 1 : 1;
      if (run > best) best = run;
      prevTi = ti;
      qi++;
    }
  }
  return qi === query.length ? best : 0;
}

/**
 * Score how well `query` matches `text`. 0 means no match; larger is better.
 *
 * The rungs, highest first:
 *   1000  the text starts with the query
 *    900  the query appears in the text as written (later start = lower score)
 *    800  it appears once the separators are removed ("notif" → "aex-notify")
 *    700  every query word is the start of a word in the text
 *    600  every query word appears somewhere inside a word of the text
 *    450  every query word is within one or two edits of a word ("notfy")
 *    300  the query survives only as a run-heavy subsequence
 */
export function fuzzyScore(query: string, text: string): number {
  if (!query) return 0;
  const t = normalizeText(text);
  const q = normalizeText(query);
  if (!t || !q) return 0;

  if (t.startsWith(q)) return 1000;

  const at = t.indexOf(q);
  if (at >= 0) {
    // A hit at the start of any word beats one buried mid-word.
    const onBoundary = t.charCodeAt(at - 1) === 32;
    return 900 - Math.min(at, 60) + (onBoundary ? 30 : 0);
  }

  const tCompact = t.replace(/ /g, "");
  const qCompact = q.replace(/ /g, "");
  const compactAt = tCompact.indexOf(qCompact);
  if (compactAt >= 0) return 800 - Math.min(compactAt, 60);

  const qTokens = q.split(" ").filter(Boolean);
  const tTokens = t.split(" ").filter(Boolean);

  if (qTokens.every((qt) => tTokens.some((tt) => tt.startsWith(qt)))) return 700;
  if (qTokens.every((qt) => tTokens.some((tt) => tt.includes(qt)))) return 600;

  const nearMiss = qTokens.every((qt) => {
    const budget = editBudget(qt.length);
    if (budget === 0) return false;
    return tTokens.some((tt) => {
      // Compare against the head of a longer word so a prefix typo still lands:
      // "notfy" against "notify" rather than against "notifying".
      const head = tt.length > qt.length + budget ? tt.slice(0, qt.length + budget) : tt;
      return boundedEditDistance(qt, head, budget) <= budget;
    });
  });
  if (nearMiss) return 450;

  // Last rung, and the strictest guard: a scattered subsequence is only a match
  // when most of the query landed in one piece.
  if (qCompact.length >= 4 && isSubsequence(qCompact, tCompact)) {
    const run = longestRun(qCompact, tCompact);
    if (run >= Math.ceil(qCompact.length * 0.6)) return 300 + run;
  }

  return 0;
}

/** True when `query` matches `text` at all. */
export function fuzzyMatches(query: string, text: string): boolean {
  return fuzzyScore(query, text) > 0;
}

/** Plain, punctuation-tolerant containment — for fields where a loose match
 *  would be noise (authors, venues, identifiers) but "St Pierre" should still
 *  find "St. Pierre". */
export function looseIncludes(query: string, text: string): boolean {
  const q = normalizeText(query);
  if (!q) return false;
  const t = normalizeText(text);
  if (!t) return false;
  return t.includes(q) || t.replace(/ /g, "").includes(q.replace(/ /g, ""));
}

/** Fold one character the way normalizeText does, keeping a 1:1 mapping to
 *  the original string so match positions can be drawn on the title as
 *  written. Separators fold to a space. */
function foldChar(ch: string): string {
  const base = ch.normalize("NFD").replace(/[̀-ͯ]/g, "").toLowerCase();
  const c = base[0] ?? " ";
  return /[a-z0-9]/.test(c) ? c : " ";
}

/**
 * The spans of `text` that `query` matched, as [start, end) pairs, for
 * drawing the match in a result list. It follows the same evidence as
 * fuzzyScore, loosely: each query word where it appears (preferring the start
 * of a word), else the query's characters as a subsequence. Purely
 * presentational — an empty result just means nothing is highlighted.
 */
export function fuzzyHighlight(query: string, text: string): [number, number][] {
  const folded = Array.from(text, foldChar).join("");
  // Array.from splits by code point; keep indices in UTF-16 units to match `text`.
  if (folded.length !== text.length) return [];
  const tokens = normalizeText(query).split(" ").filter(Boolean);
  if (tokens.length === 0) return [];

  const ranges: [number, number][] = [];
  const whole = normalizeText(query);
  // First occurrence at the start of a word, else the first anywhere.
  const findWord = (needle: string): number => {
    for (let at = folded.indexOf(needle); at >= 0; at = folded.indexOf(needle, at + 1)) {
      if (at === 0 || folded[at - 1] === " ") return at;
    }
    return folded.indexOf(needle);
  };

  const wholeAt = findWord(whole);
  if (wholeAt >= 0) {
    ranges.push([wholeAt, wholeAt + whole.length]);
  } else {
    let allFound = true;
    for (const t of tokens) {
      const at = findWord(t);
      if (at < 0) { allFound = false; break; }
      ranges.push([at, at + t.length]);
    }
    if (!allFound) {
      ranges.length = 0;
      // Initials: mark the first letter of each word they came from.
      const q0 = whole.replace(/ /g, "");
      const starts: number[] = [];
      for (let i = 0; i < folded.length; i++) {
        if (folded[i] !== " " && (i === 0 || folded[i - 1] === " ")) starts.push(i);
      }
      const initialsText = starts.map((i) => folded[i]).join("");
      const ia = initialsText.indexOf(q0);
      if (q0.length >= 2 && ia >= 0) {
        return starts.slice(ia, ia + q0.length).map((i) => [i, i + 1] as [number, number]);
      }
      // Subsequence: mark each matched character.
      const q = whole.replace(/ /g, "");
      let qi = 0;
      for (let i = 0; i < folded.length && qi < q.length; i++) {
        if (folded[i] === q[qi]) { ranges.push([i, i + 1]); qi++; }
      }
      if (qi < q.length) return [];
    }
  }

  ranges.sort((a, b) => a[0] - b[0]);
  const merged: [number, number][] = [];
  for (const r of ranges) {
    const last = merged[merged.length - 1];
    if (last && r[0] <= last[1]) last[1] = Math.max(last[1], r[1]);
    else merged.push([r[0], r[1]]);
  }
  return merged;
}

/** First letters of each word: "Dense Passage Retrieval" → "dpr". */
function initials(normalized: string): string {
  return normalized.split(" ").filter(Boolean).map((w) => w[0]).join("");
}

/**
 * Scores below this are a skeleton or scattered match: worth showing when
 * nothing better turned up, noise beside a real hit.
 */
export const WEAK_MATCH = 230;

/**
 * fuzzyScore, plus the shortcuts people type into a picker they are steering
 * by keyboard: initials ("dpr" → Dense Passage Retrieval) and abbreviations
 * that keep a word's skeleton ("rtrv" → retrieval). These sit below every
 * fuzzyScore rung, so they only fill an otherwise empty or thin list; a list
 * of a few dozen items can afford the generosity a library filter cannot.
 */
export function fuzzyScoreLoose(query: string, text: string): number {
  const strict = fuzzyScore(query, text);
  if (strict > 0) return strict;
  const q = normalizeText(query).replace(/ /g, "");
  const t = normalizeText(text);
  if (q.length < 2 || !t) return 0;

  const init = initials(t);
  if (init.startsWith(q)) return 260;
  if (q.length >= 3 && init.includes(q)) return 240;

  // A skeleton: every character in order, starting at the start of a word,
  // most of them inside a single word. Three letters are too few to tell a
  // skeleton from coincidence ("rag" is in "reasoning"), so it takes four.
  if (q.length >= 4) {
    for (const word of t.split(" ")) {
      if (word[0] === q[0] && isSubsequence(q, word)) return 220;
    }
    const tCompact = t.replace(/ /g, "");
    if (q.length >= 5 && isSubsequence(q, tCompact) && t.split(" ").some((w) => w[0] === q[0])) return 120;
  }
  return 0;
}
