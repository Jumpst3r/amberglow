import type { CslItem } from "../lib/csl";

// The papers a document cites, as BibTeX or RIS, from the CSL-JSON the
// document already holds: what a co-author needs to move the references into
// LaTeX, Zotero or EndNote, with no library access.

interface Name {
  family?: string;
  given?: string;
  literal?: string;
}

const str = (v: unknown): string => (typeof v === "string" ? v : typeof v === "number" ? String(v) : "");

function year(item: CslItem): string {
  const parts = (item.issued as { "date-parts"?: unknown[][] } | undefined)?.["date-parts"]?.[0];
  return parts?.[0] !== undefined ? String(parts[0]) : "";
}

/** A CSL date ("accessed", "issued") as "YYYY-MM-DD", as far as it goes. */
function isoDate(item: CslItem, field: "accessed" | "issued"): string {
  const parts = (item[field] as { "date-parts"?: unknown[][] } | undefined)?.["date-parts"]?.[0];
  if (!parts?.length) return "";
  return parts.map((p, i) => (i === 0 ? String(p) : String(p).padStart(2, "0"))).join("-");
}

const WEB_TYPES = new Set(["webpage", "post-weblog", "post"]);

function names(item: CslItem, field: "author" | "editor"): Name[] {
  return Array.isArray(item[field]) ? (item[field] as Name[]) : [];
}

// How each CSL type is written, as the library's own exports write it
// (backend bibgen/itemtype.go): classic BibTeX's entry types, RIS's TY tags.
const BIBTEX_TYPES: Record<string, string> = {
  "article-journal": "article",
  "article-magazine": "article",
  "article-newspaper": "article",
  "paper-conference": "inproceedings",
  book: "book",
  chapter: "incollection",
  "entry-encyclopedia": "incollection",
  "entry-dictionary": "incollection",
  thesis: "phdthesis",
  report: "techreport",
  standard: "techreport",
  manuscript: "unpublished",
};

const RIS_TYPES: Record<string, string> = {
  "article-journal": "JOUR",
  "article-magazine": "MGZN",
  "article-newspaper": "NEWS",
  "paper-conference": "CPAPER",
  article: "UNPB",
  book: "BOOK",
  chapter: "CHAP",
  "entry-encyclopedia": "ENCYC",
  "entry-dictionary": "DICT",
  thesis: "THES",
  report: "RPRT",
  standard: "STAND",
  speech: "SLIDE",
  manuscript: "UNPB",
  patent: "PAT",
  dataset: "DATA",
  software: "COMP",
  motion_picture: "VIDEO",
  broadcast: "SOUND",
  song: "SOUND",
  personal_communication: "PCOMM",
  graphic: "ART",
  map: "MAP",
  webpage: "ELEC",
  "post-weblog": "BLOG",
  post: "ELEC",
};

// The CSL types whose number is a periodical's issue; any other number (a
// report's, a standard's, a patent's) is the work's own.
const PERIODICAL_TYPES = new Set(["article-journal", "article-magazine", "article-newspaper", "paper-conference"]);

/** "2021/12/07/" as RIS dates are written, from "2021-12-07". */
function risDate(iso: string): string {
  return iso ? `${iso.replace(/-/g, "/")}${"/".repeat(4 - iso.split("-").length)}` : "";
}

