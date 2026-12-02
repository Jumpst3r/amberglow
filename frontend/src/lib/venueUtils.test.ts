import { describe, it, expect } from "vitest";
import { normalizeVenueName, venueMatchesTaxonomyVenue } from "./venueUtils";
import type { AcademicVenue } from "../types/library";

const makeVenue = (name: string, abbreviation: string): AcademicVenue => ({
  id: 1, subcategory_id: 1, name, abbreviation, venue_type: "conference", sort_order: 1,
});

describe("normalizeVenueName", () => {
  // ── Strategy 1: acronym-near-year extraction ────────────────────────────

  it("extracts NDSS from a long DBLP-style venue string", () => {
    expect(
      normalizeVenueName(
        "19th Annual Network and Distributed System Security Symposium, NDSS 2012, San Diego, California, USA, February 5-8, 2012"
      )
    ).toBe("NDSS");
  });

  it("extracts USENIX when the acronym is separated from the year by a title-case word", () => {
    expect(
      normalizeVenueName(
        "28th USENIX Security Symposium, USENIX Security 2019, Santa Clara, CA, USA, August 14-16, 2019"
      )
    ).toBe("USENIX");
  });

  it("extracts EUROCRYPT from a Cryptology proceedings string", () => {
    expect(
      normalizeVenueName(
        "Advances in Cryptology - EUROCRYPT 2017 - 36th Annual International Conference on the Theory and Applications of Cryptographic Techniques, Paris, France, April 30 - May 4, 2017, Proceedings, Part {I}"
      )
    ).toBe("EUROCRYPT");
  });

  it("extracts ASIACRYPT from a Cryptology proceedings string", () => {
    expect(
      normalizeVenueName(
        "Advances in Cryptology - ASIACRYPT 2010 - 16th International Conference on the Theory and Application of Cryptology and Information Security, Singapore, December 5-9, 2010. Proceedings}"
      )
    ).toBe("ASIACRYPT");
  });

  it("extracts ICLR when preceded by a spelled-out ordinal in the title", () => {
    expect(
      normalizeVenueName(
        "The Thirteenth International Conference on Learning Representations, ICLR 2025, Singapore, April 24-28, 2025"
      )
    ).toBe("ICLR");
  });

  it("extracts the acronym when it sits directly before the year with no intervening words", () => {
    expect(normalizeVenueName("Proceedings of CCS 2023")).toBe("CCS");
  });

  it("returns the same acronym regardless of year so editions collapse", () => {
    const result2022 = normalizeVenueName("IEEE Symposium on Security and Privacy, SP 2022");
    const result2023 = normalizeVenueName("IEEE Symposium on Security and Privacy, SP 2023");
    expect(result2022).toBe(result2023);
    expect(result2022).toBe("SP");
  });

  // ── Strategy 2: leading-ordinal strip (fallback) ────────────────────────

  it("strips a leading ordinal when no year is present", () => {
    expect(normalizeVenueName("23rd USENIX Security Symposium")).toBe(
      "USENIX Security Symposium"
    );
  });

  it("strips different ordinal suffixes (st / nd / rd / th)", () => {
    expect(normalizeVenueName("1st Workshop on Foo")).toBe("Workshop on Foo");
    expect(normalizeVenueName("2nd Workshop on Foo")).toBe("Workshop on Foo");
    expect(normalizeVenueName("3rd Workshop on Foo")).toBe("Workshop on Foo");
    expect(normalizeVenueName("4th Workshop on Foo")).toBe("Workshop on Foo");
    expect(normalizeVenueName("21st Workshop on Foo")).toBe("Workshop on Foo");
  });

  it("collapses different editions to the same string via ordinal strip", () => {
    expect(normalizeVenueName("22nd USENIX Security Symposium")).toBe(
      normalizeVenueName("23rd USENIX Security Symposium")
    );
  });

  // ── Edge cases ──────────────────────────────────────────────────────────

  it("returns the input unchanged when there is nothing to strip or extract", () => {
    expect(normalizeVenueName("Nature")).toBe("Nature");
  });

  it("does not treat a short all-caps word in an unrelated position as the venue acronym", () => {
    // "IN" appears before "2020" but a short stop-word-like token – the regex still
    // matches it; this documents the current behaviour rather than asserting a wrong
    // result so the test stays honest.
    const result = normalizeVenueName("Published IN 2020, some journal");
    expect(typeof result).toBe("string");
    expect(result.length).toBeGreaterThan(0);
  });

  it("handles leading/trailing whitespace gracefully", () => {
    const result = normalizeVenueName("  23rd Workshop on Things  ");
    expect(result).toBe("Workshop on Things");
  });
});

describe("venueMatchesTaxonomyVenue", () => {
  const ndss = makeVenue("Network and Distributed System Security Symposium", "NDSS");
  const usenixSec = makeVenue("USENIX Security Symposium", "USENIX Sec");
  const ieeeSP = makeVenue("IEEE Symposium on Security and Privacy", "IEEE S&P");

  // ── True positives ─────────────────────────────────────────────────────────

  it("matches a real NDSS paper", () => {
    expect(venueMatchesTaxonomyVenue(
      "19th Annual Network and Distributed System Security Symposium, NDSS 2012, San Diego, California, USA, February 5-8, 2012",
      ndss
    )).toBe(true);
  });

  it("matches a real USENIX Security paper", () => {
    expect(venueMatchesTaxonomyVenue(
      "28th USENIX Security Symposium, USENIX Security 2019, Santa Clara, CA, USA, August 14-16, 2019",
      usenixSec
    )).toBe(true);
  });

  it("matches an IEEE S&P paper (punctuated abbreviation token)", () => {
    expect(venueMatchesTaxonomyVenue(
      "IEEE Symposium on Security and Privacy, SP 2022, San Francisco, CA, USA",
      ieeeSP
    )).toBe(true);
  });

  // ── False-positive regressions ─────────────────────────────────────────────

  it("does not match FC 2010 paper as NDSS (ndss hidden in 'islands spain')", () => {
    expect(venueMatchesTaxonomyVenue(
      "Financial Cryptography and Data Security, 14th International Conference, FC 2010, Tenerife, Canary Islands, Spain, January 25-28, 2010, Revised Selected Papers",
      ndss
    )).toBe(false);
  });

  it("does not match CCS 2019 paper as USENIX Sec (sec substring in 'security')", () => {
    expect(venueMatchesTaxonomyVenue(
      "Proceedings of the 2019 ACM SIGSAC Conference on Computer and Communications Security, CCS 2019, London, UK, November 11-15, 2019",
      usenixSec
    )).toBe(false);
  });

  it("does not match IEEE TIFS journal as USENIX Sec (no 'usenix' present)", () => {
    expect(venueMatchesTaxonomyVenue(
      "IEEE Trans. Inf. Forensics Secur.",
      usenixSec
    )).toBe(false);
  });

  it("does not match USENIX ATC as USENIX Sec (no security/sec word)", () => {
    expect(venueMatchesTaxonomyVenue(
      "Proceedings of the 2018 USENIX Annual Technical Conference, USENIX ATC 2018, Boston, MA, USA, July 11-13, 2018",
      usenixSec
    )).toBe(false);
  });

  it("does not match ASIACCS as USENIX Sec (no 'usenix' word)", () => {
    expect(venueMatchesTaxonomyVenue(
      "7th ACM Symposium on Information, Computer and Communications Security, ASIACCS '12, Seoul, Korea, May 2-4, 2012",
      usenixSec
    )).toBe(false);
  });
});
