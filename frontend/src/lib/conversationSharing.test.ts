import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("./authFetch", () => ({ authFetch: vi.fn() }));

import { authFetch } from "./authFetch";
import { createConversationShareLink, getConversationShareStatus, ShareRestrictedError } from "./conversationSharing";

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
