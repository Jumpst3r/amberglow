import { describe, expect, it } from "vitest";
import { fieldPatch, fieldValue, sourceOf, workFieldsFor } from "./workFields";
import { ITEM_TYPES } from "./workKind";
import type { UserDocument } from "../types/library";

const doc = (over: Partial<UserDocument>): UserDocument => ({ venue: "", publisher: "", pub_year: "", ...over }) as UserDocument;

describe("workFieldsFor", () => {
  it("asks a report for its institution and number", () => {
    const labels = workFieldsFor("report").map((f) => f.label);
    expect(labels).toEqual(expect.arrayContaining(["Institution", "Report number", "Published"]));
  });
  it("asks nothing of papers and web pages, which have their own places", () => {
    expect(workFieldsFor("journalArticle")).toEqual([]);
    expect(workFieldsFor("webpage")).toEqual([]);
    expect(workFieldsFor(undefined)).toEqual([]);
    expect(workFieldsFor("toString")).toEqual([]);
  });
  it("has fields for every pickable type that is not a paper or a web page", () => {
    for (const t of ITEM_TYPES) {
      if (!t.pick || t.kind === "paper" || t.kind === "web") continue;
      expect(workFieldsFor(t.id).length, t.id).toBeGreaterThan(0);
    }
  });
});

describe("fieldValue and fieldPatch", () => {
  it("reads columns and work fields", () => {
    const d = doc({ publisher: "Acme", work_fields: { ISBN: "978-1" }, pub_year: "2021" });
    expect(fieldValue(d, { column: "publisher" })).toBe("Acme");
    expect(fieldValue(d, { work: "ISBN" })).toBe("978-1");
    expect(fieldValue(d, { column: "pub_date" })).toBe("2021");
    expect(fieldValue(doc({ pub_date: "2021-04", pub_year: "2021" }), { column: "pub_date" })).toBe("2021-04");
  });
  it("saves a work field inside work_fields", () => {
    expect(fieldPatch({ work: "edition" }, "2nd")).toEqual({ work_fields: { edition: "2nd" } });
    expect(fieldPatch({ column: "number" }, "TR-1")).toEqual({ number: "TR-1" });
  });
});

describe("sourceOf", () => {
  it("names who issued a work that is not a paper", () => {
    expect(sourceOf(doc({ item_type: "report", publisher: "Acme Labs" }))).toBe("Acme Labs");
    expect(sourceOf(doc({ item_type: "bookSection", venue: "The Book", publisher: "MIT Press" }))).toBe("The Book");
    expect(sourceOf(doc({ item_type: "presentation", work_fields: { "event-title": "FOSDEM" } }))).toBe("FOSDEM");
  });
  it("keeps a paper's venue", () => {
    expect(sourceOf(doc({ venue: "CCS", publisher: "ACM" }))).toBe("CCS");
    expect(sourceOf(doc({ item_type: "journalArticle", venue: "Nature", publisher: "Springer" }))).toBe("Nature");
  });
});
