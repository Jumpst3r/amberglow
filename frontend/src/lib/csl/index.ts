// Styled citations, rendered in the browser by a CSL processor (citeproc-js)
// from the CSL-JSON the backend serves at /bib?format=csl.
//
// This module is what components import. It holds only the style list and a
// loader: the processor, the style files and the locale live in ./engine and
// are fetched the first time a citation is rendered, so they cost the main
// bundle nothing.

/** One CSL-JSON item, as the backend's bibgen.CSLItem writes it. */
export interface CslItem {
  id: string;
  type: string;
  "citation-key"?: string;
  [field: string]: unknown;
}

/**
 * The styles the app's Cite popover offers, in tab order. Each id names a file
 * in ./styles; see NOTICE.md for where they came from and how to add one.
 */
export const STYLES = [
  { id: "apa", label: "APA" },
  { id: "ieee", label: "IEEE" },
  { id: "acm", label: "ACM" },
  { id: "mla", label: "MLA" },
  { id: "chicago", label: "Chicago" },
] as const;

export type CitationStyleId = (typeof STYLES)[number]["id"];

export function isCitationStyle(s: unknown): s is CitationStyleId {
  return STYLES.some((st) => st.id === s);
}

/** How a style cites in the text: "(Doe, 2020)", "[1]", or a footnote. */
export type StyleKind = "author-date" | "numeric" | "note";

/**
 * Every bundled style, as the Word and Google Docs add-ins offer them: the
 * popover's five, then the common journal and discipline styles. `kind`
 * mirrors the style file's own citation-format (a test checks it).
 */
export const DOCUMENT_STYLES = [
  { id: "apa", label: "APA 7th edition", kind: "author-date" , upstream: "apa" },
  { id: "ieee", label: "IEEE", kind: "numeric" , upstream: "ieee" },
  { id: "acm", label: "ACM", kind: "numeric" , upstream: "association-for-computing-machinery" },
  { id: "mla", label: "MLA 9th edition", kind: "author-date" , upstream: "modern-language-association" },
  { id: "chicago", label: "Chicago (author-date)", kind: "author-date" , upstream: "chicago-author-date" },
  { id: "chicago-notes", label: "Chicago (notes and bibliography)", kind: "note" , upstream: "chicago-notes-bibliography" },
  { id: "harvard", label: "Harvard (Cite Them Right)", kind: "author-date" , upstream: "harvard-cite-them-right" },
  { id: "vancouver", label: "Vancouver (NLM)", kind: "numeric" , upstream: "nlm-citation-sequence" },
  { id: "nature", label: "Nature", kind: "numeric" , upstream: "nature" },
  { id: "science", label: "Science", kind: "numeric" , upstream: "science" },
  { id: "cell", label: "Cell", kind: "numeric" , upstream: "cell" },
  { id: "plos", label: "PLOS", kind: "numeric" , upstream: "plos" },
  { id: "lancet", label: "The Lancet", kind: "numeric" , upstream: "the-lancet" },
  { id: "ama", label: "AMA 11th edition", kind: "numeric" , upstream: "american-medical-association" },
  { id: "acs", label: "American Chemical Society", kind: "numeric" , upstream: "american-chemical-society" },
  { id: "aps", label: "American Physical Society", kind: "numeric" , upstream: "american-physics-society" },
  { id: "annual-reviews", label: "Annual Reviews", kind: "numeric" , upstream: "annual-reviews" },
  { id: "elsevier-harvard", label: "Elsevier (author-date)", kind: "author-date" , upstream: "elsevier-harvard" },
  { id: "elsevier-numeric", label: "Elsevier (numeric)", kind: "numeric" , upstream: "elsevier-with-titles" },
  { id: "springer-author-date", label: "Springer (author-date)", kind: "author-date" , upstream: "springer-basic-author-date" },
  { id: "springer-numeric", label: "Springer (numeric)", kind: "numeric" , upstream: "springer-basic-brackets" },
  { id: "asa", label: "American Sociological Association", kind: "author-date" , upstream: "american-sociological-association" },
  { id: "apsa", label: "American Political Science Association", kind: "author-date" , upstream: "american-political-science-association" },
  { id: "oscola", label: "OSCOLA (law)", kind: "note" , upstream: "oscola" },
] as const satisfies readonly { id: string; label: string; kind: StyleKind; upstream: string }[];

