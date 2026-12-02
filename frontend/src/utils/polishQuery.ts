/**
 * Typographic polish for user queries as displayed in the conversation view.
 * Display-only — the stored query is never modified.
 */

/** Words that open a direct question; used to decide whether to append "?". */
const INTERROGATIVES = new Set([
  "what", "why", "how", "when", "where", "which", "who", "whose", "whom",
  "can", "could", "should", "would", "will", "shall",
  "is", "are", "was", "were", "am",
  "do", "does", "did", "has", "have", "had",
  "may", "might", "must",
]);

export function polishQuery(raw: string): string {
  let q = raw.trim().replace(/\s+/g, " ");
  if (!q) return q;

  // Capitalize the first letter (skipping any leading quotes/brackets).
  q = q.replace(/^([^a-zA-Z]*)([a-z])/, (_, pre: string, ch: string) => pre + ch.toUpperCase());

  // Standalone pronoun "i" → "I" (also i'm / i've / i'll / i'd).
  q = q.replace(/(^|\s)i(?=[\s']|$)/g, "$1I");

  // Direct questions without terminal punctuation get a question mark.
  if (!/[.?!…]$/.test(q)) {
    const firstWord = q.split(" ")[0].toLowerCase().replace(/[^a-z']/g, "");
    if (INTERROGATIVES.has(firstWord)) q += "?";
  }

  return q;
}
