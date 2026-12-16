import { describe, expect, it } from "vitest";
import { uploadZoteroInChunks, type Send } from "./chunkedUpload";
import type { UploadResult } from "./uploadWithProgress";

type Call = { method: string; url: string; size: number };

function fakeServer(script: (call: Call, n: number) => UploadResult | "network") {
  const calls: Call[] = [];
  const send: Send = async (method, url, body, onProgress) => {
    const size = body instanceof Blob ? body.size : 0;
    const call = { method, url, size };
    calls.push(call);
    const out = script(call, calls.filter((c) => c.url === url).length);
    if (out === "network") throw new Error("network error");
    if (out.ok) onProgress(size, size);
    return out;
  };
  return { calls, deps: { send, sleep: async () => {} } };
}

const ok = (data: Record<string, unknown> = {}, status = 200): UploadResult => ({ ok: true, status, data });
const fail = (status: number, error?: string): UploadResult => ({ ok: false, status, data: error ? { error } : {} });
const started = ok({ upload_id: "tok/1", chunk_size: 4 }, 201);

describe("uploadZoteroInChunks", () => {
  const file = new File(["0123456789"], "export.zip");

  it("sends the file in pieces and then starts the import", async () => {
    const { calls, deps } = fakeServer((c) =>
      c.url.endsWith("/uploads") ? started : c.url.endsWith("/complete") ? ok({ job_id: "j1" }, 202) : ok({}, 204));
    const progress: number[] = [];
    const res = await uploadZoteroInChunks(file, { collection: "Papers" }, (p) => progress.push(p), deps);

    expect(res).toEqual({ ok: true, status: 202, data: { job_id: "j1" } });
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      "POST /api/user/import-zotero/uploads",
      "PUT /api/user/import-zotero/uploads/tok%2F1/chunks/0",
      "PUT /api/user/import-zotero/uploads/tok%2F1/chunks/1",
      "PUT /api/user/import-zotero/uploads/tok%2F1/chunks/2",
      "POST /api/user/import-zotero/uploads/tok%2F1/complete",
    ]);
    expect(calls.slice(1, 4).map((c) => c.size)).toEqual([4, 4, 2]);
    expect(progress.at(-1)).toBe(1);
  });

  it("retries a piece after a network error or a 5xx", async () => {
    const { calls, deps } = fakeServer((c, n) => {
      if (c.url.endsWith("/uploads")) return started;
      if (c.url.endsWith("/chunks/1")) return n === 1 ? "network" : n === 2 ? fail(502) : ok({}, 204);
      if (c.url.endsWith("/complete")) return ok({ job_id: "j1" }, 202);
      return ok({}, 204);
    });
    const res = await uploadZoteroInChunks(file, {}, () => {}, deps);
    expect(res.ok).toBe(true);
    expect(calls.filter((c) => c.url.endsWith("/chunks/1"))).toHaveLength(3);
  });

  it("stops on a refusal that a retry would not fix", async () => {
    const { calls, deps } = fakeServer((c) =>
      c.url.endsWith("/uploads") ? started : fail(404, "unknown or expired upload; start the import again"));
    const res = await uploadZoteroInChunks(file, {}, () => {}, deps);
    expect(res).toMatchObject({ ok: false, status: 404, data: { error: "unknown or expired upload; start the import again" } });
    expect(calls).toHaveLength(2);
  });

  it("does not retry a piece refused for want of AI credits", async () => {
    const outOfCredits: UploadResult = { ok: false, status: 429, data: { code: "ai_credits_exhausted", error: "You have used this month's AI credits." } };
    const { calls, deps } = fakeServer((c) => (c.url.endsWith("/uploads") ? started : outOfCredits));
    const res = await uploadZoteroInChunks(file, {}, () => {}, deps);
    expect(res).toMatchObject({ ok: false, status: 429, data: { code: "ai_credits_exhausted" } });
    expect(calls.filter((c) => c.url.includes("/chunks/"))).toHaveLength(1);
  });

  it("returns the start refusal, such as a file over the limit", async () => {
    const { calls, deps } = fakeServer(() => fail(413, "file exceeds maximum allowed size (768 MB)"));
    const res = await uploadZoteroInChunks(file, {}, () => {}, deps);
    expect(res.status).toBe(413);
    expect(calls).toHaveLength(1);
  });

  it("gives up on a piece after four attempts", async () => {
    const { calls, deps } = fakeServer((c) => (c.url.endsWith("/uploads") ? started : fail(503)));
    const res = await uploadZoteroInChunks(file, {}, () => {}, deps);
    expect(res).toMatchObject({ ok: false, status: 503 });
    expect(calls.filter((c) => c.url.includes("/chunks/"))).toHaveLength(4);
  });
});
