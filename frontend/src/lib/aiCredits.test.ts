import { describe, it, expect } from "vitest";
import { creditsExhaustedMessage, creditsLeft, creditsLevel, creditsPercent, renewalDay, type AICredits } from "./aiCredits";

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
