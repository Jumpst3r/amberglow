/**
 * A paper title as it should read on screen. Vendor specifications repeat ®
 * and ™ on every product name ("Intel® Trust Domain Extensions (Intel® TDX)
 * Module…"); in a list of five such titles the marks are noise, so they are
 * dropped for display only. Stored titles are unchanged.
 */
export function displayTitle(title: string | null | undefined): string {
  if (!title) return "";
  return title
    .replace(/\s*[®™℠]|\s*\((?:R|TM)\)(?=\s|$|[),.;:])/g, "")
    .replace(/\s{2,}/g, " ")
    .trim();
}

/**
 * The pages a paper's passages come from, best match first, as a short
 * label: "p. 152", "pp. 152, 160", "pp. 152, 160, 171 +5". The first page is
 * where opening the paper lands; showing it alone ("from p. 152") would read
 * as the start of a range.
 */
export function formatPages(pages: number[], shown = 3): string {
  const valid = pages.filter((p) => Number.isFinite(p) && p > 0);
  if (valid.length === 0) return "";
  if (valid.length === 1) return `p. ${valid[0]}`;
  const head = valid.slice(0, shown).join(", ");
  const rest = valid.length - shown;
  return `pp. ${head}${rest > 0 ? ` +${rest}` : ""}`;
}

/** A passage as a one-glance preview: whitespace collapsed, markup dropped. */
export function passagePreview(text: string, max = 220): string {
  const flat = text.replace(/[#*_`>|]+/g, " ").replace(/\s+/g, " ").trim();
  if (flat.length <= max) return flat;
  const cut = flat.slice(0, max);
  const space = cut.lastIndexOf(" ");
  return `${(space > max * 0.6 ? cut.slice(0, space) : cut).trimEnd()}…`;
}
