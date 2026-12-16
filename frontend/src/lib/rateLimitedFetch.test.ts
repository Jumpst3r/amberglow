import { describe, it, expect, vi } from "vitest";
import { rateLimitedFetch, retryAfterMs } from "./rateLimitedFetch";

const limited = (retryAfter?: string) =>
  new Response("{}", { status: 429, headers: retryAfter ? { "Retry-After": retryAfter } : {} });
const ok = () => new Response(JSON.stringify({ ok: true }), { status: 200 });

describe("rateLimitedFetch", () => {
  it("waits out 429s using Retry-After and returns the eventual success", async () => {
    const fetchImpl = vi.fn()
      .mockResolvedValueOnce(limited("4"))
      .mockResolvedValueOnce(limited("2"))
      .mockResolvedValueOnce(ok());
    const sleep = vi.fn<(ms: number) => Promise<void>>(async () => {});
    const res = await rateLimitedFetch("/x", { method: "POST" }, { fetchImpl, sleep, random: () => 0 });
    expect(res.status).toBe(200);
    expect(fetchImpl).toHaveBeenCalledTimes(3);
    expect(sleep.mock.calls.map((c) => c[0])).toEqual([4000, 2000]);
  });

  it("returns other errors without retrying", async () => {
    const fetchImpl = vi.fn().mockResolvedValue(new Response("{}", { status: 400 }));
    const sleep = vi.fn<(ms: number) => Promise<void>>(async () => {});
    const res = await rateLimitedFetch("/x", undefined, { fetchImpl, sleep });
    expect(res.status).toBe(400);
    expect(fetchImpl).toHaveBeenCalledTimes(1);
    expect(sleep).not.toHaveBeenCalled();
  });

  it("hands back an out-of-credits 429 at once, body still readable", async () => {
    const refused = new Response(JSON.stringify({ code: "ai_credits_exhausted", error: "You have used this month's AI credits." }), { status: 429 });
    const fetchImpl = vi.fn().mockResolvedValue(refused);
    const sleep = vi.fn<(ms: number) => Promise<void>>(async () => {});
    const res = await rateLimitedFetch("/x", undefined, { fetchImpl, sleep });
    expect(res.status).toBe(429);
    expect(fetchImpl).toHaveBeenCalledTimes(1);
    expect(sleep).not.toHaveBeenCalled();
    expect((await res.json()).code).toBe("ai_credits_exhausted");
  });

  it("hands back the 429 once the wait budget is spent", async () => {
    const fetchImpl = vi.fn().mockImplementation(async () => limited("10"));
    const sleep = vi.fn<(ms: number) => Promise<void>>(async () => {});
    const res = await rateLimitedFetch("/x", undefined, { fetchImpl, sleep, random: () => 0, maxWaitMs: 25_000 });
    expect(res.status).toBe(429);
    expect(sleep).toHaveBeenCalledTimes(2);
  });

  it("falls back to a default wait when Retry-After is missing or unparseable", () => {
    expect(retryAfterMs(limited())).toBe(5000);
    expect(retryAfterMs(limited("soon"))).toBe(5000);
    expect(retryAfterMs(limited("3"))).toBe(3000);
  });
});
