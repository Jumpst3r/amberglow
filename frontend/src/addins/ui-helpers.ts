import type { PaperNotice } from "./api";
import type { CslItem } from "../lib/csl";

export type Status = { kind: "idle" } | { kind: "busy"; text: string } | { kind: "ok"; text: string } | { kind: "error"; text: string };

/** Runs one document action, showing its progress and outcome. */
export type Run = (busyText: string, action: () => Promise<string>) => Promise<void>;

export const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;

/** Where the add-in's own pages live: the instance serving this pane. */
export const appUrl = (path: string) => `${window.location.origin}${path}`;

/**
 * A venue short enough to survive a narrow row: the acronym when the name
 * carries one ("… Security (CCS '25)" → "CCS '25"), else the name without
 * "Proceedings of the 2025 …" in front.
 */
export function shortVenue(venue: string | undefined): string {
  const v = (venue ?? "").trim();
  if (!v) return "";
  const acronym = v.match(/\(([A-Z][A-Za-z0-9&-]*[A-Z0-9](?:\s*['’]?\d{2,4})?)\)\s*$/);
  if (acronym) return acronym[1];
  return v
    .replace(/^(proceedings|proc\.?)(\s+of)?(\s+the)?\s+/i, "")
    .replace(/^(\d{4}\s+)?(\d+(st|nd|rd|th)\s+)?/i, "")
    .trim() || v;
}

/** "Hu et al. · 2021 · NeurIPS": one line, whatever the source, with the
 *  year ahead of the venue so a long venue is what the ellipsis eats. */
export function metaLine(authors: string[] | string | undefined, year: string | number | undefined, venue: string | undefined): string {
  const raw = typeof authors === "string" ? authors : "";
  const names = typeof authors === "string" ? surnames(raw) : (authors ?? []);
  const who = /\bet al\.?/i.test(raw) && names.length ? `${names[0]} et al.` : shortNames(names);
  return [who, year ? String(year) : "", shortVenue(venue)].filter(Boolean).join(" · ");
}

/** Surnames from "Edward J. Hu, Yelong Shen et al.". */
function surnames(raw: string): string[] {
  return raw.replace(/\bet al\.?/i, "").split(/[,;&]| and /).map(surname).filter(Boolean);
}

/** "Hu et al. · 2021 · NeurIPS" from stored CSL, for lists of cited papers. */
export function cslMeta(item: CslItem | Record<string, unknown> | undefined): { title: string; meta: string } {
  if (!item) return { title: "Unknown paper", meta: "" };
  const people = (item.author ?? item.editor) as { family?: string; literal?: string }[] | undefined;
  const names = (people ?? []).map((p) => p.family || p.literal).filter(Boolean) as string[];
  const year = (item.issued as { "date-parts"?: unknown[][] } | undefined)?.["date-parts"]?.[0]?.[0];
  const venue = typeof item["container-title"] === "string" ? item["container-title"] : "";
  return {
    title: typeof item.title === "string" && item.title ? item.title : "Untitled",
    meta: metaLine(names, year !== undefined ? String(year) : "", venue),
  };
}

/** Copies text, falling back to a selected textarea where the clipboard API
 *  is refused (some Office webviews). */
export async function copyText(text: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
    return;
  } catch {
    // fall through
  }
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("readonly", "");
  area.style.position = "fixed";
  area.style.opacity = "0";
  document.body.appendChild(area);
  area.select();
  const ok = document.execCommand("copy");
  area.remove();
  if (!ok) throw new Error("Copying was blocked. Try again, or use the web app's export.");
}

/** "Hu et al." / "Hu & Shen" / "Hu" from a list of surnames. */
function shortNames(names: string[]): string {
  if (names.length === 0) return "";
  if (names.length === 1) return names[0];
  if (names.length === 2) return `${names[0]} & ${names[1]}`;
  return `${names[0]} et al.`;
}

/** Words that belong to the surname that follows: "Emiliano De Cristofaro". */
const PARTICLES = new Set(["de", "del", "della", "der", "den", "da", "das", "di", "do", "dos", "du", "la", "le", "van", "von", "ter", "ten", "vander", "zu"]);

/** A surname from "Edward J. Hu" or "Jan De Meulemeester". */
function surname(name: string): string {
  const n = name.trim();
  if (!n) return "";
  const parts = n.split(/\s+/);
  let i = parts.length - 1;
  while (i > 1 && PARTICLES.has(parts[i - 1].toLowerCase())) i--;
  return parts.slice(i).join(" ");
}

/**
 * The bubble label for a paper in the citation bar, the way the citation
 * will read before the style decides: "Hu et al. 2021".
 */
export function shortCite(opts: { authors?: string; year?: string | number; title?: string }): string {
  const raw = opts.authors ?? "";
  const etAl = /\bet al\.?/i.test(raw);
  const names = surnames(raw);
  const who = etAl && names.length ? `${names[0]} et al.` : shortNames(names);
  const year = opts.year ? String(opts.year) : "";
  const label = [who, year].filter(Boolean).join(" ");
  if (label) return label;
  const t = opts.title ?? "";
  return t.length > 28 ? `${t.slice(0, 26)}…` : t || "Untitled";
}

/** The same label from stored CSL. */
export function shortCiteCsl(item: CslItem | Record<string, unknown> | undefined): string {
  if (!item) return "Unknown";
  const people = (item.author ?? item.editor) as { family?: string; literal?: string }[] | undefined;
  const names = (people ?? []).map((p) => p.family || p.literal).filter(Boolean) as string[];
  const year = (item.issued as { "date-parts"?: unknown[][] } | undefined)?.["date-parts"]?.[0]?.[0];
  const label = [shortNames(names), year !== undefined ? String(year) : ""].filter(Boolean).join(" ");
  if (label) return label;
  const t = typeof item.title === "string" ? item.title : "";
  return t.length > 28 ? `${t.slice(0, 26)}…` : t || "Untitled";
}

/** "p. 12", "ch. 3" for a bubble, from a locator and its label. */
export function locatorShort(label: string | undefined, locator: string | undefined): string {
  if (!locator?.trim()) return "";
  const abbr: Record<string, string> = {
    page: "p.", chapter: "ch.", section: "§", paragraph: "para.", figure: "fig.", table: "tbl.",
    equation: "eq.", line: "l.", note: "n.", volume: "vol.",
  };
  return `${abbr[label ?? "page"] ?? ""} ${locator.trim()}`.trim();
}

/** For the status after a refresh: " 1 cited paper is retracted. 2 preprints have a published version." */
export function noticeSummary(cited: string[], notices: Record<string, PaperNotice>): string {
  const retracted = cited.filter((id) => notices[id]?.retraction).length;
  const published = cited.filter((id) => notices[id]?.published_version && !notices[id]?.retraction).length;
  let out = "";
  if (retracted) out += ` ${plural(retracted, "cited paper")} ${retracted === 1 ? "has" : "have"} a retraction or editorial notice.`;
  if (published) out += ` ${plural(published, "cited preprint")} ${published === 1 ? "has" : "have"} a published version.`;
  return out;
}
