import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const cache = vi.hoisted(() => ({
  read: vi.fn<(key: string, owner: string) => Promise<unknown>>(),
  write: vi.fn(),
}));
vi.mock("./listCache", () => ({ readList: cache.read, writeList: cache.write }));

const net = vi.hoisted(() => ({ fetch: vi.fn() }));
vi.mock("./authFetch", () => ({ authFetch: net.fetch }));

import { getDocumentsState, hydrateDocuments, justArrived, refreshDocuments, refreshDocumentsIfChanged, resetDocuments } from "./documentsStore";

const doc = (id: string) => ({ id }) as never;
const respond = (docs: unknown[]) =>
  net.fetch.mockResolvedValueOnce({ ok: true, headers: new Headers(), json: async () => docs });

describe("documentsStore", () => {
  beforeEach(() => resetDocuments());
  afterEach(() => vi.clearAllMocks());

  it("paints the cached library, then replaces it with the network's and remembers that", async () => {
    cache.read.mockResolvedValueOnce([doc("a")]);
    await hydrateDocuments("me@example.com");
    expect(getDocumentsState().documents).toEqual([doc("a")]);
    expect(getDocumentsState().loaded).toBe(true);

    respond([doc("a"), doc("b")]);
    await refreshDocuments();
    expect(getDocumentsState().documents).toEqual([doc("a"), doc("b")]);
    expect(cache.write).toHaveBeenCalledWith("documents", "me@example.com", [doc("a"), doc("b")]);
    // Arrived since the cached copy: marked once, so the list can wash it.
    expect(justArrived("b")).toBe(true);
    expect(justArrived("a")).toBe(false);
  });

  it("drops a cached copy that comes back after the network already answered", async () => {
    let release!: (v: unknown) => void;
    cache.read.mockReturnValueOnce(new Promise((r) => { release = r; }));
    const hydrating = hydrateDocuments("me@example.com");
    respond([doc("fresh")]);
    await refreshDocuments();
    release([doc("stale")]);
    await hydrating;
    expect(getDocumentsState().documents).toEqual([doc("fresh")]);
  });

  it("does not mark the first load, or a crowd, as arrivals", async () => {
    respond([doc("a")]);
    await refreshDocuments();
    expect(justArrived("a")).toBe(false);
    respond([doc("a"), ...Array.from({ length: 25 }, (_, i) => doc(`n${i}`))]);
    await refreshDocuments();
    expect(justArrived("n0")).toBe(false);
  });

  it("checks again after a fetch that was already running when told of a change", async () => {
    let release!: (v: unknown) => void;
    net.fetch.mockReturnValueOnce(new Promise((r) => { release = r; }));
    const loading = refreshDocuments();
    const checking = refreshDocumentsIfChanged();
    const fingerprint = { ok: true, json: async () => ({ count: 2, updated_at: "t2" }) };
    net.fetch.mockResolvedValueOnce(fingerprint);
    respond([doc("a"), doc("b")]);
    release({ ok: true, headers: new Headers({ "X-Library-Version": "1:t1" }), json: async () => [doc("a")] });
    await loading;
    await checking;
    expect(net.fetch.mock.calls.map((c) => c[0])).toEqual(["/api/user/documents", "/api/user/documents/version", "/api/user/documents"]);
    expect(getDocumentsState().documents).toEqual([doc("a"), doc("b")]);
  });
});
