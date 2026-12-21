import type { CollectionDetail, CollectionFolder } from "../lib/sharing";
// ── Shared types for the Library feature ──────────────────────

export interface AcademicVenue {
  id: number;
  subcategory_id: number;
  name: string;
  abbreviation: string;
  venue_type: string;
  sort_order: number;
}

export interface Tag {
  id: string;
  name: string;
  color: string;
}

// A creator role, as the document_creators table spells it.
export type CreatorRole = "author" | "editor" | "translator" | "contributor";

// One structured name on a document. A personal name fills given/family; an
// institutional or mononymous name fills literal instead and leaves both empty,
// so nothing tries to render "World Health Organization" as a surname.
export interface Creator {
  position: number;
  role: CreatorRole;
  given?: string;
  family?: string;
  literal?: string;
  // Where the name came from: dblp | crossref | openalex | parsed | user.
  // A row marked "user" is never overwritten by a metadata refetch.
  source?: string;
}

// Renders a creator the way it reads in a list of names.
export function creatorName(c: Creator): string {
  if (c.literal) return c.literal;
  return [c.given, c.family].filter(Boolean).join(" ").trim();
}

export interface UserDocument {
  id: string;
  file_name: string;
  description: string;
  authors: string;
  version: string;
  collection: string;
  collection_id?: string;
  /** All collection paths containing this paper; `collection` remains the
   * legacy primary path for older surfaces. */
  collections?: string[];
  collection_ids?: string[];
  chunk_count: number;
  page_count: number;
  is_research_paper: boolean;
  dblp_rec: string;
  dblp_checked_at: string | null;
  venue: string;
  venue_type: string;
  pub_year: string;
  doi: string;
  publisher: string;
  volume?: string;
  // A journal issue, or a report's, standard's or patent's own number.
  number?: string;
  pages?: string;
  bibtex_url: string;
  citation_count: number | null;
  // Set once the cited-by count has been fetched from an upstream source. A
  // value paired with citation_count === 0 is an authoritative "0 citations",
  // not "data unavailable".
  citation_count_fetched_at?: string | null;
  // Set once a citation-metadata refresh has run for this paper; drives the
  // per-paper 24h refresh throttle and distinguishes "fetched, found nothing"
  // from "never fetched".
  citations_refreshed_at?: string | null;
  abstract: string;
  read_pages_max: number;
  reading_progress_updated_at: string | null;
  // When the owner first opened this paper. null / absent means they never
  // have, which is what the library's "New" marker keys off. Papers in a
  // collection shared *with* the reader carry the owning library's value, or
  // none at all (see lib/newPapers.ts).
  opened_at?: string | null;
  read_later: boolean;
  read_later_added_at: string | null;
  source_url?: string;
  imported_via?: string;
  // False for a paper in the library without a PDF: added from a DOI with no
  // open-access copy, or a .bib entry imported with no attachment. It cites
  // and exports like any other; there is just nothing to read or chat with
  // until a PDF is attached. Absent from lists that do not compute it, which
  // read as "has one".
  has_pdf?: boolean;
  // Where an imported paper is in its import. "pdf_pending": it came from a
  // Zotero or .bib/.ris import with a PDF that is still being processed, so
  // the missing PDF is on its way rather than missing. Absent once settled.
  import_state?: string;
  // The kind of work as its source library typed it (Zotero's itemType:
  // "webpage", "computerProgram", "journalArticle", …). Absent when unknown.
  item_type?: string;
  // "web_snapshot" when the PDF was made from a web page Zotero saved.
  pdf_origin?: string;
  // A web page's citation dates, ISO: the day it was read ("2021-12-07"),
  // and its publication date as precisely as known ("2015", "2015-04-08").
  access_date?: string;
  pub_date?: string;
  // The citation facts no column holds, keyed by CSL variable: a book's
  // ISBN, edition and place, a report's type, a talk's event.
  work_fields?: Record<string, string>;
  // Where each citation fact came from, keyed as work_fields and the column
  // names: "pdf" (read off its pages, for the owner to check), "crossref"
  // (the record for an identifier it carries), "user" (the owner's own). A
  // fact with no entry came from an import.
  field_sources?: Record<string, string>;
  // Why the stored PDF was not embedded, leaving it out of search and chat:
  // "too_large" when it has more chunks than one document may hold.
  embedding_skipped?: string;
  // Set on a preprint once its formally published version has been found in
  // DBLP, until the owner switches to it or keeps the preprint.
  published_version?: { dblp_rec: string; venue: string; year: string } | null;
  // Set when the weekly pass has found a retraction, withdrawal, removal or
  // expression of concern recorded against the paper's DOI in Crossref.
  retraction?: Retraction | null;
  // Set by the post-ingestion duplicate check when this paper looks like one
  // already in the library. Advisory: the owner can dismiss it.
  possible_duplicate_of?: string | null;
  possible_duplicate_signal?: string;
  tags: Tag[];
  // The structured creator list, when the document has one. Absent on rows the
  // creator backfill has not reached, where `authors` is all there is.
  creators?: Creator[];
  created_at: string;
}

