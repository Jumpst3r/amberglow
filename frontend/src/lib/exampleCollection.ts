/**
 * A starter shelf of scene-understanding papers, for an account with nothing
 * in it yet.
 *
 * Every other first-run option asks the reader to bring material of their own
 * before they can see what the product does with it. This one fills a
 * collection with a handful of related papers, so the first question can be
 * asked a minute after signing up.
 *
 * The server keeps one processed copy of the shelf in a template library and
 * copies it into the reader's library on request (/api/user/example-shelf):
 * no fetch from arXiv, no parse, no embedding, so the shelf is there in a few
 * seconds and opens straight away. Only a paper the template does not hold
 * (a fresh deployment, or a server without blob storage) falls back to the
 * ordinary import below, which is why this list still has to satisfy it.
 *
 * Every paper is an arXiv PDF: /api/user/import-from-url only fetches from the
 * open-access hosts it allowlists, and arXiv serves all of these. It also
 * fetches only papers under a licence that lets anyone redistribute them (CC
 * BY, CC BY-SA, CC0, public domain): a paper under arXiv's default licence is
 * refused with 403 and drops out of the shelf, so every paper listed here must
 * carry one of those on arXiv. These four are CC BY. Authors are given as
 * "First et al.": metadata enrichment fills in the full list. The list is
 * kept under the endpoint's per-account burst (10) so a fresh account can
 * import all of it in one go without waiting on the rate limiter.
 */

import { useSyncExternalStore } from "react";
import { authFetch } from "./authFetch";
import { refreshDocuments } from "./documentsStore";
import type { QueuedFileInfo } from "../components/UploadPage";

export const EXAMPLE_COLLECTION_NAME = "Scene understanding";

export interface ExamplePaper {
  /** arXiv identifier, without version so the latest revision is fetched. */
  arxivId: string;
  title: string;
  authors: string;
  year: string;
  venue: string;
  /** What most readers call it, for the first-run preview ("ResNet"). */
  shortName?: string;
}

export const EXAMPLE_PAPERS: readonly ExamplePaper[] = [
  {
    arxivId: "2101.06894",
    shortName: "Kimera",
    title: "Kimera: From SLAM to Spatial Perception with 3D Dynamic Scene Graphs",
    authors: "Rosinol et al.",
    year: "2021",
    venue: "Int. J. Robotics Res.",
  },
  {
    arxivId: "2101.07422",
    shortName: "SOSD-Net",
    title: "SOSD-Net: Joint Semantic Object Segmentation and Depth Estimation from Monocular Images",
    authors: "He et al.",
    year: "2021",
    venue: "Neurocomputing",
  },
  {
    arxivId: "2109.00373",
    shortName: "Video scene parsing",
    title: "Memory Based Video Scene Parsing",
    authors: "Jin et al.",
    year: "2021",
    venue: "arXiv",
  },
  {
    arxivId: "2112.05144",
    shortName: "EGFNet",
    title: "Edge-Aware Guidance Fusion Network for RGB-Thermal Scene Parsing",
    authors: "Zhou et al.",
    year: "2022",
    venue: "AAAI",
  },
];

export function examplePaperUrl(paper: ExamplePaper): string {
  return `https://arxiv.org/pdf/${paper.arxivId}`;
}

/** The file name the server derives from the URL (its last path segment plus
 *  ".pdf"), so placeholder cards line up with the jobs that replace them. */
export function examplePaperFileName(paper: ExamplePaper): string {
  return `${paper.arxivId}.pdf`;
}

// The endpoint allows four fetches in flight per account and answers a fifth
// with 429; matching it keeps every request useful.
const CONCURRENCY = 4;
const MAX_ATTEMPTS = 3;
// A 429 is the server asking for a pause, not a failure, so it has a budget
// of its own: a paper is not given up on because the limiter was briefly full.
const MAX_RATE_LIMIT_WAITS = 6;

// ── Progress store ─────────────────────────────────────────────
// The first-run page unmounts as soon as the first placeholder card appears,
// so the import's outcome cannot live in its state: it is kept here, where a
// remounted page (every paper failed and the library is empty again) can still
// say what happened.

export type ExampleImportState =
  | { status: "idle" }
  /** copying: the server is copying the shelf; nothing is queued yet. */
  | { status: "running"; copying?: boolean }
  | { status: "done"; failed: number };

let state: ExampleImportState = { status: "idle" };
const listeners = new Set<() => void>();