export type BundledStyleId = (typeof DOCUMENT_STYLES)[number]["id"];

/**
 * A bundled style, or any other style of the CSL project as "csl:<name>"
 * (its file name upstream: "csl:journal-of-neuroscience"). Those are served
 * by the app (vite-plugin-csl-styles.ts) and fetched when first used.
 */
export type DocumentStyleId = BundledStyleId | `csl:${string}`;

const CSL_NAME = /^[a-z0-9-]{1,150}$/;

export function isBundledStyle(s: unknown): s is BundledStyleId {
  return DOCUMENT_STYLES.some((st) => st.id === s);
}

export function isDocumentStyle(s: unknown): s is DocumentStyleId {
  return isBundledStyle(s) || (typeof s === "string" && s.startsWith("csl:") && CSL_NAME.test(s.slice(4)));
}

/** What the pickers show of a style. */
export interface StyleMeta {
  id: DocumentStyleId;
  label: string;
  /** The journal's abbreviation, where the style gives one. */
  short?: string;
  kind: StyleKind;
  /** Bundled: renders without fetching anything. */
  bundled: boolean;
}

declare const __CSL_STYLES_BASE__: string | undefined;

/** Where the served styles live: /csl/<commit>/ (index.json, styles/<name>.txt). */
export const CSL_STYLES_BASE = typeof __CSL_STYLES_BASE__ === "string" ? __CSL_STYLES_BASE__ : "/csl/";

const KINDS: Record<string, StyleKind> = { a: "author-date", n: "numeric", o: "note" };

/** One served style: its file is its parent's when it has one. */
export interface IndexedStyle extends StyleMeta {
  /** The independent style whose file renders it ("" for itself). */
  parent: string;
}

export interface StyleIndex {
  /** Every style, bundled ones under their bundled id, in title order. */
  list: IndexedStyle[];
  byId: Map<string, IndexedStyle>;
}

function bundledMeta(id: BundledStyleId): StyleMeta {
  const s = DOCUMENT_STYLES.find((st) => st.id === id)!;
  return { id: s.id, label: s.label, kind: s.kind, bundled: true };
}

/** Builds the index from index.json's rows: [name, title, short, kind, parent]. */
export function buildStyleIndex(rows: [string, string, string, string, string][]): StyleIndex {
  const bundledByUpstream = new Map<string, BundledStyleId>(DOCUMENT_STYLES.map((s) => [s.upstream, s.id]));
  const list: IndexedStyle[] = [];
  for (const [name, title, short, kind, parent] of rows) {
    if (!CSL_NAME.test(name) || (parent && !CSL_NAME.test(parent))) continue;
    const bundled = bundledByUpstream.get(name);
    // A bundled style is listed once, under its own id and name.
    if (bundled) list.push({ ...bundledMeta(bundled), parent: "" });
    else list.push({ id: `csl:${name}`, label: title || name, ...(short && short !== title ? { short } : {}), kind: KINDS[kind] ?? "author-date", bundled: false, parent });
  }
  return { list, byId: new Map(list.map((s) => [s.id, s])) };
}

let styleIndex: Promise<StyleIndex> | null = null;
let loadedIndex: StyleIndex | null = null;

/** Every style the app can render, fetched once (about 150 KB compressed). */
export function loadStyleIndex(): Promise<StyleIndex> {
  styleIndex ??= fetch(`${CSL_STYLES_BASE}index.json`)
    .then((res) => {
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      return res.json() as Promise<[string, string, string, string, string][]>;
    })
    .then((rows) => (loadedIndex = buildStyleIndex(rows)))
    .catch((err) => {
      // Not cached: offline now need not mean offline next time.
      styleIndex = null;
      throw new Error("Couldn't load the list of citation styles. Check your connection and try again.", { cause: err });
    });
  return styleIndex;
}

