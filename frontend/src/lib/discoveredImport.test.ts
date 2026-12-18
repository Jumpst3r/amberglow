import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("./authFetch", () => ({ authFetch: vi.fn() }));

import { authFetch } from "./authFetch";
import { addDiscoveredReference } from "./discoveredImport";

const mockFetch = vi.mocked(authFetch);

function respond(status: number, body: unknown) {
  mockFetch.mockResolvedValueOnce(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));
}

afterEach(() => mockFetch.mockReset());

describe("adding a discovered paper without its PDF", () => {
  it("posts the DOI and collection to add-reference", async () => {
    respond(201, { doc_id: "d1", collection: "Thesis" });
    expect(await addDiscoveredReference({ doi: "10.1145/123", collection: "Thesis" })).toEqual({ status: "reference" });
    const [url, init] = mockFetch.mock.calls[0];
    expect(url).toBe("/api/user/add-reference");
    expect(JSON.parse(String(init?.body))).toEqual({ doi: "10.1145/123", collection: "Thesis" });
  });

  it("says a paper is already in the library, and which copy, rather than that it is being added", async () => {
    respond(409, { error: "That paper is already in your library.", is_duplicate: true, duplicate_of: "d0" });
    expect(await addDiscoveredReference({ doi: "10.1145/123" })).toEqual({ status: "duplicate", docId: "d0" });
    respond(409, { is_duplicate: true });
    expect(await addDiscoveredReference({ doi: "10.1145/123" })).toEqual({ status: "duplicate" });
  });

  it("falls back to a generic reason when the server gives none", async () => {
    respond(500, {});
    expect(await addDiscoveredReference({ doi: "10.1145/123" })).toEqual({ status: "error", message: "Couldn't add that reference." });
  });

  it("passes the server's reason on when the DOI has no record", async () => {
    respond(404, { error: "No record found for that DOI." });
    expect(await addDiscoveredReference({ doi: "10.1145/123" })).toEqual({ status: "error", message: "No record found for that DOI." });
  });

  it("never throws on a network failure", async () => {
    mockFetch.mockRejectedValueOnce(new Error("offline"));
    const r = await addDiscoveredReference({ doi: "10.1145/123" });
    expect(r.status).toBe("error");
  });
});
