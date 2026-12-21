import { describe, expect, it } from "vitest";
import { shortVenueLabel } from "./venueShort";
import { familyName } from "./authors";
import type { AcademicVenue } from "../types/library";

describe("shortVenueLabel", () => {
  it("keeps short venues as they are", () => {
    expect(shortVenueLabel("EUROCRYPT")).toBe("EUROCRYPT");
    expect(shortVenueLabel("")).toBe("");
  });

  it("uses the label before a colon", () => {
    expect(shortVenueLabel("CCS '22: ACM SIGSAC Conference on Computer and Communications Security")).toBe("CCS");
  });

  it("finds an acronym followed by a year", () => {
    expect(shortVenueLabel("Proceedings of the 2017 ASIACCS '17, Abu Dhabi")).toBe("ASIACCS");
  });

  it("maps well-known long names", () => {
    expect(shortVenueLabel("IEEE Symposium on Security and Privacy")).toBe("IEEE S&P");
    expect(shortVenueLabel("26th USENIX Security Symposium")).toBe("USENIX Security");
  });

  it("prefers the taxonomy abbreviation", () => {
    const tv: AcademicVenue = { id: 1, subcategory_id: 1, name: "Network and Distributed System Security Symposium", abbreviation: "NDSS", venue_type: "conference", sort_order: 0 };
    expect(shortVenueLabel("Network and Distributed System Security Symposium 2021", [tv])).toBe("NDSS");
  });

  it("falls back to the full venue", () => {
    const v = "Journal of Something Without An Acronym";
    expect(shortVenueLabel(v)).toBe(v);
  });
});

describe("familyName", () => {
  it("takes the last word, with lower-case particles", () => {
    expect(familyName("Aner Ben-Efraim")).toBe("Ben-Efraim");
    expect(familyName("Stephan van Schaik")).toBe("van Schaik");
    expect(familyName("Plato")).toBe("Plato");
  });
});

describe("shortVenueLabel on a crafted venue", () => {
  it("returns at once for a long run of acronym characters", () => {
    const v = "A&".repeat(20000);
    const start = performance.now();
    expect(shortVenueLabel(v)).toBe(v);
    expect(performance.now() - start).toBeLessThan(500);
  });
});