export interface Citation {
  id: number;
  document_id: string;
  raw_reference: string;
  parsed_title: string;
  parsed_authors: string;
  parsed_year: string;
  matched_doc_id: string | null;
  dblp_rec: string;
  reference_doi: string;
}

export interface CitedByPaper {
  id: number;
  document_id: string;
  citing_doi: string;
  title: string;
  authors: string;
  pub_year: string;
  venue: string;
}

type ArtifactType = "code" | "data" | "model" | "other";

/** A confirmed artifact linked by the paper itself, discovered on ingest. */
export interface DocumentArtifact {
  id: number;
  document_id: string;
  url: string;
  canonical_url: string;
  provider: string;
  artifact_type: ArtifactType;
  page: number;
  section_heading: string;
  evidence_text: string;
  confidence: number;
}

export interface UploadJob {
  id: string;
  file_name: string;
  stage: string;
  error?: string;
  created_at: string;
  chunks_count: number;
  is_research_paper: boolean;
  doc_id?: string;
  description?: string;
  authors?: string;
  source_url?: string;
  imported_via?: string;
  /** "pdf", or a batch import: "zotero-import" | "refimport". */
  type?: string;
  /** Progress and tally of a batch import; absent on a PDF job. */
  batch?: BatchImportProgress;
  /** How far a PDF job's current stage has got, where it counts its work:
   *  pages parsed while extracting, chunks embedded while embedding. */
  stage_progress?: StageProgress;
}

interface StageProgress {
  stage: string;
  done: number;
  total: number;
  /** "pages" or "chunks". */
  unit: string;
}

/** Where a Zotero or reference-file import has got to. */
export interface BatchImportProgress {
  processed: number;
  total: number;
  /** Papers queued with a PDF (from the export or fetched open-access). */
  with_pdf: number;
  /** Of with_pdf, how many PDFs were fetched from an open-access source. */
  fetched_pdf: number;
  /** Of with_pdf, how many PDFs were made from saved web pages. */
  snapshot_pdf?: number;
  /** Papers added without a PDF; they cite and export like any other. */
  references: number;
  /** Duplicates whose details were merged into the paper already in the
   *  library (reference files): nothing new was added for them. */
  merged?: number;
  duplicates: number;
  error_count: number;
  errors?: string[];
  /** Attachments the Zotero export named but carried no file for. */
  missing_files?: number;
  /** The first of them, as "Item: attachment". */
  missing?: string[];
  /** What a Zotero import paused for review would do. */
  preview?: BatchImportPreview;
  /** Reference-file entries waiting on a duplicate decision. */
  conflicts?: number;
}

export interface BatchImportPreview {
  total: number;
  duplicates: number;
  with_pdf: number;
  without_pdf: number;
  notes: number;
  collections: number;
  tags: number;
  /** Attachments the export names without carrying their file. */
  missing_files?: number;
  /** Of with_pdf, web pages whose PDF will be made from their snapshot. */
  snapshots?: number;
}

export interface LibraryPageProps {
	/** Document selected by the `/library/doc/:docId` route, if any. */
	routeDocId?: string | null;
  /** Set when the library list could not be loaded, so the list can say so
   *  rather than rendering the empty-library state. */
  loadError?: string;
  onRetryLoad?: () => void;
  documents: UserDocument[];
  collections: string[];
  collectionDetails?: CollectionDetail[];
  collectionFolders?: CollectionFolder[];
  sharedCollections?: { id: string; name: string; owner_id: string; owner_name: string; owner_avatar: string; permission: "read" | "write"; document_count: number }[];
  onDocumentsChange: () => void;
  onCollectionsChange: () => void;
  isLoading?: boolean;
  /** Chats this account has had; null while unknown. Drives the one-time
   *  prompt to ask a first question once papers are indexed. */
  conversationCount?: number | null;
}

/** "relevance" only exists while a search query does: it orders by how well
 *  each paper answered it. Selecting it with no query in the box is a no-op. */
export interface Retraction {
  /** retraction | partial_retraction | withdrawal | removal | expression_of_concern */
  status: string;
  notice_doi?: string;
  /** YYYY, YYYY-MM or YYYY-MM-DD */
  date?: string;
  /** "retraction-watch" or "publisher" */
  source?: string;
}

export type SortField = "relevance" | "title" | "authors" | "year" | "venue" | "collection" | "citations" | "created";
export type SortDir = "asc" | "desc";

/** How the library list presents its rows.
 *  "rows"  — stacked records: title, authors and facts on their own lines.
 *  "table" — one aligned line per paper, columns shared down the list. */
export type LibraryLayout = "rows" | "table";

export interface JobStatus {
  status: string;
  progress: number;
  done: number;
  total: number;
  message?: string;
  pause_reason?: string;
  doi_extracted_count?: number;
}
