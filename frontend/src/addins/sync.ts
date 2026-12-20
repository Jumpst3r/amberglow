import {
  type CitationCluster,
  type CitationLocale,
  type CitationMode,
  type CslItem,
  type DocumentStyleId,
  isDocumentStyle,
  loadStyleMeta,
  renderCitedDocument,
  styleKind,
} from "../lib/csl";
import type { CitationApi } from "./api";
import { DIALOG_NOTICES } from "./dialogNotices";
import {
  type CitationMark,
  type ClusterOptions,
  type DocHost,
  type RefOptions,
  type StoredData,
  emptyData,
  mergeData,
  slimItem,
} from "./host";

interface SyncResult {
  citations: number;
  /** The papers the document cites, by document id. */
  cited: string[];
  /** Papers the library could not supply, rendered from what the document had stored. */
  stale: string[];
  /** Citations whose details are not in this copy of the document yet: a
   *  co-author inserted them and their save has not arrived. */
  unknown: number;
  /** After an insert, the host could not get the caret out of the new
   *  citation: the writer must step out (→) before typing. */
  caretInside?: boolean;
}

interface SyncOptions {
  /** Fetch every cited paper's CSL again, so library corrections arrive. */
  fetch?: boolean;
  createBibliography?: boolean;
  style?: DocumentStyleId;
  locale?: CitationLocale;
  bibHeading?: boolean;
  linkCitations?: boolean;
}