function setState(next: ExampleImportState) {
  state = next;
  for (const l of listeners) l();
}

// ── Opening the shelf ──────────────────────────────────────────
// Once the shelf is in, the library opens on its collection: that is where
// the first question gets asked. The library page takes the request as soon
// as a paper filed there is in its list, which for a copied shelf is
// immediately and for an imported one is when the first paper finishes. A
// request nobody takes within a few minutes lapses, so coming back to the
// library much later does not jump to a shelf the reader has moved on from.

const OPEN_REQUEST_TTL_MS = 10 * 60 * 1000;
let openRequest: { collection: string; at: number } | null = null;

/** The collection the library should open on, if any. */
export function exampleOpenRequest(): string | null {
  return openRequest && Date.now() - openRequest.at < OPEN_REQUEST_TTL_MS ? openRequest.collection : null;
}

export function useExampleOpenRequest(): string | null {
  return useSyncExternalStore(subscribe, exampleOpenRequest);
}

export function clearExampleOpenRequest() {
  if (!openRequest) return;
  openRequest = null;
  for (const l of listeners) l();
}

function requestOpen(collection: string) {
  openRequest = { collection, at: Date.now() };
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function useExampleImportState(): ExampleImportState {
  return useSyncExternalStore(subscribe, () => state);
}

export interface ExampleImportHooks {
  /** A paper was requested: show its placeholder card straight away. */
  onQueued?: (info: QueuedFileInfo) => void;
  /** A paper could not be imported: take its placeholder down. */
  onFailed?: (localId: string) => void;
  /** Papers were copied in: re-read the library so they show. */
  onCopied?: () => Promise<void>;
  /** Injected for tests. */
  fetchImpl?: typeof authFetch;
  sleep?: (ms: number) => Promise<void>;
}

const defaultSleep = (ms: number) => new Promise<void>((r) => window.setTimeout(r, ms));

async function importOne(
  paper: ExamplePaper,
  fetchImpl: typeof authFetch,
  sleep: (ms: number) => Promise<void>,
): Promise<boolean> {
  let rateLimitWaits = 0;
  for (let attempt = 1; attempt <= MAX_ATTEMPTS; attempt++) {
    let res: Response;
    try {
      res = await fetchImpl("/api/user/import-from-url", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          url: examplePaperUrl(paper),
          description: paper.title,
          authors: paper.authors,
          year: paper.year,
          venue: paper.venue,
          collection: EXAMPLE_COLLECTION_NAME,
        }),
      });
    } catch {
      if (attempt < MAX_ATTEMPTS) { await sleep(2000 * attempt); continue; }
      return false;
    }
    if (res.status === 429 && rateLimitWaits < MAX_RATE_LIMIT_WAITS) {
      rateLimitWaits++;
      attempt--;
      const retryAfter = Number(res.headers.get("Retry-After"));
      await sleep((Number.isFinite(retryAfter) && retryAfter > 0 ? retryAfter : 5) * 1000);
      continue;
    }
    if (!res.ok) return false;
    const data = await res.json().catch(() => ({}));
    return !!(data.job_id || data.is_duplicate);
  }
  return false;
}

interface ShelfCopy {
  collection: string;
  copied: string[];
  present: string[];
  missing: string[];
}

/** Asks the server to copy the shelf from its template. null when it could
 *  not (an older server, no blob storage, a failure): import it instead. */
async function copyShelf(fetchImpl: typeof authFetch): Promise<ShelfCopy | null> {
  let res: Response;
  try {
    res = await fetchImpl("/api/user/example-shelf", { method: "POST", credentials: "include" });
  } catch {
    return null;
  }
  if (!res.ok) return null;
  const data = await res.json().catch(() => null);
  if (!data || !Array.isArray(data.copied) || !Array.isArray(data.missing) || !Array.isArray(data.present)) return null;
  return {
    collection: typeof data.collection === "string" && data.collection ? data.collection : EXAMPLE_COLLECTION_NAME,
    copied: data.copied,
    present: data.present,
    missing: data.missing,
  };
}

/**
 * Puts every example paper in the example collection: copied by the server
 * where it can, imported where it cannot. Resolves with the number that could
 * not be added. A second call while one is running is ignored, so a double
 * click does not queue the shelf twice.
 */