function bibtexEscape(s: string): string {
  return s.replace(/([&%$#_])/g, "\\$1");
}

/** A cite key: the stored one, else surname + year + first title word. */
function citeKey(item: CslItem, taken: Set<string>): string {
  const stored = str(item["citation-key"]);
  const first = names(item, "author")[0] ?? names(item, "editor")[0];
  const base =
    stored ||
    [first?.family ?? first?.literal ?? "anon", year(item), str(item.title).split(/\s+/)[0] ?? ""]
      .join("")
      .toLowerCase()
      .normalize("NFKD")
      .replace(/[^a-z0-9]/g, "");
  let key = base || "ref";
  for (let n = 2; taken.has(key); n++) key = `${base}${n}`;
  taken.add(key);
  return key;
}

function bibName(n: Name): string {
  if (n.literal) return `{${n.literal}}`;
  return [n.family, n.given].filter(Boolean).join(", ");
}

/** A web page as @misc, the way the library's own BibTeX writes one: the
 *  address in howpublished, the site and the day it was read in the note. */
function webBibtex(item: CslItem, key: string): string {
  const url = str(item.URL);
  const accessed = isoDate(item, "accessed");
  const site = str(item["container-title"]);
  const note = [site, accessed && url ? `Accessed: ${accessed}` : ""].filter(Boolean).join(". ");
  const fields: [string, string][] = [
    ["title", bibtexEscape(str(item.title))],
    ["author", bibtexEscape(names(item, "author").map(bibName).join(" and "))],
    ["howpublished", url ? `\\url{${url.replace(/[{}\\]/g, encodeURIComponent).replace(/([%#])/g, "\\$1")}}` : ""],
    ["year", year(item)],
    ["note", bibtexEscape(note)],
  ];
  const body = fields.filter(([, v]) => v).map(([k, v]) => `  ${k} = {${v}}`).join(",\n");
  return `@misc{${key},\n${body}\n}`;
}

export function toBibtex(items: CslItem[]): string {
  const taken = new Set<string>();
  return items
    .map((item) => {
      if (WEB_TYPES.has(item.type)) return webBibtex(item, citeKey(item, taken));
      const type = BIBTEX_TYPES[item.type] ?? "misc";
      const container = str(item["container-title"]);
      const event = str(item["event-title"]) || str(item.event);
      const publisher = str(item.publisher);
      const url = str(item.URL);
      // A report, standard or other work read online is cited with the day
      // it was read, as a web page is.
      const accessed = url ? isoDate(item, "accessed") : "";
      const genre = str(item.genre) || (item.type === "standard" ? "Standard" : "");
      const venueField = type === "article" ? "journal" : type === "inproceedings" || type === "incollection" ? "booktitle" : "";
      const fields: [string, string][] = [
        ["title", str(item.title)],
        ["author", names(item, "author").map(bibName).join(" and ")],
        ["editor", names(item, "editor").map(bibName).join(" and ")],
        [venueField || "journal", venueField ? container : ""],
        // A talk's event is where @misc says it was given; otherwise a
        // @misc names its container there.
        ["howpublished", type === "misc" ? [event || container, str(item["event-place"])].filter(Boolean).join(", ") : ""],
        ["year", year(item)],
        ["volume", str(item.volume)],
        ["number", PERIODICAL_TYPES.has(item.type) ? str(item.issue) || str(item.number) : str(item.number)],
        ["pages", str(item.page).replace(/[-–]+/, "--")],
        ["edition", str(item.edition)],
        ["series", str(item["collection-title"])],
        // A report is issued by an institution and a thesis awarded by a
        // school: the fields their entry types require.
        ["institution", type === "techreport" ? publisher : ""],
        ["school", type === "phdthesis" ? publisher : ""],
        ["publisher", type === "techreport" || type === "phdthesis" ? "" : publisher],
        ["type", type === "techreport" || type === "phdthesis" ? genre : ""],
        ["address", str(item["publisher-place"])],
        ["version", str(item.version)],
        ["isbn", str(item.ISBN)],
        ["doi", str(item.DOI)],
        ["url", url],
        ["urldate", accessed],
        ["note", accessed ? `Accessed: ${accessed}` : ""],
      ];
      const body = fields
        .filter(([, v]) => v)
        .map(([k, v]) => `  ${k} = {${k === "url" || k === "doi" ? v : bibtexEscape(v)}}`)
        .join(",\n");
      return `@${type}{${citeKey(item, taken)},\n${body}\n}`;
    })
    .join("\n\n");
}

export function toRis(items: CslItem[]): string {
  return items
    .map((item) => {
      const lines: [string, string][] = [["TY", RIS_TYPES[item.type] ?? "GEN"]];
      for (const n of names(item, "author")) lines.push(["AU", n.literal ?? [n.family, n.given].filter(Boolean).join(", ")]);
      for (const n of names(item, "editor")) lines.push(["ED", n.literal ?? [n.family, n.given].filter(Boolean).join(", ")]);
      const event = str(item["event-title"]) || str(item.event);
      // A talk's meeting is its secondary title, with the place it was held.
      const t2 = item.type === "speech" ? [event || str(item["container-title"]), str(item["event-place"])].filter(Boolean).join(", ") : str(item["container-title"]);
      lines.push(["TI", str(item.title)], ["T2", t2], ["T3", str(item["collection-title"])], ["PY", year(item)]);
      lines.push(["VL", str(item.volume)], ["IS", PERIODICAL_TYPES.has(item.type) ? str(item.issue) : str(item.number) || str(item.issue)]);
      const [sp, ep] = str(item.page).split(/[-–]+/);
      lines.push(["SP", sp ?? ""], ["EP", ep ?? ""], ["PB", str(item.publisher)], ["CY", str(item["publisher-place"])]);
      lines.push(["ET", str(item.edition)], ["SN", str(item.ISBN)], ["M3", str(item.genre)], ["DO", str(item.DOI)], ["UR", str(item.URL)]);
      // The full date and the day it was read, as Zotero writes them: for a
      // web page always, for anything else read online too.
      const issued = isoDate(item, "issued");
      const accessed = str(item.URL) ? isoDate(item, "accessed") : "";
      if (WEB_TYPES.has(item.type) || accessed) {
        lines.push(["DA", issued.includes("-") ? risDate(issued) : ""], ["Y2", risDate(accessed)]);
      }
      lines.push(["ER", ""]);
      return lines
        .filter(([k, v]) => v || k === "ER")
        .map(([k, v]) => `${k}  - ${v}`.trimEnd())
        .join("\n");
    })
    .join("\n\n");
}
