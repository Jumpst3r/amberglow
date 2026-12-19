// The citeproc-js side of ./index. Loaded on demand, in the page by
// renderBibliography and in a worker by renderBibliographyText; nothing else
// should import it directly.

import CSL, { type Engine } from "citeproc";
import DOMPurify from "dompurify";
import enUS from "./locales/locales-en-US.xml?raw";
import { CSL_STYLES_BASE, loadStyleIndex } from "./index";
import type {
  CitationCluster,
  CitationLocale,
  CiteRef,
  CslItem,
  DocumentStyleId,
  RenderOptions,
  RenderedBibliography,
  RenderedDocument,
} from "./index";

// Each style is its own chunk, fetched the first time it is chosen; so is
// every locale but US English, which every style falls back to.
const styleSources = import.meta.glob<string>("./styles/*.csl", { query: "?raw", import: "default" });
const localeSources = import.meta.glob<string>(["./locales/*.xml", "!./locales/locales-en-US.xml"], {
  query: "?raw",
  import: "default",
});

// citeproc-js pulls items through retrieveItem while it renders, rather than
// taking them as arguments. Every render replaces the store and finishes
// synchronously after it, so one store serves every engine.
const items = new Map<string, CslItem>();

// retrieveLocale is synchronous too, so a locale is fetched before the
// engine that needs it is built, and kept here.
const locales = new Map<string, string>([["en-US", enUS]]);

const sys = {
  retrieveLocale: (lang: string) => locales.get(lang) ?? locales.get(lang.slice(0, 2)) ?? enUS,
  retrieveItem: (id: string) => items.get(id),
};

async function loadLocale(lang: CitationLocale): Promise<void> {
  if (locales.has(lang)) return;
  const load = localeSources[`./locales/locales-${lang}.xml`];
  if (!load) return; // falls back to US English
  locales.set(lang, await load());
}

interface StyleEngine {
  engine: Engine;
  /** citeproc cannot write "Doe [1]" for a numeric style; see narrativeFallback. */
  numeric: boolean;
}

// Compiling a style is the expensive part (APA takes a noticeable fraction of
// a second), so each engine is built once per style and language and reused.
const engines = new Map<string, Promise<StyleEngine>>();

/**
 * A style's CSL. Bundled styles are chunks of the build; any other is
 * fetched from the app's copy of the CSL styles, a journal's style being
 * its publisher's file (its "independent parent").
 */
async function styleXml(style: DocumentStyleId): Promise<string> {
  if (!style.startsWith("csl:")) {
    const load = styleSources[`./styles/${style}.csl`];
    if (!load) throw new Error(`unknown citation style "${style}"`);
    return load();
  }
  const found = (await loadStyleIndex()).byId.get(style);
  if (!found) throw new Error(`The citation style “${style.slice(4)}” is no longer available.`);
  const file = found.parent || style.slice(4);
  let res: Response;
  try {
    res = await fetch(`${CSL_STYLES_BASE}styles/${file}.txt`);
  } catch (err) {
    throw new Error(`Couldn't load the style “${found.label}”. Check your connection and try again.`, { cause: err });
  }
  if (!res.ok) throw new Error(`Couldn't load the style “${found.label}” (HTTP ${res.status}).`);
  const xml = await res.text();
  // A static host with an SPA fallback answers a missing file with the app's
  // index.html, status 200.
  if (!/<style[\s>]/.test(xml)) throw new Error(`Couldn't load the style “${found.label}”.`);
  return xml;
}

function engineFor(style: DocumentStyleId, lang: CitationLocale = "en-US"): Promise<StyleEngine> {
  const key = `${style}|${lang}`;
  let engine = engines.get(key);
  if (!engine) {
    engine = Promise.all([styleXml(style), loadLocale(lang)]).then(([xml]) => ({
      // forceLang: the document's language wins over the style's default-locale.
      engine: new CSL.Engine(sys, xml, lang, lang !== "en-US"),
      numeric: /citation-format="numeric"/.test(xml),
    }));
    engine.catch(() => engines.delete(key));
    engines.set(key, engine);
  }
  return engine;
}

// citeproc-js escapes field values, but passes a few rich-text tags through
// from titles. Only its own markup is let into the page.
const ALLOWED_TAGS = ["div", "span", "i", "b", "em", "strong", "sup", "sub"];
const ALLOWED_ATTR = ["class", "style"];

function sanitize(html: string): string {
  return DOMPurify.sanitize(html.trim(), { ALLOWED_TAGS, ALLOWED_ATTR });
}

const WEB_TYPES = new Set(["webpage", "post-weblog", "post"]);
const BARE_DOMAIN = /^(?:[a-z0-9-]+\.)+[a-z]{2,}$/i;

/** A web page's site is often only its domain ("baltimoresun.com"), which
 *  styles that title-case containers would print as "Baltimoresun.Com". The
 *  domain is marked as text to leave alone, citeproc's own nocase markup. */
function protectDomains(item: CslItem): CslItem {
  if (!WEB_TYPES.has(String(item.type))) return item;
  const out: CslItem = { ...item };
  for (const field of ["container-title", "title"] as const) {
    const v = out[field];
    if (typeof v === "string" && BARE_DOMAIN.test(v.trim())) out[field] = `<span class="nocase">${v.trim()}</span>`;
  }
  return out;
}

async function prepare(list: CslItem[], style: DocumentStyleId): Promise<{ engine: Engine; ids: string[] }> {
  const { engine } = await engineFor(style);
  items.clear();
  for (const item of list) items.set(item.id, protectDomains(item));
  const ids = list.map((item) => item.id);
  engine.updateItems(ids);
  return { engine, ids };
}

