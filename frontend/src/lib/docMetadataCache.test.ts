import { afterEach, expect, it, vi } from "vitest";
import { fetchDocMetadata } from "./docMetadataCache";

const answer = (status: number, body: unknown = {}) => vi.fn(async () => new Response(JSON.stringify(body), { status }));

afterEach(() => vi.unstubAllGlobals());

it("tells a missing paper from a server that failed", async () => {
  vi.stubGlobal("window", { dispatchEvent: () => true });
  vi.stubGlobal("fetch", answer(404));
  await expect(fetchDocMetadata("gone")).resolves.toBeNull();
  vi.stubGlobal("fetch", answer(502));
  await expect(fetchDocMetadata("busy")).rejects.toThrow("502");
});