/** For tests: forget the fetched index. */
export function resetStyleIndex(): void {
  styleIndex = null;
  loadedIndex = null;
}

/** A style's label and kind, where known without fetching. */
export function styleMeta(style: DocumentStyleId): StyleMeta | undefined {
  if (isBundledStyle(style)) return bundledMeta(style);
  return loadedIndex?.byId.get(style);
}

/** A style's label and kind, fetching the index for a served style. */
export async function loadStyleMeta(style: DocumentStyleId): Promise<StyleMeta> {
  const known = styleMeta(style);
  if (known) return known;
  const found = (await loadStyleIndex()).byId.get(style);
  if (!found) throw new Error(`The citation style “${style.slice(4)}” is no longer available. Pick another in Document Preferences.`);
  return found;
}

/** How a style cites. A served style's kind is known once its index is
 *  loaded (loadStyleMeta); until then this guesses author-date. */
export function styleKind(style: DocumentStyleId): StyleKind {
  return styleMeta(style)?.kind ?? "author-date";
}

function fold(s: string): string {
  return s.normalize("NFD").replace(/[\u0300-\u036f]/g, "").toLowerCase();
}

/**
 * Styles matching a query: every word must start a word of the title, the
 * abbreviation or the file name ("j neurosci", "nature chem", "ieee").
 * Exact names first, then titles starting with the query, then bundled
 * styles, then shorter titles.
 */
export function searchStyles(index: StyleIndex, query: string, limit = 50): StyleMeta[] {
  const q = fold(query.trim());
  if (!q) return [];
  const terms = q.split(/[^\p{L}\p{N}]+/u).filter(Boolean);
  if (!terms.length) return [];
  const scored: { s: IndexedStyle; score: number }[] = [];
  for (const s of index.list) {
    const title = fold(s.label);
    const short = fold(s.short ?? "");
    const name = s.id.startsWith("csl:") ? s.id.slice(4) : (DOCUMENT_STYLES.find((d) => d.id === s.id)?.upstream ?? s.id);
    const words = `${title} ${short} ${name} ${s.id}`.split(/[^\p{L}\p{N}]+/u);
    if (!terms.every((t) => words.some((w) => w.startsWith(t)))) continue;
    let score = 3;
    if (title === q || short === q || name === q) score = 0;
    else if (title.startsWith(q) || short.startsWith(q)) score = 1;
    else if (s.bundled) score = 2;
    scored.push({ s, score });
  }
  scored.sort((a, b) => a.score - b.score || a.s.label.length - b.s.label.length || a.s.label.localeCompare(b.s.label));
  return scored.slice(0, limit).map(({ s }) => ({ id: s.id, label: s.label, ...(s.short ? { short: s.short } : {}), kind: s.kind, bundled: s.bundled }));
}

/** Languages a document's citations and bibliography can be rendered in. */
export const CITATION_LOCALES = [
  { id: "en-US", label: "English (US)" },
  { id: "en-GB", label: "English (UK)" },
  { id: "de-DE", label: "Deutsch" },
  { id: "fr-FR", label: "Français" },
  { id: "es-ES", label: "Español" },
  { id: "it-IT", label: "Italiano" },
  { id: "pt-BR", label: "Português (Brasil)" },
  { id: "nl-NL", label: "Nederlands" },
  { id: "zh-CN", label: "中文 (简体)" },
  { id: "ja-JP", label: "日本語" },
] as const;

export type CitationLocale = (typeof CITATION_LOCALES)[number]["id"];

export function isCitationLocale(s: unknown): s is CitationLocale {
  return CITATION_LOCALES.some((l) => l.id === s);
}

export interface RenderedBibliography {
  /** One sanitised HTML fragment per entry, in the style's order. */
  html: string[];
  /** The same entries as plain text, for the clipboard and downloads. */
  text: string[];
  /** The in-text citation for all the items together: "(Hu & Shen, 2021)", "[1]". */
  inText: string;
  /** Whether the style lays entries out with a hanging indent. */
  hangingIndent: boolean;
}

