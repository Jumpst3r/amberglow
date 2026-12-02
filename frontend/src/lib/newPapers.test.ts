import { describe, expect, it } from "vitest";
import { isUnopened, newPaperIds } from "./newPapers";

/** The two fields the marker is decided from, and nothing else. */
const doc = (id: string, opened_at: string | null = null) => ({ id, opened_at });

describe("isUnopened", () => {
  it("treats a missing timestamp as never opened", () => {
    expect(isUnopened({ opened_at: null })).toBe(true);
    expect(isUnopened({ opened_at: undefined })).toBe(true);
    expect(isUnopened({})).toBe(true);
  });

  it("treats any recorded open as opened", () => {
    expect(isUnopened({ opened_at: "2026-01-02T03:04:05Z" })).toBe(false);
  });
});

describe("newPaperIds", () => {
  it("marks only the papers never opened", () => {
    const ids = newPaperIds([doc("a"), doc("b", "2026-01-01T00:00:00Z"), doc("c")]);
    expect([...ids].sort()).toEqual(["a", "c"]);
  });

  it("drops a paper opened in this session, before the server says so", () => {
    // The write has been fired but the list has not been refetched, so the row
    // still arrives with a null timestamp. Re-marking it would read as the
    // reader's click never landing.
    const ids = newPaperIds([doc("a"), doc("b")], new Set(["a"]));
    expect([...ids]).toEqual(["b"]);
  });

  it("never marks a paper from a collection shared with the reader", () => {
    // opened_at belongs to the library that owns the row; a reader who cannot
    // clear the marker must not be shown one.
    const ids = newPaperIds([doc("mine"), doc("theirs")], new Set(), new Set(["theirs"]));
    expect([...ids]).toEqual(["mine"]);
  });

  it("does not mark papers brought over from Zotero or a .bib/.ris file", () => {
    const docs = [
      { id: "z", opened_at: null, imported_via: "zotero" },
      { id: "b", opened_at: null, imported_via: "refimport" },
      { id: "u", opened_at: null, imported_via: "upload" },
      { id: "x", opened_at: null, imported_via: "extension" },
    ];
    expect([...newPaperIds(docs)].sort()).toEqual(["u", "x"]);
  });

  it("is empty for a library where everything has been opened", () => {
    const ids = newPaperIds([doc("a", "2026-01-01T00:00:00Z"), doc("b", "2026-02-01T00:00:00Z")]);
    expect(ids.size).toBe(0);
  });

  it("holds no opinion about how recently a paper was added", () => {
    // "New" means unopened, not recent: an old paper nobody ever opened stays
    // marked, and a paper added this morning and read at once does not.
    const ids = newPaperIds([doc("old-and-unread"), doc("new-and-read", "2026-09-10T08:00:00Z")]);
    expect([...ids]).toEqual(["old-and-unread"]);
  });
});
