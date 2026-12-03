/**
 * The standalone author page. `doi` is the paper the name was read off: with
 * it the page lists that paper's author, not everyone who shares the name.
 */
export function authorPageUrl(name: string, doi?: string | null): string {
  const base = `/library/author/${encodeURIComponent(name)}`;
  return doi ? `${base}?doi=${encodeURIComponent(doi)}` : base;
}

export function splitAuthors(value: string): string[] {
  if (!value) return [];
  return value
    .split(/;|,|\s+and\s+/i)
    .map((s) => s.trim())
    .filter((s) => s.length > 0);
}

/** "Stephan van Schaik" → "van Schaik"; "Aner Ben-Efraim" → "Ben-Efraim". The
 *  family name is the last word plus any lower-case particles before it. */
export function familyName(name: string, literal?: ReadonlySet<string>): string {
  // An institution ("World Health Organization") or a mononym has no family
  // name to pick out: it is shown whole.
  if (literal?.has(name.trim())) return name.trim();
  const parts = name.trim().split(/\s+/);
  if (parts.length <= 1) return name.trim();
  let i = parts.length - 1;
  while (i > 1 && /^[a-z]/.test(parts[i - 1])) i--;
  return parts.slice(i).join(" ");
}

/** An author list the way a citation's short form says it, for a line that
 *  has no room for all of them: "Vaswani", "Vaswani & Shazeer",
 *  "Vaswani et al." A full list truncated mid-name ("Jakob Usz…") tells the
 *  reader less than this does in fewer characters. */
export function shortAuthors(value: string, literal?: ReadonlySet<string>): string {
  const names = splitAuthors(value);
  if (names.length === 0) return "";
  const first = familyName(names[0], literal);
  if (names.length === 1) return first;
  if (names.length === 2) return `${first} & ${familyName(names[1], literal)}`;
  return `${first} et al.`;
}

/** The names among a paper's creators that are institutional or mononymous
 *  (a `literal` creator), which a short byline must not cut to a last word. */
export function literalNames(creators?: { literal?: string }[] | null): ReadonlySet<string> | undefined {
  const names = (creators ?? []).map((c) => c.literal?.trim()).filter((n): n is string => !!n);
  return names.length ? new Set(names) : undefined;
}
