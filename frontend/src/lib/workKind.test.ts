import { describe, expect, it } from "vitest";
import { displayVenue, filelessKind, fileBadge, formatPartialDate, isWebPage, itemTypeLabel, kindNote, kindOf, ITEM_TYPES, todayISO, webHost } from "./workKind";

describe("fileBadge", () => {
  it("says an imported entry's PDF is on its way, not missing", () => {
    const b = fileBadge({ has_pdf: false, import_state: "pdf_pending" });
    expect(b?.label).toBe("Processing PDF");
    expect(b?.pending).toBe(true);
    // Settled without one: back to "No PDF".
    expect(fileBadge({ has_pdf: false, import_state: "" })?.pending).toBeUndefined();
    // Attached: nothing to say, whatever the state.
    expect(fileBadge({ has_pdf: true, import_state: "pdf_pending" })).toBeNull();
  });

  it("says No PDF for a paper, report or book stored without one", () => {
    expect(fileBadge({ has_pdf: false, item_type: "journalArticle" })?.label).toBe("No PDF");
    expect(fileBadge({ has_pdf: false, item_type: "report" })?.label).toBe("No PDF");
    expect(fileBadge({ has_pdf: false })?.label).toBe("No PDF");
  });
  it("says No PDF for a web page or software too, saying what that means", () => {
    expect(fileBadge({ has_pdf: false, item_type: "webpage" })?.title).toMatch(/^Web page in your library, cited by its address/);
    expect(fileBadge({ has_pdf: false, item_type: "computerProgram" })?.label).toBe("No PDF");
  });
  it("shows nothing when there is a PDF or the list does not say", () => {
    expect(fileBadge({ has_pdf: true, item_type: "report" })).toBeNull();
    expect(fileBadge({})).toBeNull();
  });
  it("does not treat inherited object keys as kinds", () => {
    expect(filelessKind("toString")).toBeUndefined();
  });
});

describe("kindNote", () => {
  it("says nothing about a paper", () => {
    expect(kindNote({ item_type: "conferencePaper" })).toBe("");
    expect(kindNote({ is_research_paper: true })).toBe("");
  });
  it("names the kind of anything else", () => {
    expect(kindNote({ item_type: "standard" })).toBe("Standard");
    expect(kindNote({ item_type: "webpage" })).toBe("Web page");
    expect(kindNote({})).toBe("Document");
  });
});

describe("displayVenue for a thesis", () => {
  it("names the university when there is no venue", () => {
    expect(displayVenue({ item_type: "thesis", publisher: "ETH Zurich" })).toBe("ETH Zurich");
    expect(displayVenue({ item_type: "thesis", venue: "Some series", publisher: "ETH Zurich" })).toBe("Some series");
  });
});

describe("displayVenue", () => {
  it("names where each kind of work comes from", () => {
    expect(displayVenue({ venue: "CCS", publisher: "ACM", is_research_paper: true })).toBe("CCS");
    expect(displayVenue({ item_type: "report", publisher: "Acme Labs" })).toBe("Acme Labs");
    expect(displayVenue({ item_type: "bookSection", venue: "The Book", publisher: "MIT Press" })).toBe("The Book");
    expect(displayVenue({ item_type: "presentation", work_fields: { "event-title": "FOSDEM" } })).toBe("FOSDEM");
    expect(displayVenue({ item_type: "webpage", source_url: "https://www.example.org/a" })).toBe("example.org");
  });
});

describe("web pages", () => {
  it("knows a web page, blog post and forum post from a paper", () => {
    expect(isWebPage({ item_type: "webpage" })).toBe(true);
    expect(isWebPage({ item_type: "blogPost" })).toBe(true);
    expect(isWebPage({ item_type: "forumPost" })).toBe(true);
    expect(isWebPage({ item_type: "journalArticle" })).toBe(false);
    expect(isWebPage({})).toBe(false);
    expect(isWebPage(null)).toBe(false);
  });
  it("reads the host off an address, and nothing off what is not one", () => {
    expect(webHost("https://www.Example.org/a?b")).toBe("example.org");
    expect(webHost("javascript:alert(1)")).toBe("");
    expect(webHost("file:///tmp/x.pdf")).toBe("");
    expect(webHost("not a url")).toBe("");
  });
  it("shows a web page's site, or its host when it has no site name", () => {
    expect(displayVenue({ item_type: "webpage", venue: "GNSS-SDR", source_url: "https://gnss-sdr.org/" })).toBe("GNSS-SDR");
    expect(displayVenue({ item_type: "webpage", venue: "", source_url: "https://www.gsc-europa.eu/x" })).toBe("gsc-europa.eu");
    expect(displayVenue({ item_type: "journalArticle", venue: "", source_url: "https://x.org" })).toBe("");
  });
  it("reads out a date as precisely as it is known", () => {
    expect(formatPartialDate("2015")).toBe("2015");
    expect(formatPartialDate("2015-04")).toBe("April 2015");
    expect(formatPartialDate("2015-04-08")).toBe("8 April 2015");
    expect(formatPartialDate("")).toBe("");
  });
  it("gives today in the local calendar", () => {
    expect(todayISO(new Date(2026, 0, 5, 23, 30))).toBe("2026-01-05");
  });
});

describe("kindOf", () => {
  it("reads the kind off a known item type", () => {
    expect(kindOf({ item_type: "report", is_research_paper: true })).toBe("document");
    expect(kindOf({ item_type: "blogPost" })).toBe("web");
    expect(kindOf({ item_type: "bookSection" })).toBe("book");
    expect(kindOf({ item_type: "dataset" })).toBe("media");
  });
  it("falls back on what enrichment made of an untyped entry", () => {
    expect(kindOf({ is_research_paper: true })).toBe("paper");
    expect(kindOf({ item_type: "Article", is_research_paper: true })).toBe("paper");
    expect(kindOf({ venue_type: "book" })).toBe("book");
    expect(kindOf({})).toBe("document");
    expect(kindOf(null)).toBe("document");
  });
  it("names types for a reader", () => {
    expect(itemTypeLabel("newspaperArticle")).toBe("News article");
    expect(itemTypeLabel("toString")).toBe("");
  });
  it("has unique ids", () => {
    expect(new Set(ITEM_TYPES.map((t) => t.id)).size).toBe(ITEM_TYPES.length);
  });
});
