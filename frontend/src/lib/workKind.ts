// What kind of work a library entry is, from the type its source library gave
// it (Zotero's itemType). A web page or a piece of software never had a PDF,
// so it is labelled as what it is rather than as a paper missing its file.

import itemTypes from "./itemTypes.json";

/** How the library groups kinds of work: what it shows and asks for about an
 *  entry follows from its kind. Mirrors the backend's db.Kind. */
export type WorkKind = "paper" | "web" | "document" | "book" | "media";

export interface ItemTypeInfo {
  id: string;
  kind: WorkKind;
  label: string;
  /** Offered in the detail pane's type picker. */
  pick: boolean;
}

/** Every item type the library knows (Zotero's vocabulary), in picker order.
 *  The backend holds the same table in db/itemtypes.go. */
export const ITEM_TYPES: readonly ItemTypeInfo[] = itemTypes.types as ItemTypeInfo[];

const BY_ID = new Map(ITEM_TYPES.map((t) => [t.id, t]));

/** The item type with this id, when the library knows it. */
export function itemTypeInfo(id?: string): ItemTypeInfo | undefined {
  return id ? BY_ID.get(id) : undefined;
}

/** The kind of work an entry is: from its item type when that is a known one,
 *  else from whether enrichment took it for a paper. Mirrors db.KindOf. */
export function kindOf(doc: { item_type?: string; is_research_paper?: boolean; venue_type?: string } | null | undefined): WorkKind {
  const t = itemTypeInfo(doc?.item_type);
  if (t) return t.kind;
  if (doc?.is_research_paper) return "paper";
  if (doc?.venue_type?.trim().toLowerCase() === "book") return "book";
  return "document";
}

/** The entry's type named for a reader ("Report", "Web page"), or "" when it
 *  has no known type. */
export function itemTypeLabel(id?: string): string {
  return itemTypeInfo(id)?.label ?? "";
}

/** What an entry is called when it has no item type of its own: a paper by
 *  its venue type, else a book or a document. */
export function untypedLabel(doc: { item_type?: string; is_research_paper?: boolean; venue_type?: string }): string {
  const kind = kindOf(doc);
  if (kind === "paper") {
    const vt = doc.venue_type?.trim().toLowerCase();
    if (vt === "journal") return "Journal article";
    if (vt === "conference") return "Conference paper";
    return "Paper";
  }
  return kind === "book" ? "Book" : "Document";
}

/** "Web page", "Software", … for a kind of work that comes without a file;
 *  undefined for papers and anything untyped. */
export function filelessKind(itemType?: string): string | undefined {
  const t = itemTypeInfo(itemType);
  return t && (t.kind === "web" || t.kind === "media") ? t.label : undefined;
}

/** True for an imported entry whose PDF came with the import and is still
 *  being processed: it has no PDF yet, but one is on its way. */
export function pdfPending(doc: { has_pdf?: boolean; import_state?: string }): boolean {
  return doc.has_pdf === false && doc.import_state === "pdf_pending";
}

/** The badge a library row shows about an entry's file: "No PDF" for
 *  anything stored without one, its tooltip saying what that means for this
 *  kind of work, or "Processing PDF" for an imported entry whose PDF is on
 *  its way (`pending`). Null when there is nothing to say (a stored PDF, or
 *  a list that does not say). */
export function fileBadge(doc: { has_pdf?: boolean; import_state?: string; item_type?: string; is_research_paper?: boolean; venue_type?: string }): { label: string; title: string; pending?: boolean } | null {
  if (doc.has_pdf !== false) return null;
  if (pdfPending(doc)) {
    return { label: "Processing PDF", title: "Its PDF came with the import and is being processed. It will be ready to read and chat with shortly.", pending: true };
  }
  const kind = kindOf(doc);
  if (kind === "web") {
    const label = itemTypeLabel(doc.item_type) || "Web page";
    return { label: "No PDF", title: `${label} in your library, cited by its address. No copy is stored: attach a PDF of it to read and chat with it.` };
  }
  if (kind === "media") {
    const label = itemTypeLabel(doc.item_type) || "Item";
    return { label: "No PDF", title: `${label} in your library. There is no PDF to read; open it to attach one if you have it.` };
  }
  return { label: "No PDF", title: "In your library without a PDF. Open it to attach one." };
}

/** What a row's title tooltip adds about the kind of work: the type's name
 *  for anything that is not a paper ("Report", "Web page"), "" for a paper,
 *  which is what the library assumes. */
export function kindNote(doc: { item_type?: string; is_research_paper?: boolean; venue_type?: string }): string {
  if (kindOf(doc) === "paper") return "";
  return itemTypeLabel(doc.item_type) || untypedLabel(doc);
}

// ── Web pages ─────────────────────────────────────────────────

/** The kinds of work that are web pages rather than papers. Mirrors the
 *  backend's db.WebItemTypes: cited by URL and access date, with no DOI,
 *  abstract, AI summary or citation graph. */
/** Whether an entry is a web page (a page, a blog post, a forum post). */
export function isWebPage(doc: { item_type?: string } | null | undefined): boolean {
  return itemTypeInfo(doc?.item_type)?.kind === "web";
}

/** The host a web address points at, without "www." ("example.org"), or ""
 *  for anything that is not an http(s) address. */
export function webHost(url?: string): string {
  if (!url) return "";
  try {
    const u = new URL(url);
    if (u.protocol !== "http:" && u.protocol !== "https:") return "";
    return u.hostname.replace(/^www\./i, "");
  } catch {
    return "";
  }
}

/** Whether a stored address is one to link to: http or https only. */
export function isWebUrl(url?: string): url is string {
  return webHost(url) !== "";
}

/** Where an entry comes from, as the library's Source column names it: a
 *  paper's venue; a web page's site, or else its host; a report's or book's
 *  publisher; a chapter's book; a talk's event. */
export function displayVenue(doc: { venue?: string; publisher?: string; item_type?: string; source_url?: string; work_fields?: Record<string, string>; is_research_paper?: boolean; venue_type?: string }): string {
  const kind = kindOf(doc);
  if (kind === "web") return doc.venue || webHost(doc.source_url);
  // A thesis is a paper awarded by a university, which is where it is from.
  if (doc.item_type === "thesis") return doc.venue || doc.publisher || "";
  if (kind === "paper") return doc.venue ?? "";
  if (doc.item_type === "presentation") return doc.work_fields?.["event-title"] || doc.venue || "";
  return doc.venue || doc.publisher || "";
}

const MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];

/** An ISO date as precise as it is ("2015", "2015-04", "2015-04-08") read
 *  out: "2015", "April 2015", "8 April 2015". Anything else as given. */
export function formatPartialDate(iso?: string): string {
  if (!iso) return "";
  const m = /^(\d{4})(?:-(\d{2})(?:-(\d{2}))?)?$/.exec(iso.trim());
  if (!m) return iso;
  const [, y, mo, d] = m;
  if (!mo) return y;
  const month = MONTHS[Number(mo) - 1];
  if (!month) return y;
  return d ? `${Number(d)} ${month} ${y}` : `${month} ${y}`;
}

/** Today in the reader's own calendar, as ISO ("2026-12-01"). */
export function todayISO(now: Date = new Date()): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}
