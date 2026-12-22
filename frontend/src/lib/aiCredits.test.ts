import { describe, it, expect, vi } from "vitest";
import { creditsExhaustedMessage, creditsLeft, creditsLevel, creditsPercent, creditsUploadNote, renewalDay, renewalMoment, type AICredits } from "./aiCredits";

const base: AICredits = {
  used_credits: 0, limit_credits: 1000, fraction: 0, warn: false, exhausted: false,
  resets_at: "2027-01-01T00:00:00Z",
};

describe("AI credits", () => {
  it("reads the level off the server's flags", () => {
    expect(creditsLevel(base)).toBe("ok");
    expect(creditsLevel({ ...base, used_credits: 850, fraction: 0.85, warn: true })).toBe("warning");
    expect(creditsLevel({ ...base, used_credits: 1000, fraction: 1, warn: true, exhausted: true })).toBe("full");
    // No limit: nothing to run out of, however much is used.
    expect(creditsLevel({ ...base, limit_credits: 0, used_credits: 5000 })).toBe("ok");
  });

  it("clamps the bar and never shows negative credits left", () => {
    const over = { ...base, used_credits: 1200, fraction: 1.2, exhausted: true };
    expect(creditsPercent(over)).toBe(100);
    expect(creditsLeft(over)).toBe(0);
    expect(creditsPercent({ ...base, limit_credits: 0 })).toBe(0);
  });

  it("names the renewal day in UTC", () => {
    // Midnight UTC on the 1st is still the 31st west of Greenwich.
    expect(renewalDay("2027-01-01T00:00:00Z")).toMatch(/1/);
    expect(renewalDay("not a date")).toBeNull();
    expect(renewalDay(undefined)).toBeNull();
  });

  it("prefers the server's sentence, and makes one without it", () => {
    expect(creditsExhaustedMessage({ error: "You have used this month's AI credits. They renew on 1 January." }))
      .toBe("You have used this month's AI credits. They renew on 1 January.");
    expect(creditsExhaustedMessage({ resets_at: "2027-01-01T00:00:00Z" })).toMatch(/^You have used this month's AI credits\. They renew on /);
    expect(creditsExhaustedMessage(null)).toBe("You have used this month's AI credits.");
  });
});

describe("AI credits gating", () => {
  it("closes asking only for a limited account that can't cover an answer", async () => {
    const { creditsBlockAnswers } = await import("./aiCredits");
    expect(creditsBlockAnswers(null)).toBe(false);
    expect(creditsBlockAnswers(base)).toBe(false);
    // 900 used of 1000 with a 126-credit answer: the server says exhausted.
    expect(creditsBlockAnswers({ ...base, used_credits: 900, exhausted: true })).toBe(true);
    expect(creditsBlockAnswers({ ...base, limit_credits: 0, exhausted: true })).toBe(false);
  });

  it("says why asking is closed: too few left, or none", async () => {
    const { creditsBlockedNote } = await import("./aiCredits");
    const few = creditsBlockedNote({ ...base, used_credits: 900, exhausted: true });
    expect(few).toContain("Too few AI credits are left for an answer (100 left)");
    expect(few).toContain("Questions resume on ");
    expect(few).toContain("library, reading and notes keep working");
    expect(creditsBlockedNote({ ...base, used_credits: 1000, exhausted: true })).toContain("You have used this month's AI credits.");
  });

  it("recognises a refusal by its code, in either field", async () => {
    const { isCreditsRefusal } = await import("./aiCredits");
    expect(isCreditsRefusal({ code: "ai_credits_exhausted" })).toBe(true);
    // The answer stream puts the code in `error`.
    expect(isCreditsRefusal({ error: "ai_credits_exhausted", message: "…" })).toBe(true);
    expect(isCreditsRefusal({ code: "rate_limited" })).toBe(false);
    expect(isCreditsRefusal(null)).toBe(false);
  });

  it("reads a refusal off a response and tells the app", async () => {
    const { creditsRefusalMessage, onAICreditsRefused } = await import("./aiCredits");
    // The app listens on window; these tests run without a DOM.
    vi.stubGlobal("window", new EventTarget());
    let told = 0;
    const off = onAICreditsRefused(() => { told++; });
    const refused = new Response(JSON.stringify({
      code: "ai_credits_exhausted", error: "You have too few AI credits left for this (12 credits). They renew on 1 January.",
    }), { status: 429 });
    expect(await creditsRefusalMessage(refused)).toContain("too few AI credits");
    expect(told).toBe(1);
    // The body is still there for the caller.
    expect((await refused.json()).code).toBe("ai_credits_exhausted");
    expect(await creditsRefusalMessage(new Response("{}", { status: 429 }))).toBeNull();
    expect(await creditsRefusalMessage(new Response("{}", { status: 500 }))).toBeNull();
    off();
    vi.unstubAllGlobals();
  });
});

describe("renewalMoment", () => {
  it("counts the days to the renewal, rounding up", () => {
    const m = renewalMoment("2027-01-01T00:00:00Z", new Date("2026-12-16T18:00:00Z"));
    expect(m?.inDays).toBe(16);
    expect(m?.when).toContain(" at ");
  });

  it("is null without a usable date", () => {
    expect(renewalMoment(undefined)).toBeNull();
    expect(renewalMoment("not a date")).toBeNull();
  });
});

describe("creditsUploadNote", () => {
  const credits = (used_credits: number) => ({
    used_credits, limit_credits: 1000, fraction: used_credits / 1000, warn: true, exhausted: true, resets_at: "2027-01-01T00:00:00Z",
  });

  it("says used up only when nothing is left", () => {
    expect(creditsUploadNote(credits(1000)).lead).toBe("Your AI credits are used up.");
    expect(creditsUploadNote(credits(1012)).lead).toBe("Your AI credits are used up.");
    expect(creditsUploadNote(credits(988)).lead).toBe("You have 12 AI credits left.");
    expect(creditsUploadNote(credits(999)).lead).toBe("You have 1 AI credit left.");
  });
});