export async function importExampleCollection(hooks: ExampleImportHooks = {}): Promise<number> {
  if (state.status === "running") return 0;
  setState({ status: "running", copying: true });

  const fetchImpl = hooks.fetchImpl ?? authFetch;
  const sleep = hooks.sleep ?? defaultSleep;

  let toImport: readonly ExamplePaper[] = EXAMPLE_PAPERS;
  let collection = EXAMPLE_COLLECTION_NAME;
  const copy = await copyShelf(fetchImpl);
  if (copy) {
    collection = copy.collection;
    const missing = new Set(copy.missing);
    toImport = EXAMPLE_PAPERS.filter((p) => missing.has(p.arxivId));
    if (copy.copied.length > 0) {
      // The copies are whole papers already: once the list has them, the
      // library can open on them.
      await (hooks.onCopied ?? refreshDocuments)().catch(() => {});
    }
  }
  setState({ status: "running" });

  const queue = toImport.map((paper) => {
    const info: QueuedFileInfo = {
      localId: `example-${paper.arxivId}`,
      fileName: examplePaperFileName(paper),
      title: paper.title,
      authors: paper.authors,
      collection: EXAMPLE_COLLECTION_NAME,
      isResearchPaper: true,
    };
    hooks.onQueued?.(info);
    return { paper, info };
  });

  let failed = 0;
  let next = 0;
  const worker = async () => {
    while (next < queue.length) {
      const { paper, info } = queue[next++];
      if (!(await importOne(paper, fetchImpl, sleep))) {
        failed++;
        hooks.onFailed?.(info.localId);
      }
    }
  };
  await Promise.all(Array.from({ length: CONCURRENCY }, worker));

  if (failed < EXAMPLE_PAPERS.length) requestOpen(collection);
  setState({ status: "done", failed });
  return failed;
}

/** Test-only: forget a previous run. */
export function resetExampleImportState() {
  openRequest = null;
  setState({ status: "idle" });
}

// ── The shelf while it is arriving ─────────────────────────────
// A new account that takes the example shelf watches all of it arrive in one
// place: the onboarding progress view stays up, one row per paper, until every
// paper has finished, and the importing dock stays out of the way meanwhile.

export type ExampleRowStatus = "fetching" | "working" | "ready" | "failed";

export interface ExampleShelfRow {
  paper: ExamplePaper;
  status: ExampleRowStatus;
  /** The pipeline stage, while the worker has the paper. */
  stage?: string;
}

export interface ExampleShelf {
  /** The onboarding view owns the library: papers are still on their way. */
  active: boolean;
  rows: ExampleShelfRow[];
}

const EXAMPLE_FILE_NAMES: ReadonlySet<string> = new Set(EXAMPLE_PAPERS.map(examplePaperFileName));

const IDLE_SHELF: ExampleShelf = { active: false, rows: [] };

/**
 * Where each example paper stands. `active` holds while any of them is still
 * on its way, and only in a library that holds nothing but example papers:
 * someone with papers of their own who adds one of these by link gets the
 * ordinary importing dock. It reads from the job list as well as this tab's
 * own requests, so a reload in the middle of the import picks it back up.
 */
export function exampleShelf(input: {
  importing: boolean;
  /** The server is copying the shelf: a paper not in the library yet is on
   *  its way, not lost. */
  copying?: boolean;
  /** File names of the papers already in the library. */
  documentFileNames: readonly string[];
  /** localIds of the placeholders this tab has requested and not seen finish. */
  queuedLocalIds: readonly string[];
  /** Stage of the unfinished job for a file name, if there is one. */
  activeStageByFileName: ReadonlyMap<string, string>;
}): ExampleShelf {
  const { importing, copying = false, documentFileNames, queuedLocalIds, activeStageByFileName } = input;
  if (!documentFileNames.every((f) => EXAMPLE_FILE_NAMES.has(f))) return IDLE_SHELF;

  const docs = new Set(documentFileNames);
  const queued = new Set(queuedLocalIds);
  let pending = false;
  const rows = EXAMPLE_PAPERS.map((paper): ExampleShelfRow => {
    const fileName = examplePaperFileName(paper);
    const stage = activeStageByFileName.get(fileName);
    if (stage !== undefined) {
      pending = true;
      return { paper, status: "working", stage };
    }
    if (docs.has(fileName)) return { paper, status: "ready" };
    if (copying || queued.has(`example-${paper.arxivId}`)) {
      pending = true;
      return { paper, status: "fetching" };
    }
    return { paper, status: "failed" };
  });
  if (!importing && !pending) return IDLE_SHELF;
  return { active: true, rows };
}
