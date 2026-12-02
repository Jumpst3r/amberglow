import { describe, it, expect, beforeEach, vi } from "vitest";
import {
  clearExampleOpenRequest,
  exampleOpenRequest,
  EXAMPLE_COLLECTION_NAME,
  EXAMPLE_PAPERS,
  examplePaperFileName,
  examplePaperUrl,
  exampleShelf,
  importExampleCollection,
  resetExampleImportState,
} from "./exampleCollection";

const accepted = () =>
  new Response(JSON.stringify({ job_id: "j", doc_id: "d" }), { status: 202 });

const SHELF_URL = "/api/user/example-shelf";
type Impl = (url: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

/** A server that cannot copy the shelf (an older one, or one without blob
 *  storage): every paper goes through the ordinary import. */
const importOnly = (impl: Impl) =>
  vi.fn(async (url: RequestInfo | URL, init?: RequestInit) =>
    String(url) === SHELF_URL ? new Response("{}", { status: 404 }) : impl(url, init));

const importCalls = (fetchImpl: ReturnType<typeof importOnly>) =>
  (fetchImpl.mock.calls as unknown as [string, RequestInit][]).filter(([url]) => url !== SHELF_URL);

const copied = (missing: string[] = []) =>
  new Response(JSON.stringify({
    collection: EXAMPLE_COLLECTION_NAME,
    copied: EXAMPLE_PAPERS.map((p) => p.arxivId).filter((id) => !missing.includes(id)),
    present: [],
    missing,
  }), { status: 200 });

describe("example collection", () => {
  beforeEach(() => resetExampleImportState());

  it("holds between four and ten papers, within the import burst", () => {
    expect(EXAMPLE_PAPERS.length).toBeGreaterThanOrEqual(4);
    expect(EXAMPLE_PAPERS.length).toBeLessThanOrEqual(10);
  });

  it("only points at arXiv, the host the importer accepts", () => {
    for (const p of EXAMPLE_PAPERS) {
      expect(new URL(examplePaperUrl(p)).host).toBe("arxiv.org");
    }
    const ids = EXAMPLE_PAPERS.map((p) => p.arxivId);
    expect(new Set(ids).size).toBe(ids.length);
  });

  it("takes the server's copy of the shelf and imports nothing", async () => {
    const fetchImpl = vi.fn(async () => copied());
    const onCopied = vi.fn(async () => {});
    const queued: string[] = [];
    const failed = await importExampleCollection({ fetchImpl, onCopied, onQueued: (i) => queued.push(i.fileName) });
    expect(failed).toBe(0);
    expect(fetchImpl).toHaveBeenCalledTimes(1);
    expect(fetchImpl.mock.calls[0]).toEqual([SHELF_URL, expect.objectContaining({ method: "POST" })]);
    expect(onCopied).toHaveBeenCalledTimes(1);
    expect(queued).toEqual([]);
  });

  it("imports only the papers the server could not copy", async () => {
    const missing = EXAMPLE_PAPERS[2];
    const fetchImpl = vi.fn(async (url: RequestInfo | URL) =>
      String(url) === SHELF_URL ? copied([missing.arxivId]) : accepted());
    const queued: string[] = [];
    const failed = await importExampleCollection({ fetchImpl, onCopied: async () => {}, onQueued: (i) => queued.push(i.fileName) });
    expect(failed).toBe(0);
    expect(queued).toEqual([examplePaperFileName(missing)]);
    expect(fetchImpl).toHaveBeenCalledTimes(2);
  });

  it("asks the library to open the shelf, and not when nothing arrived", async () => {
    await importExampleCollection({ fetchImpl: vi.fn(async () => copied()), onCopied: async () => {} });
    expect(exampleOpenRequest()).toBe(EXAMPLE_COLLECTION_NAME);
    clearExampleOpenRequest();
    expect(exampleOpenRequest()).toBeNull();

    resetExampleImportState();
    await importExampleCollection({ fetchImpl: importOnly(async () => new Response("{}", { status: 502 })) });
    expect(exampleOpenRequest()).toBeNull();
  });

  it("files every paper under the example collection", async () => {
    const fetchImpl = importOnly(async () => accepted());
    const queued: string[] = [];
    const failed = await importExampleCollection({
      fetchImpl,
      onQueued: (info) => queued.push(info.fileName),
    });
    expect(failed).toBe(0);
    expect(importCalls(fetchImpl)).toHaveLength(EXAMPLE_PAPERS.length);
    expect(queued).toEqual(EXAMPLE_PAPERS.map(examplePaperFileName));
    for (const [, init] of importCalls(fetchImpl)) {
      expect(JSON.parse(init.body as string).collection).toBe(EXAMPLE_COLLECTION_NAME);
    }
  });

  it("retries a paper the rate limiter turned away", async () => {
    let first = true;
    const fetchImpl = importOnly(async () => {
      if (first) {
        first = false;
        return new Response("{}", { status: 429, headers: { "Retry-After": "1" } });
      }
      return accepted();
    });
    const sleep = vi.fn(async () => {});
    const failed = await importExampleCollection({ fetchImpl, sleep });
    expect(failed).toBe(0);
    expect(sleep).toHaveBeenCalledWith(1000);
    expect(importCalls(fetchImpl)).toHaveLength(EXAMPLE_PAPERS.length + 1);
  });

  it("takes down the placeholder of a paper that could not be fetched", async () => {
    const fetchImpl = importOnly(async (_url, init) => {
      const body = JSON.parse(init!.body as string);
      return body.url.endsWith(EXAMPLE_PAPERS[0].arxivId)
        ? new Response(JSON.stringify({ error: "upstream" }), { status: 502 })
        : accepted();
    });
    const removed: string[] = [];
    const failed = await importExampleCollection({ fetchImpl, onFailed: (id) => removed.push(id) });
    expect(failed).toBe(1);
    expect(removed).toEqual([`example-${EXAMPLE_PAPERS[0].arxivId}`]);
  });

  it("ignores a second start while one is running", async () => {
    let release!: () => void;
    const gate = new Promise<void>((r) => { release = r; });
    const fetchImpl = importOnly(async () => { await gate; return accepted(); });
    const run = importExampleCollection({ fetchImpl });
    await importExampleCollection({ fetchImpl });
    release();
    await run;
    expect(importCalls(fetchImpl)).toHaveLength(EXAMPLE_PAPERS.length);
  });

  describe("the shelf while it arrives", () => {
    const files = EXAMPLE_PAPERS.map(examplePaperFileName);
    const ids = EXAMPLE_PAPERS.map((p) => `example-${p.arxivId}`);

    it("stays up until the last paper is in", () => {
      // Every paper but the last landed; the last is still being indexed.
      const last = files.length - 1;
      const shelf = exampleShelf({
        importing: false,
        documentFileNames: files.slice(0, last),
        queuedLocalIds: [ids[last]],
        activeStageByFileName: new Map([[files[last], "embedding"]]),
      });
      expect(shelf.active).toBe(true);
      expect(shelf.rows.filter((r) => r.status === "ready")).toHaveLength(last);
      expect(shelf.rows[last]).toMatchObject({ status: "working", stage: "embedding" });
    });

    it("keeps a paper pending while its job is saving, though its row exists", () => {
      const shelf = exampleShelf({
        importing: false,
        documentFileNames: files,
        queuedLocalIds: [],
        activeStageByFileName: new Map([[files[0], "saving"]]),
      });
      expect(shelf.active).toBe(true);
      expect(shelf.rows[0].status).toBe("working");
    });

    it("stands down once every paper has finished", () => {
      const shelf = exampleShelf({
        importing: false,
        documentFileNames: files,
        queuedLocalIds: [],
        activeStageByFileName: new Map(),
      });
      expect(shelf.active).toBe(false);
    });

    it("does not wait on a paper that failed", () => {
      const pending = exampleShelf({
        importing: false,
        documentFileNames: files.slice(2),
        queuedLocalIds: [ids[1]],
        activeStageByFileName: new Map(),
      });
      expect(pending.rows[0].status).toBe("failed");
      expect(pending.rows[1].status).toBe("fetching");
      expect(pending.active).toBe(true);
      const settled = exampleShelf({
        importing: false,
        documentFileNames: files.slice(1),
        queuedLocalIds: [],
        activeStageByFileName: new Map(),
      });
      expect(settled.active).toBe(false);
    });

    it("picks the import back up from the job list after a reload", () => {
      const shelf = exampleShelf({
        importing: false,
        documentFileNames: [],
        queuedLocalIds: [],
        activeStageByFileName: new Map(files.map((f) => [f, "queued"])),
      });
      expect(shelf.active).toBe(true);
    });

    it("shows papers being copied as on their way, not failed", () => {
      const shelf = exampleShelf({
        importing: true,
        copying: true,
        documentFileNames: [],
        queuedLocalIds: [],
        activeStageByFileName: new Map(),
      });
      expect(shelf.active).toBe(true);
      expect(shelf.rows.every((r) => r.status === "fetching")).toBe(true);
    });

    it("leaves a library with papers of its own to the dock", () => {
      const shelf = exampleShelf({
        importing: true,
        documentFileNames: ["my-thesis.pdf"],
        queuedLocalIds: ids,
        activeStageByFileName: new Map(),
      });
      expect(shelf.active).toBe(false);
    });
  });
});
