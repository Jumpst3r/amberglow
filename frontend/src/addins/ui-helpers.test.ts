import { describe, expect, it } from "vitest";
import { cslMeta, metaLine, shortVenue } from "./ui-helpers";

describe("shortVenue", () => {
  it("prefers the acronym a venue ends with", () => {
    expect(shortVenue("Proceedings of the 2025 ACM SIGSAC Conference on Computer and Communications Security (CCS '25)")).toBe("CCS '25");
    expect(shortVenue("2024 IEEE Symposium on Security and Privacy (SP)")).toBe("SP");
  });

  it("drops the 'Proceedings of the 2025 …' preamble", () => {
    expect(shortVenue("Proceedings of the 33rd USENIX Security Symposium")).toBe("USENIX Security Symposium");
    expect(shortVenue("Proc. of the 2023 Workshop on Privacy")).toBe("Workshop on Privacy");
    expect(shortVenue("Nature")).toBe("Nature");
    expect(shortVenue(undefined)).toBe("");
  });
});

describe("metaLine", () => {
  it("reads the same for library hits and stored CSL: first author et al. · year · venue", () => {
    expect(metaLine("Ruiyi Zhang, Albert Cheu, Adrià Gascón, Daniel Moghimi", "2025", "IEEE S&P")).toBe("Zhang et al. · 2025 · IEEE S&P");
    expect(cslMeta({
      id: "x",
      type: "article",
      title: "T",
      author: [{ family: "Khosla" }, { family: "Lee" }, { family: "Park" }],
      issued: { "date-parts": [[2026]] },
    }).meta).toBe("Khosla et al. · 2026");
  });

  it("keeps two authors and an et al. given as text", () => {
    expect(metaLine("Georgi Ganev, Emiliano De Cristofaro", "2025", "")).toBe("Ganev & De Cristofaro · 2025");
    expect(metaLine("Edward J. Hu et al.", 2021, "")).toBe("Hu et al. · 2021");
    expect(metaLine("Jan De Meulemeester, Luca Wilke, David Oswald", 2025, "")).toBe("De Meulemeester et al. · 2025");
    expect(metaLine("Ludwig van Beethoven", 1808, "")).toBe("van Beethoven · 1808");
  });
});
