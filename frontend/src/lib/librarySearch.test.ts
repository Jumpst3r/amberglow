import { describe, expect, it } from "vitest";
import { matchDocument, mergeServerHit, nonTitleFields } from "./librarySearch";
import type { UserDocument } from "../types/library";

function doc(over: Partial<UserDocument> = {}): UserDocument {
  return {
    id: "d1",
    file_name: "aex-notify.pdf",
    description: "AEX-Notify: Architectural Support for Atomic Exceptions",
    authors: "Scott Constable, Jo Van Bulck",
    version: "1",
    collection: "Enclaves",
    chunk_count: 1,
    page_count: 10,
    is_research_paper: true,
    dblp_rec: "",
    dblp_checked_at: null,
    venue: "USENIX Security",
    venue_type: "conference",
    pub_year: "2023",
    doi: "10.1145/3576915.3616607",
    publisher: "",
    bibtex_url: "",
    citation_count: 3,
    abstract: "We add a hardware notification for asynchronous enclave exits.",
    read_pages_max: 0,
    reading_progress_updated_at: null,
    read_later: false,
    read_later_added_at: null,
    tags: [{ id: "t1", name: "enclaves", color: "" }],
    created_at: "2026-01-01T00:00:00Z",
    ...over,
  };
}

describe("matchDocument", () => {
  it("matches a partial word in the title", () => {
    const m = matchDocument(doc(), "notif");
    expect(m?.fields[0]).toBe("title");
  });

  it("matches an author without fuzzing them", () => {
    expect(matchDocument(doc(), "Van Bulck")?.fields).toContain("authors");
    // A typo in an author name would produce confident nonsense, so it does not match.
    expect(matchDocument(doc(), "Van Bluck")).toBeNull();
  });

  it("matches the venue, the year, the DOI, a tag and the abstract", () => {
    expect(matchDocument(doc(), "USENIX")?.fields).toContain("venue");
    expect(matchDocument(doc(), "2023")?.fields).toContain("year");
    expect(matchDocument(doc(), "10.1145/3576915")?.fields).toContain("doi");
    expect(matchDocument(doc(), "enclaves")?.fields).toContain("tags");
    expect(matchDocument(doc(), "asynchronous enclave exits")?.fields).toContain("abstract");
  });

  it("ranks a title hit above an author hit", () => {
    const title = matchDocument(doc(), "Atomic")!;
    const author = matchDocument(doc(), "Constable")!;
    expect(title.score).toBeGreaterThan(author.score);
  });

  it("returns null when nothing matched", () => {
    expect(matchDocument(doc(), "photosynthesis")).toBeNull();
    expect(matchDocument(doc(), "   ")).toBeNull();
  });

  it("falls back to the filename when there is no title", () => {
    const m = matchDocument(doc({ description: "" }), "notify");
    expect(m?.fields).toContain("title");
  });
});

describe("mergeServerHit", () => {
  it("admits a paper the client could not match at all", () => {
    const merged = mergeServerHit(null, ["notes"]);
    expect(merged?.fields).toEqual(["notes"]);
    expect(merged?.score).toBeGreaterThan(0);
  });

  it("adds fields to a paper the client already matched, keeping its score", () => {
    const client = matchDocument(doc(), "notif")!;
    const merged = mergeServerHit(client, ["notes", "highlights"])!;
    expect(merged.score).toBe(client.score);
    expect(merged.fields).toEqual([...client.fields, "notes", "highlights"]);
  });

  it("never re-asserts the title — the client decided that with more information", () => {
    expect(mergeServerHit(null, ["metadata"])).toBeNull();
  });

  it("is a no-op with no server sources", () => {
    const client = matchDocument(doc(), "notif")!;
    expect(mergeServerHit(client, undefined)).toBe(client);
    expect(mergeServerHit(client, [])).toBe(client);
  });
});

describe("nonTitleFields", () => {
  it("says nothing about a paper found by its title", () => {
    expect(nonTitleFields(matchDocument(doc(), "notif")!)).toEqual([]);
  });

  it("names every place a paper found some other way was matched", () => {
    const m = mergeServerHit(matchDocument(doc(), "Constable"), ["notes"])!;
    expect(nonTitleFields(m)).toContain("authors");
    expect(nonTitleFields(m)).toContain("notes");
  });

  it("names the filename when that is the only reason a row is here", () => {
    const m = matchDocument(doc({ description: "Some Other Title" }), "aex-notify")!;
    expect(nonTitleFields(m)).toEqual(["file"]);
  });

  it("is empty with no match at all", () => {
    expect(nonTitleFields(undefined)).toEqual([]);
  });
});
