import { afterEach, describe, expect, it, vi } from "vitest";

const authFetch = vi.fn();
vi.mock("./authFetch", () => ({ authFetch: (...args: unknown[]) => authFetch(...args) }));

import { getPdfObjectUrl, isPdfMissing, PdfFetchError } from "./pdfCache";

afterEach(() => { authFetch.mockReset(); });

describe("getPdfObjectUrl errors", () => {
  it("rejects a 404 as a missing file", async () => {
    authFetch.mockResolvedValue(new Response(JSON.stringify({ error: "PDF not available" }), { status: 404 }));
    const err = await getPdfObjectUrl("doc-missing").catch((e: unknown) => e);
    expect(err).toBeInstanceOf(PdfFetchError);
    expect((err as PdfFetchError).status).toBe(404);
    expect(isPdfMissing(err)).toBe(true);
  });

  it("tells any other failure apart from a missing file", async () => {
    authFetch.mockResolvedValue(new Response("", { status: 502 }));
    const err = await getPdfObjectUrl("doc-502").catch((e: unknown) => e);
    expect(isPdfMissing(err)).toBe(false);
    expect(isPdfMissing(new Error("network down"))).toBe(false);
  });

  it("does not keep a failed fetch, so trying again asks the server again", async () => {
    authFetch.mockResolvedValue(new Response("", { status: 404 }));
    await getPdfObjectUrl("doc-retry").catch(() => {});
    await Promise.resolve();
    await getPdfObjectUrl("doc-retry").catch(() => {});
    expect(authFetch).toHaveBeenCalledTimes(2);
  });
});