function newClusterId(): string {
  const bytes = new Uint8Array(9);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

async function load(host: DocHost): Promise<StoredData> {
  let data = (await host.loadData({ fresh: true })) ?? emptyData();
  // A style this version does not bundle (written by a newer pane) falls
  // back rather than failing every action.
  if (!isDocumentStyle(data.style)) data.style = "apa";
  const backup = readUnlinkBackup();
  if (backup) data = withUnlinked(backup, data, await host.listCitations());
  return data;
}

// ── Undoing an unlink ──────────────────────────────────────────────────
// Unlinking removes the add-in's data from the document, which Word's Undo
// does not bring back: the citations would return with nothing behind them.
// So a copy stays on this device for a while; citations that reappear with
// ids the document no longer knows get their details back from it. Cluster
// ids are random, so another document's citations never match.

const UNLINK_KEY = "technorag.unlinked";
/** How long Undo can bring unlinked citations back to life. */
const UNLINK_UNDO_MS = 60 * 60 * 1000;

function readUnlinkBackup(now = Date.now()): StoredData | null {
  try {
    const raw = localStorage.getItem(UNLINK_KEY);
    if (!raw) return null;
    const b = JSON.parse(raw) as { at: number; data: StoredData };
    if (now - b.at > UNLINK_UNDO_MS) {
      localStorage.removeItem(UNLINK_KEY);
      return null;
    }
    return b.data;
  } catch {
    return null;
  }
}

function writeUnlinkBackup(data: StoredData) {
  try {
    localStorage.setItem(UNLINK_KEY, JSON.stringify({ at: Date.now(), data }));
  } catch {
    // Storage blocked: Undo restores the text only.
  }
}

/** `data` with the details of any citation in `marks` that only the
 *  unlink backup knows. */
function withUnlinked(backup: StoredData, data: StoredData, marks: CitationMark[]): StoredData {
  if (!marks.some((m) => !data.clusters[m.id] && backup.clusters[m.id])) return data;
  // mergeData takes from its first argument only clusters the second lacks.
  return mergeData(backup, data);
}

/** Saves, keeping whatever a co-author saved since this pane last read. */
async function save(host: DocHost, data: StoredData): Promise<void> {
  await host.saveData(mergeData(await host.loadData({ fresh: true }), data));
}

/** The heading a bibliography takes in a style and language. */
export function bibliographyHeading(style: DocumentStyleId, locale: CitationLocale = "en-US"): string {
  const lang = locale.slice(0, 2);
  const byLang: Record<string, string> = {
    de: "Literatur",
    fr: "Bibliographie",
    es: "Referencias",
    it: "Bibliografia",
    pt: "Referências",
    nl: "Literatuur",
    zh: "参考文献",
    ja: "参考文献",
  };
  if (byLang[lang]) return byLang[lang];
  if (style === "mla") return "Works Cited";
  if (styleKind(style) === "note") return "Bibliography";
  return "References";
}

/** A stored cluster as the renderer takes it. */
function toCluster(data: StoredData, mark: CitationMark): CitationCluster {
  const opts = data.options?.[mark.id];
  return {
    id: mark.id,
    items: data.clusters[mark.id].map((docId) => ({ id: docId, ...opts?.refs?.[docId] })),
    mode: opts?.mode,
    noteIndex: mark.note,
  };
}

/**
 * Gives every copy of a pasted citation an id of its own, so each is
 * numbered, edited and deleted on its own. The copies cite what the original
 * cited, with the same options.
 */
async function splitDuplicates(host: DocHost, data: StoredData, marks: CitationMark[]): Promise<CitationMark[]> {
  if (!host.renameCitations) return marks;
  const seen = new Set<string>();
  const renames: { index: number; id: string }[] = [];
  const out = marks.map((m, index) => {
    if (!seen.has(m.id)) {
      seen.add(m.id);
      return m;
    }
    const id = newClusterId();
    if (data.clusters[m.id]) data.clusters[id] = [...data.clusters[m.id]];
    if (data.options?.[m.id]) data.options[id] = structuredClone(data.options[m.id]);
    renames.push({ index, id });
    return { ...m, id };
  });
  if (renames.length) await host.renameCitations(renames);
  return out;
}

/**
 * Re-renders every citation and the bibliography, in reading order.
 *
 * With `fetch` set, the CSL for every cited paper is fetched again first, so
 * corrections made in the library reach the document. A paper the library
 * cannot supply (a co-author without access, a paper since deleted) keeps the
 * details stored in the document.
 */
export async function syncDocument(host: DocHost, api: CitationApi | null, opts: SyncOptions = {}): Promise<SyncResult> {
  return syncWith(host, api, await load(host), opts);
}

/** syncDocument on data already read, saving it at the end. */
async function syncWith(host: DocHost, api: CitationApi | null, data: StoredData, opts: SyncOptions): Promise<SyncResult> {
  // A served style's kind (footnotes or not) is in the style index: load it
  // for the old style and the new before anything is moved.
  await Promise.all([loadStyleMeta(data.style), opts.style && loadStyleMeta(opts.style)]);
  const wasNotes = styleKind(data.style) === "note";
  const restyled = Boolean(opts.style && opts.style !== data.style);
  if (opts.style) data.style = opts.style;
  if (opts.locale) data.locale = opts.locale;
  if (opts.bibHeading !== undefined) data.bibHeading = opts.bibHeading;
  const relinked = opts.linkCitations !== undefined && opts.linkCitations !== Boolean(data.linkCitations);
  if (opts.linkCitations !== undefined) data.linkCitations = opts.linkCitations;
  const links = Boolean(data.linkCitations && host.supportsLinks);

  let marks = await host.listCitations();

  // A note style puts each citation in a footnote. Leaving one puts them
  // back in the text; under any other style a citation the writer put in a
  // footnote of their own stays there.
  if (host.supportsNotes && host.convertCitations) {
    const wantNotes = styleKind(data.style) === "note";
    const misplaced = wantNotes ? marks.some((m) => m.note === undefined) : wasNotes && marks.some((m) => m.note !== undefined);
    if (misplaced) {
      await host.convertCitations(wantNotes);
      marks = await host.listCitations();
    }
  }

  marks = await splitDuplicates(host, data, marks);
  const present = marks.filter((m) => data.clusters[m.id]?.length);
  const clusters = present.map((m) => toCluster(data, m));
  const cited = [...new Set(clusters.flatMap((c) => c.items.map((r) => r.id)))];

  const stale: string[] = [];
  if (opts.fetch && api && cited.length > 0) {
    const fresh = await api.fetchCsl(cited);
    Object.assign(data.items, fresh.items);
    stale.push(...fresh.missing.filter((id) => data.items[id]));
  }

  // Keep only what the document still cites: the store rides inside the file.
  data.items = Object.fromEntries(cited.filter((id) => data.items[id]).map((id) => [id, slimItem(data.items[id])]));
  const live = new Set(present.map((m) => m.id));
  if (data.options) {
    // Options of deleted citations go with them; the cluster itself stays for undo.
    data.options = Object.fromEntries(Object.entries(data.options).filter(([id]) => live.has(id) || data.clusters[id]));
  }

  const rendered = await renderCitedDocument(Object.values(data.items), clusters, data.style, { locale: data.locale });
  // Rewrites an existing bibliography, or creates one when asked; without
  // one and not asked, the host does nothing (one round trip, not two).
  // First, so citations link only to a bibliography that is there.
  const hasBib = await host.writeBibliography(rendered.bibliography, Boolean(opts.createBibliography), {
    heading: data.bibHeading ? bibliographyHeading(data.style, data.locale) : undefined,
    force: restyled || relinked,
    links,
  });
  // A citation links to its first paper's entry: citeproc cannot say which
  // part of "(Doe, 2020; Roe, 2021)" or "[1–3]" belongs to which paper.
  const listed = new Set(rendered.bibliography.ids);
  const firstListed = new Map(clusters.map((c) => [c.id, c.items.find((r) => listed.has(r.id))?.id]));
  const texts = Object.fromEntries(
    Object.entries(rendered.citations).map(([id, text]) => {
      const link = links && hasBib ? firstListed.get(id) : undefined;
      return [id, { text, html: rendered.citationsHtml[id], ...(link ? { link } : {}) }];
    }),
  );
  await host.setCitationTexts(texts);
  await save(host, data);
  return { citations: clusters.length, cited, stale, unknown: marks.length - present.length };
}

interface CitationInput {
  docIds: string[];
  mode?: CitationMode;
  refs?: Record<string, RefOptions>;
}

function optionsOf(input: CitationInput): ClusterOptions | undefined {
  const refs = Object.fromEntries(
    Object.entries(input.refs ?? {})
      .filter(([id]) => input.docIds.includes(id))
      .map(([id, r]) => [id, Object.fromEntries(Object.entries(r).filter(([, v]) => v !== undefined && v !== "")) as RefOptions])
      .filter(([, r]) => Object.keys(r).length > 0),
  );
  const out: ClusterOptions = {};
  if (input.mode && input.mode !== "normal") out.mode = input.mode;
  if (Object.keys(refs).length) out.refs = refs;
  return Object.keys(out).length ? out : undefined;
}

function setOptions(data: StoredData, clusterId: string, opts: ClusterOptions | undefined) {
  if (opts) data.options = { ...data.options, [clusterId]: opts };
  else if (data.options) delete data.options[clusterId];
}

async function fetchMissing(api: CitationApi, data: StoredData, docIds: string[]): Promise<string[]> {
  const need = docIds.filter((id) => !data.items[id]);
  if (need.length) {
    const { items } = await api.fetchCsl(need);
    for (const [id, item] of Object.entries(items)) data.items[id] = slimItem(item as CslItem);
  }
  return docIds.filter((id) => data.items[id]);
}

/**
 * Inserts one citation at the cursor, then renumbers the rest.
 *
 * `prefetched` is CSL the pane fetched moments ago, when the papers were
 * picked; given for every paper, it saves a round trip at insert time.
 * Otherwise the CSL is fetched fresh: the paper may have been corrected
 * since it was last cited in this document.
 */
export async function insertCitation(
  host: DocHost,
  api: CitationApi,
  input: CitationInput | string[],
  prefetched?: Record<string, CslItem>,
): Promise<SyncResult> {
  const cite: CitationInput = Array.isArray(input) ? { docIds: input } : input;
  const have = prefetched && cite.docIds.every((id) => prefetched[id]);
  const [data, { items }] = await Promise.all([
    load(host),
    have ? { items: prefetched! } : api.fetchCsl(cite.docIds),
  ]);
  const known = cite.docIds.filter((id) => items[id]);
  if (known.length === 0) throw new Error(DIALOG_NOTICES["papers-unavailable"]);
  for (const id of known) data.items[id] = slimItem(items[id]);

  const clusterId = newClusterId();
  data.clusters[clusterId] = known;
  setOptions(data, clusterId, optionsOf({ ...cite, docIds: known }));

  await loadStyleMeta(data.style);
  // A provisional text so the citation appears at once; the sync below
  // gives it (and every citation after it) its final number.
  const note = Boolean(host.supportsNotes) && styleKind(data.style) === "note";
  const provisional = await renderCitedDocument(
    known.map((id) => data.items[id]),
    [toCluster(data, { id: clusterId, note: note ? 1 : undefined })],
    data.style,
    { locale: data.locale },
  );
  await host.insertCitation(
    clusterId,
    { text: provisional.citations[clusterId] ?? "[?]", html: provisional.citationsHtml[clusterId] },
    { note },
  );
  // One save, at the end of the renumbering. Should that fail, the
  // citation is in the document already: its details must be too.
  try {
    const result = await syncWith(host, api, data, {});
    // Last, once nothing rewrites citations any more.
    const outside = await host.restoreCaret?.().catch(() => true);
    return outside === false ? { ...result, caretInside: true } : result;
  } catch (err) {
    await save(host, data).catch(() => {});
    await host.restoreCaret?.().catch(() => {});
    throw err;
  }
}

/** What an existing citation cites and how, for the edit form. */
export async function readCitation(host: DocHost, clusterId: string): Promise<(CitationInput & { items: Record<string, CslItem> }) | null> {
  let data = await host.loadData();
  const backup = readUnlinkBackup();
  if (backup && !data?.clusters[clusterId]) data = withUnlinked(backup, data ?? emptyData(), [{ id: clusterId }]);
  const docIds = data?.clusters[clusterId];
  if (!data || !docIds?.length) return null;
  const opts = data.options?.[clusterId];
  return { docIds: [...docIds], mode: opts?.mode ?? "normal", refs: structuredClone(opts?.refs ?? {}), items: data.items };
}

/** Changes what an existing citation cites, or how, then renumbers the rest. */
export async function updateCitation(
  host: DocHost,
  api: CitationApi | null,
  clusterId: string,
  input: CitationInput,
): Promise<SyncResult> {
  const data = await load(host);
  const known = api ? await fetchMissing(api, data, input.docIds) : input.docIds.filter((id) => data.items[id]);
  if (known.length === 0) throw new Error("A citation needs at least one paper. Delete it in the document instead.");
  data.clusters[clusterId] = known;
  setOptions(data, clusterId, optionsOf({ ...input, docIds: known }));
  // One save, at the end of the renumbering; should that fail, the edit
  // is saved on its own.
  try {
    const result = await syncWith(host, api, data, {});
    // Last, once nothing rewrites citations any more.
    const outside = await host.restoreCaret?.().catch(() => true);
    return outside === false ? { ...result, caretInside: true } : result;
  } catch (err) {
    await save(host, data).catch(() => {});
    await host.restoreCaret?.().catch(() => {});
    throw err;
  }
}

/** A paper the document cites, for the "cited in this document" list. */
export interface CitedPaper {
  id: string;
  item: CslItem | undefined;
  /** How many citations cite it. */
  count: number;
  /** The first citation that does, to jump to. */
  firstCluster: string;
}

export async function citedPapers(host: DocHost): Promise<CitedPaper[]> {
  const [stored, marks] = await Promise.all([host.loadData(), host.listCitations()]);
  const backup = readUnlinkBackup();
  const data = backup ? withUnlinked(backup, stored ?? emptyData(), marks) : stored;
  if (!data) return [];
  const byId = new Map<string, CitedPaper>();
  for (const m of marks) {
    for (const docId of data.clusters[m.id] ?? []) {
      const cur = byId.get(docId);
      if (cur) cur.count++;
      else byId.set(docId, { id: docId, item: data.items[docId], count: 1, firstCluster: m.id });
    }
  }
  return [...byId.values()];
}

/**
 * Turns every citation and the bibliography into plain text, for a final
 * version to submit, and clears what the add-in stored in the document:
 * nothing is left to refresh. A copy stays on this device for an hour, so
 * citations brought back by Undo work again.
 */
export async function unlinkDocument(host: DocHost): Promise<void> {
  if (!host.unlinkCitations) throw new Error(DIALOG_NOTICES["unlink-unsupported"]);
  const data = await load(host);
  writeUnlinkBackup(data);
  await host.unlinkCitations();
  await host.saveData({ ...emptyData(), style: data.style, locale: data.locale });
}

// ── Previewing a citation in place ─────────────────────────────────────
// A citation alone is numbered from 1 and is never "ibid."; in the document
// it is numbered where it stands. The preview renders it among the
// document's citations, as the next sync will.

/** The document's citations, read once for the previews of one edit. */
export interface PreviewContext {
  data: StoredData;
  marks: CitationMark[];
}

export async function previewContext(host: DocHost): Promise<PreviewContext> {
  const [data, marks] = await Promise.all([host.loadData(), host.listCitations()]);
  return { data: data ?? emptyData(), marks };
}

/**
 * The text the citation `clusterId` would have with `input`, among the
 * document's other citations; a new citation (`clusterId` null) is placed
 * after them, where only its own papers' numbers can be off.
 */
export async function previewCitation(
  context: PreviewContext,
  clusterId: string | null,
  input: CitationInput,
  items: Record<string, CslItem>,
  style: DocumentStyleId,
  locale: CitationLocale,
): Promise<string | null> {
  const id = clusterId ?? "preview";
  const data: StoredData = {
    ...context.data,
    items: { ...context.data.items, ...items },
    clusters: { ...context.data.clusters, [id]: input.docIds },
    options: { ...context.data.options },
  };
  setOptions(data, id, optionsOf(input));
  const note = styleKind(style) === "note";
  const lastNote = Math.max(0, ...context.marks.map((m) => m.note ?? 0));
  const marks = clusterId && context.marks.some((m) => m.id === clusterId)
    ? context.marks
    : [...context.marks, { id, note: note ? lastNote + 1 : undefined }];
  const clusters = marks
    .filter((m) => data.clusters[m.id]?.length)
    .map((m) => toCluster(data, note && m.note === undefined ? { ...m, note: 1 } : m))
    .map((c) => ({ ...c, items: c.items.filter((r) => data.items[r.id]) }))
    .filter((c) => c.items.length > 0);
  const cited = [...new Set(clusters.flatMap((c) => c.items.map((r) => r.id)))];
  const rendered = await renderCitedDocument(cited.map((docId) => data.items[docId]), clusters, style, { locale });
  return rendered.citations[id] ?? null;
}