/** CSL's locator labels, the ones a citation pane offers. */
export const LOCATOR_LABELS = [
  { id: "page", label: "Page" },
  { id: "chapter", label: "Chapter" },
  { id: "section", label: "Section" },
  { id: "paragraph", label: "Paragraph" },
  { id: "figure", label: "Figure" },
  { id: "table", label: "Table" },
  { id: "equation", label: "Equation" },
  { id: "line", label: "Line" },
  { id: "note", label: "Note" },
  { id: "volume", label: "Volume" },
] as const;

export type LocatorLabel = (typeof LOCATOR_LABELS)[number]["id"];

/** One paper within a citation, with what the citation says about it. */
export interface CiteRef {
  id: string;
  /** "12" or "12–15", with `label` saying what it counts (page by default). */
  locator?: string;
  label?: LocatorLabel;
  /** Text before and after this paper inside the citation: "see", "for a review". */
  prefix?: string;
  suffix?: string;
}

/**
 * How the citation reads: "(Doe, 2020)", "Doe (2020)" in running text, or
 * "(2020)" when the sentence already names the author.
 */
export type CitationMode = "normal" | "narrative" | "suppress-author";

/** One citation in a document: the papers it cites together. */
export interface CitationCluster {
  id: string;
  items: CiteRef[];
  mode?: CitationMode;
  /** For note styles: the 1-based number of the footnote holding it. */
  noteIndex?: number;
}

export interface RenderedDocument {
  /** Each cluster's citation as plain text, by cluster id. A cluster citing
   *  only unknown items is absent. */
  citations: Record<string, string>;
  /** The same, as sanitised HTML (italics in a footnote's title). */
  citationsHtml: Record<string, string>;
  bibliography: Omit<RenderedBibliography, "inText"> & {
    /** The paper behind each entry, in the same order as `html` and `text`. */
    ids: string[];
  };
}

export interface RenderOptions {
  locale?: CitationLocale;
}

let engineModule: Promise<typeof import("./engine")> | null = null;

function loadEngine() {
  engineModule ??= import("./engine").catch((err) => {
    // A failed chunk fetch (a deploy swapped it, a network blip) must not be
    // cached: the next attempt should try again.
    engineModule = null;
    throw err;
  });
  return engineModule;
}

/** Starts fetching the processor, e.g. when the pointer reaches the Cite button. */
export function preloadCitationEngine(): void {
  loadEngine().catch(() => {});
}

/** Renders items as a bibliography in one of the bundled styles. */
export async function renderBibliography(items: CslItem[], style: DocumentStyleId): Promise<RenderedBibliography> {
  const { render } = await loadEngine();
  return render(items, style);
}

/**
 * Renders items as plain-text reference-list entries, in a worker so a large
 * library does not freeze the page. Falls back to the page where workers are
 * unavailable.
 */
export async function renderBibliographyText(items: CslItem[], style: DocumentStyleId): Promise<string[]> {
  if (typeof Worker === "undefined") {
    const { renderText } = await loadEngine();
    return renderText(items, style);
  }
  const worker = new Worker(new URL("./export.worker.ts", import.meta.url), { type: "module" });
  try {
    return await new Promise<string[]>((resolve, reject) => {
      worker.onmessage = (e: MessageEvent<import("./export.worker").ExportResponse>) => {
        if (e.data.ok) resolve(e.data.entries);
        else reject(new Error(e.data.error));
      };
      worker.onerror = (e) => reject(new Error(e.message || "citation worker failed"));
      worker.postMessage({ items, style } satisfies import("./export.worker").ExportRequest);
    });
  } finally {
    worker.terminate();
  }
}

/**
 * Renders every citation in a document together, in reading order, plus the
 * bibliography of what they cite.
 */
export async function renderCitedDocument(
  items: CslItem[],
  clusters: CitationCluster[],
  style: DocumentStyleId,
  opts: RenderOptions = {},
): Promise<RenderedDocument> {
  const { renderDocument } = await loadEngine();
  return renderDocument(items, clusters, style, opts);
}
