import { afterEach, describe, expect, it, vi } from "vitest";
import { getConversation, prefetchConversation } from "./conversationCache";

const answer = (status: number, body: unknown = {}) => vi.fn(async () => new Response(JSON.stringify(body), { status }));

afterEach(() => vi.unstubAllGlobals());

describe("getConversation", () => {
  it("answers null for a conversation that does not exist", async () => {
    vi.stubGlobal("fetch", answer(404));
    await expect(getConversation("gone")).resolves.toBeNull();
  });

  it("rejects when the server could not say", async () => {
    vi.stubGlobal("window", { dispatchEvent: () => true });
    vi.stubGlobal("fetch", answer(503));
    await expect(getConversation("a")).rejects.toThrow("503");
    vi.stubGlobal("fetch", vi.fn(async () => { throw new TypeError("offline"); }));
    await expect(getConversation("a")).rejects.toThrow("offline");
  });

  it("does not remember a failed prefetch", async () => {
    vi.stubGlobal("fetch", answer(500));
    prefetchConversation("b");
    await new Promise((r) => setTimeout(r));
    vi.stubGlobal("fetch", answer(200, { id: "b" }));
    await expect(getConversation("b")).resolves.toEqual({ id: "b" });
  });
});
