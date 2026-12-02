import type { AcademicVenue } from "../types/library";

/**
 * Extract a short, canonical name for a venue from a verbose DBLP-style string.
 *
 * Strategy 1 – acronym-near-year extraction:
 *   Find the first all-caps token (≥2 chars) that appears just before a 4-digit year,
 *   optionally separated by title-case words.  Examples:
 *     "19th Annual … NDSS 2012, San Diego …"                 → "NDSS"
 *     "28th USENIX Security Symposium, USENIX Security 2019" → "USENIX"
 *     "Advances in Cryptology - EUROCRYPT 2017 - 36th …"    → "EUROCRYPT"
 *     "Advances in Cryptology - ASIACRYPT 2010 - 16th …"    → "ASIACRYPT"
 *     "The Thirteenth … ICLR 2025, Singapore …"             → "ICLR"
 *
 * Strategy 2 – leading-ordinal strip (fallback):
 *   Remove a leading ordinal number so "23rd USENIX …" → "USENIX …"
 */
export function normalizeVenueName(venue: string): string {
  const v = venue.trim();

  // Strategy 1: pick up the all-caps acronym that sits just before a year.
  const m = v.match(/\b([A-Z]{2,})(?:\s+[A-Z][a-z]+)*\s+\d{4}\b/);
  if (m) return m[1];

  // Strategy 2: strip a leading ordinal prefix.
  return v.replace(/^\d+(?:st|nd|rd|th)\s+/i, "").trim();
}

// Generic words that appear in many venue names — matching them alone is meaningless.
const STOP_WORDS = new Set([
  "conference", "symposium", "workshop", "proceedings", "annual",
  "international", "on", "of", "and", "the", "for", "in", "to", "a", "an",
  "association", "society",
]);

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/**
 * Tokenize a venue phrase into significant lowercase tokens.
 * "&" is treated as a connector inside a token (so "S&P" → "sp").
 * Generic English / venue-structure words are dropped.
 */
function tokenizePhrase(phrase: string): string[] {
  return phrase
    .toLowerCase()
    .split(/[^a-z0-9&]+/)
    .map((t) => t.replace(/&/g, ""))
    .filter((t) => t.length >= 2 && !STOP_WORDS.has(t));
}

/**
 * Returns true if every significant token of `phrase` appears in `pv` at a
 * word-prefix boundary (so "sec" matches "security" but not "forensics").
 */
function phraseMatches(pv: string, phrase: string): boolean {
  const tokens = tokenizePhrase(phrase);
  if (tokens.length === 0) return false;
  for (const tok of tokens) {
    const re = new RegExp(`\\b${escapeRegExp(tok)}`);
    if (!re.test(pv)) return false;
  }
  return true;
}

/**
 * Match a paper's raw venue string against a taxonomy venue.
 *
 * A taxonomy venue matches when ALL significant tokens of one of its
 * candidate phrases (each comma/slash-separated abbreviation alternative,
 * or the full name) appear in the paper venue with word-prefix boundaries.
 *
 * Examples (taxonomy = "USENIX Security Symposium" / "USENIX Sec"):
 *   ✓ "28th USENIX Security Symposium, USENIX Security 2019, …"
 *   ✗ "Proceedings of the 2018 USENIX Annual Technical Conference, USENIX ATC 2018, …"
 *   ✗ "IEEE Trans. Inf. Forensics Secur."
 *   ✗ "7th ACM Symposium on … Communications Security, ASIACCS '12, …"
 */
export function venueMatchesTaxonomyVenue(paperVenue: string, tv: AcademicVenue): boolean {
  if (!paperVenue) return false;
  const pv = paperVenue.toLowerCase();

  if (tv.abbreviation) {
    for (const alt of tv.abbreviation.split(/[,/]+/)) {
      if (phraseMatches(pv, alt)) return true;
    }
  }
  if (tv.name && phraseMatches(pv, tv.name)) return true;
  return false;
}