export async function render(list: CslItem[], style: DocumentStyleId): Promise<RenderedBibliography> {
  const { engine, ids } = await prepare(list, style);

  engine.setOutputFormat("html");
  const htmlBib = engine.makeBibliography();
  engine.setOutputFormat("text");
  const textBib = engine.makeBibliography();
  const inText = ids.length > 0 ? engine.makeCitationCluster(ids.map((id) => ({ id }))) : "";

  return {
    html: htmlBib ? htmlBib[1].map(sanitize) : [],
    text: textBib ? textBib[1].map((entry) => entry.trim()) : [],
    inText,
    hangingIndent: htmlBib ? Boolean(htmlBib[0].hangingindent) : false,
  };
}

// Plain-text entries only: what a downloaded reference list needs. It touches
// no DOM, so it also runs in a worker.
export async function renderText(list: CslItem[], style: DocumentStyleId): Promise<string[]> {
  const { engine } = await prepare(list, style);
  engine.setOutputFormat("text");
  const bib = engine.makeBibliography();
  return bib ? bib[1].map((entry) => entry.trim()) : [];
}

function citationItem(ref: CiteRef, suppressAuthor: boolean) {
  return {
    id: ref.id,
    ...(ref.locator?.trim() ? { locator: ref.locator.trim(), label: ref.label ?? "page" } : {}),
    ...(ref.prefix?.trim() ? { prefix: ref.prefix.trim() } : {}),
    ...(ref.suffix?.trim() ? { suffix: ref.suffix.trim() } : {}),
    ...(suppressAuthor ? { "suppress-author": true } : {}),
  };
}

/** "Doe", "Doe and Roe", "Doe et al.": the author part of "Doe et al. [3]". */
function authorLabel(item: CslItem | undefined): string {
  const names = ((item?.author ?? item?.editor) as { family?: string; literal?: string }[] | undefined) ?? [];
  const n = names.map((p) => p.family || p.literal || "").filter(Boolean);
  if (n.length === 0) return "";
  if (n.length === 1) return n[0];
  if (n.length === 2) return `${n[0]} and ${n[1]}`;
  return `${n[0]} et al.`;
}

// A narrative citation in a numeric style: citeproc's composite mode prints
// nothing useful there, so the authors are written out before the number.
// In HTML the names are escaped: they are joined to citeproc's output after
// it was sanitised, so a name holding markup would otherwise reach the
// document as markup.
function narrativeFallback(cluster: CitationCluster, normal: string, format: "text" | "html"): string {
  const authors = cluster.items.map((r) => authorLabel(items.get(r.id))).filter(Boolean);
  if (!authors.length) return normal;
  const label = authors.join("; ");
  return `${format === "html" ? escapeHtml(label) : label} ${normal}`;
}

function escapeHtml(s: string): string {
  return s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
}

function renderClusters(se: StyleEngine, clusters: CitationCluster[], format: "text" | "html") {
  se.engine.setOutputFormat(format);
  const rendered = se.engine.rebuildProcessorState(
    clusters.map((c, i) => {
      const mode = c.mode;
      return {
        citationID: c.id,
        citationItems: c.items.map((r) => citationItem(r, mode === "suppress-author")),
        properties: {
          // In-text styles ignore it; note styles use it for "Ibid." and
          // short forms. Clusters outside footnotes count as their own note.
          noteIndex: c.noteIndex ?? i + 1,
          ...(mode === "narrative" && !se.numeric ? { mode: "composite" as const } : {}),
        },
      };
    }),
    format,
  );
  const out: Record<string, string> = {};
  for (const [id, , text] of rendered) out[id] = format === "html" ? sanitize(text) : text;
  return out;
}

// A whole document's citations, in reading order, as the Word add-in needs
// them. Rendering them together is what makes a numeric style
// number by first citation and an author-date style disambiguate "2020a"
// from "2020b" across the document.
export async function renderDocument(
  list: CslItem[],
  clusters: CitationCluster[],
  style: DocumentStyleId,
  opts: RenderOptions = {},
): Promise<RenderedDocument> {
  const se = await engineFor(style, opts.locale);
  const { engine } = se;
  items.clear();
  for (const item of list) items.set(item.id, item);

  const known = clusters
    .map((c) => ({ ...c, items: c.items.filter((r) => items.has(r.id)) }))
    .filter((c) => c.items.length > 0);

  const citations = renderClusters(se, known, "text");
  const citationsHtml = renderClusters(se, known, "html");
  if (se.numeric && known.some((c) => c.mode === "narrative")) {
    for (const c of known) {
      if (c.mode !== "narrative") continue;
      citations[c.id] = narrativeFallback(c, citations[c.id], "text");
      citationsHtml[c.id] = narrativeFallback(c, citationsHtml[c.id], "html");
    }
  }

  engine.setOutputFormat("html");
  const htmlBib = engine.makeBibliography();
  engine.setOutputFormat("text");
  const textBib = engine.makeBibliography();

  return {
    citations,
    citationsHtml,
    bibliography: {
      html: htmlBib ? htmlBib[1].map(sanitize) : [],
      text: textBib ? textBib[1].map((entry) => entry.trim()) : [],
      hangingIndent: htmlBib ? Boolean(htmlBib[0].hangingindent) : false,
      ids: htmlBib ? (htmlBib[0].entry_ids as string[][]).map((e) => String(e[0])) : [],
    },
  };
}
