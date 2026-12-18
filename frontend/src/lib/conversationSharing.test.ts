import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("./authFetch", () => ({ authFetch: vi.fn() }));

import { authFetch } from "./authFetch";
import { createConversationShareLink, getConversationShareStatus, restrictedSourceReason, ShareRestrictedError } from "./conversationSharing";

const mockFetch = vi.mocked(authFetch);

function respond(status: number, body: unknown) {
  mockFetch.mockResolvedValueOnce(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));
}

afterEach(() => mockFetch.mockReset());

describe("conversation share licences", () => {
  const restricted = [{ doc_id: "d1", title: "A paper", license: "arxiv-nonexclusive", license_label: "arXiv licence", pending: false }];

  it("turns a licence refusal into a ShareRestrictedError naming the papers", async () => {
    respond(403, { error: "can't be shared", code: "license_restricted", restricted_sources: restricted });
    const err = await createConversationShareLink("c1").catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ShareRestrictedError);
    expect((err as ShareRestrictedError).restricted).toEqual(restricted);
    expect((err as Error).message).toBe("can't be shared");
  });

  it("keeps other failures plain errors", async () => {
    respond(500, { error: "boom" });
    const err = await createConversationShareLink("c1").catch((e: unknown) => e);
    expect(err).not.toBeInstanceOf(ShareRestrictedError);
    expect((err as Error).message).toBe("boom");
  });

  it("reports whether a conversation may be shared", async () => {
    respond(200, { links: [], shareable: false, restricted_sources: restricted });
    expect(await getConversationShareStatus("c1")).toEqual({ links: [], shareable: false, restricted });
  });

  it("treats a server that sends no verdict as shareable", async () => {
    respond(200, { links: [] });
    expect((await getConversationShareStatus("c1")).shareable).toBe(true);
  });
});

describe("why a paper keeps a conversation off a public link", () => {
  const base = { doc_id: "d1", title: "A paper", license: "", license_label: "", pending: false };

  it("tells the owner how to get a paper with no DOI checked, since it never is on its own", () => {
    const why = restrictedSourceReason({ ...base, pending: true, needs_identifier: true });
    expect(why).toMatch(/no DOI/);
    expect(why).toMatch(/Add the paper’s DOI in its Details/);
  });

  it("says a paper with a DOI is only waiting for its lookup", () => {
    expect(restrictedSourceReason({ ...base, pending: true })).toMatch(/not checked yet.*try again shortly/);
  });

  it("names a restrictive licence, or the lack of one", () => {
    expect(restrictedSourceReason({ ...base, license: "arxiv-nonexclusive", license_label: "arXiv licence" })).toBe("arXiv licence");
    expect(restrictedSourceReason(base)).toBe("No open licence found");
  });

  it("says when the paper is no longer readable", () => {
    expect(restrictedSourceReason({ ...base, unavailable: true, license_label: "No longer in your library" })).toBe("No longer in your library");
  });
});
