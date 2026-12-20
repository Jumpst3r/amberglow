// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import type { CslItem } from "../lib/csl";
import type { CitationApi } from "./api";
import {
  type Bibliography,
  type BibliographyOptions,
  type CitationMark,
  type CitationText,
  type DocHost,
  type InsertOptions,
  type StoredData,
  mergeData,
  slimItem,
} from "./host";
import chicagoNotes from "../lib/csl/styles/chicago-notes.csl?raw";
import { resetStyleIndex } from "../lib/csl";
import { bibliographyHeading, citedPapers, insertCitation, previewCitation, previewContext, readCitation, syncDocument, unlinkDocument, updateCitation } from "./sync";

const library: Record<string, CslItem> = {
  a: { id: "key-a", type: "book", title: "Alpha", author: [{ family: "Ant", given: "A." }], issued: { "date-parts": [[2001]] }, abstract: "Long abstract", note: "private" },
  b: { id: "key-b", type: "book", title: "Beta", author: [{ family: "Bee", given: "B." }], issued: { "date-parts": [[2002]] } },
};

function fakeApi(available = library): CitationApi {
  return {
    search: async () => [],
    index: async () => ({ entries: [], truncated: false }),
    recent: async () => [],
    revoke: async () => {},
    fetchCsl: async (ids) => ({
      items: Object.fromEntries(ids.filter((id) => available[id]).map((id) => [id, { ...available[id], id }])),
      missing: ids.filter((id) => !available[id]),
    }),
  };
}

interface Mark {
  id: string;
  text: string;
  html?: string;
  link?: string;
  note?: boolean;
}

/** A document as a list of citation marks in reading order. */
class FakeDoc implements DocHost {
  readonly name = "word" as const;
  supportsNotes = false;
  supportsLinks = false;
  /** The options of the last bibliography write. */
  bibOpts: BibliographyOptions | undefined;
  /** What is saved in the file; a co-author's save lands here directly. */
  data: StoredData | null = null;
  marks: Mark[] = [];
  cursor = 0;
  bibliography: Bibliography | null = null;
  bibHeading: string | undefined;
  unlinked = false;
  async loadData() { return this.data ? structuredClone(this.data) : null; }
  async saveData(d: StoredData) { this.data = structuredClone(d); }
  async listCitations(): Promise<CitationMark[]> {
    let n = 0;
    return this.marks.map((m) => (m.note ? { id: m.id, note: ++n } : { id: m.id }));
  }
  async insertCitation(id: string, text: CitationText, opts?: InsertOptions) {
    this.marks.splice(this.cursor, 0, { id, text: text.text, note: opts?.note });
  }
  /** Host calls in order, for what must come last. */
  calls: string[] = [];
  caretStuck = false;
  async restoreCaret() {
    this.calls.push("restoreCaret");
    return !this.caretStuck;
  }
  async setCitationTexts(texts: Record<string, CitationText>) {
    this.calls.push("setCitationTexts");
    for (const m of this.marks) {
      if (texts[m.id] === undefined) continue;
      m.text = texts[m.id].text;
      m.html = texts[m.id].html;
      m.link = texts[m.id].link;
    }
  }
  async hasBibliography() { return this.bibliography !== null; }
  async writeBibliography(b: Bibliography, create: boolean, opts?: BibliographyOptions) {
    if (this.bibliography || create) {
      this.bibliography = b;
      this.bibHeading = opts?.heading;
      this.bibOpts = opts;
    }
    return this.bibliography !== null;
  }
  async renameCitations(renames: { index: number; id: string }[]) {
    for (const r of renames) this.marks[r.index].id = r.id;
  }
  async convertCitations(toNotes: boolean) {
    for (const m of this.marks) m.note = toNotes;
  }
  async unlinkCitations() {
    this.marks = [];
    this.bibliography = null;
    this.unlinked = true;
  }
  async getToken() { return null; }
  async setToken() {}
}

async function newDoc(style: StoredData["style"] = "apa") {
  const doc = new FakeDoc();
  await doc.saveData({ version: 1, style, clusters: {}, items: {} });
  return doc;
}

describe("insertCitation", () => {
  it("renumbers citations by reading order when one is inserted earlier", async () => {
    const doc = await newDoc("ieee");
    const api = fakeApi();

    await insertCitation(doc, api, ["a"]);
    expect(doc.marks.map((m) => m.text)).toEqual(["[1]"]);

    doc.cursor = 0; // before the first citation
    await insertCitation(doc, api, ["b"]);
    expect(doc.marks.map((m) => m.text)).toEqual(["[1]", "[2]"]);
    expect(doc.data!.items.b.title).toBe("Beta");
    // What a refresh reports cited, for the pane's notices.
    expect((await syncDocument(doc, api)).cited.sort()).toEqual(["a", "b"]);
  });

  it("puts the caret back only once the renumbering has rewritten the citations", async () => {
    const doc = await newDoc("ieee");
    const r = await insertCitation(doc, fakeApi(), ["a"]);
    expect(doc.calls.slice(-2)).toEqual(["setCitationTexts", "restoreCaret"]);
    expect(r.caretInside).toBeUndefined();
  });

  it("reports a caret the host could not get out of the new citation", async () => {
    const doc = await newDoc("ieee");
    doc.caretStuck = true;
    expect((await insertCitation(doc, fakeApi(), ["a"])).caretInside).toBe(true);
  });

  it("stores only what citations render: no abstract or note in the file", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), ["a"]);
    expect(doc.data!.items.a.title).toBe("Alpha");
    expect(doc.data!.items.a.abstract).toBeUndefined();
    expect(doc.data!.items.a.note).toBeUndefined();
  });

  it("writes page numbers, wording and narrative form", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), { docIds: ["a"], refs: { a: { locator: "4", prefix: "see" } } });
    expect(doc.marks[0].text).toBe("(see Ant, 2001, p. 4)");
    doc.cursor = 1;
    await insertCitation(doc, fakeApi(), { docIds: ["b"], mode: "narrative" });
    expect(doc.marks[1].text).toBe("Bee (2002)");
  });

  it("puts a note style's citation in a footnote where the host has them", async () => {
    const doc = await newDoc("chicago-notes");
    doc.supportsNotes = true;
    await insertCitation(doc, fakeApi(), ["a"]);
    expect(doc.marks[0].note).toBe(true);
    expect(doc.marks[0].text).toContain("Alpha");
  });
});

describe("a journal's style, served by the app", () => {
  const rows = [["chicago-notes-bibliography", "Chicago notes", "", "o", ""], ["history-review", "History Review", "Hist. Rev.", "o", "chicago-notes-bibliography"]];

  async function serving(ok: boolean, run: () => Promise<void>) {
    resetStyleIndex();
    const real = globalThis.fetch;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      if (!ok) throw new TypeError("Failed to fetch");
      const url = String(input);
      if (url.endsWith("/index.json")) return new Response(JSON.stringify(rows));
      if (url.endsWith("/styles/chicago-notes-bibliography.txt")) return new Response(chicagoNotes);
      return new Response("not found", { status: 404 });
    }) as typeof fetch;
    try {
      await run();
    } finally {
      globalThis.fetch = real;
      resetStyleIndex();
    }
  }

  it("puts citations in footnotes when the journal's style is a footnote style", async () => {
    await serving(true, async () => {
      const doc = await newDoc("csl:history-review");
      doc.supportsNotes = true;
      await insertCitation(doc, fakeApi(), ["a"]);
      expect(doc.marks[0].note).toBe(true);
      expect(doc.marks[0].text).toContain("Alpha");
    });
  });

  it("fails with a message, leaving the document's style alone, when the style cannot load", async () => {
    await serving(false, async () => {
      const doc = await newDoc("csl:history-review");
      await expect(syncDocument(doc, fakeApi())).rejects.toThrow(/Check your connection/);
      expect(doc.data!.style).toBe("csl:history-review");
    });
  });
});

describe("linking citations to the bibliography", () => {
  async function linkedDoc() {
    const doc = await newDoc("ieee");
    doc.supportsLinks = true;
    const api = fakeApi();
    await insertCitation(doc, api, ["a"]);
    doc.cursor = 1;
    await insertCitation(doc, api, ["b", "a"]);
    return { doc, api };
  }

  it("links each citation to its first paper's entry once turned on", async () => {
    const { doc, api } = await linkedDoc();
    await syncDocument(doc, api, { createBibliography: true });
    expect(doc.marks.map((m) => m.link)).toEqual([undefined, undefined]);

    await syncDocument(doc, api, { linkCitations: true });
    expect(doc.marks.map((m) => m.link)).toEqual(["a", "b"]);
    expect(doc.data!.linkCitations).toBe(true);
    // The bibliography is rewritten with its entries marked, unchanged or not.
    expect(doc.bibOpts).toMatchObject({ links: true, force: true });

    // Later syncs keep the links without rewriting the bibliography.
    await syncDocument(doc, api);
    expect(doc.marks.map((m) => m.link)).toEqual(["a", "b"]);
    expect(doc.bibOpts).toMatchObject({ links: true, force: false });

    await syncDocument(doc, api, { linkCitations: false });
    expect(doc.marks.map((m) => m.link)).toEqual([undefined, undefined]);
    expect(doc.bibOpts).toMatchObject({ links: false, force: true });
  });

  it("links nothing while there is no bibliography to link to", async () => {
    const { doc, api } = await linkedDoc();
    await syncDocument(doc, api, { linkCitations: true });
    expect(doc.marks.map((m) => m.link)).toEqual([undefined, undefined]);
    await syncDocument(doc, api, { createBibliography: true });
    expect(doc.marks.map((m) => m.link)).toEqual(["a", "b"]);
  });

  it("links nothing where the editor cannot", async () => {
    const { doc, api } = await linkedDoc();
    doc.supportsLinks = false;
    await syncDocument(doc, api, { createBibliography: true, linkCitations: true });
    expect(doc.marks.map((m) => m.link)).toEqual([undefined, undefined]);
  });
});

describe("syncDocument", () => {
  it("keeps stored details for papers the library can no longer supply", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), ["a"]);

    const result = await syncDocument(doc, fakeApi({}), { fetch: true });
    expect(result.stale).toEqual(["a"]);
    expect(doc.marks[0].text).toBe("(Ant, 2001)");
  });

  it("restyles and writes a bibliography only when asked or already present", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), ["a", "b"]);
    expect(doc.bibliography).toBeNull();

    await syncDocument(doc, null, { style: "ieee", createBibliography: true });
    expect(doc.marks[0].text).toBe("[1], [2]");
    expect(doc.bibliography!.text).toHaveLength(2);
    expect(doc.data!.style).toBe("ieee");
    expect(doc.bibHeading).toBeUndefined();

    await syncDocument(doc, null, { bibHeading: true });
    expect(doc.bibHeading).toBe("References");
  });

  it("drops stored details of papers no longer cited, but keeps the cluster for undo", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), ["a"]);
    const [cluster] = doc.marks;
    doc.marks = [];

    await syncDocument(doc, null);
    expect(doc.data!.items).toEqual({});
    expect(doc.data!.clusters[cluster.id]).toEqual(["a"]);
  });

  it("gives a pasted copy of a citation its own id, citing the same papers", async () => {
    const doc = await newDoc("ieee");
    await insertCitation(doc, fakeApi(), { docIds: ["a"], refs: { a: { locator: "3" } } });
    doc.marks.push({ ...doc.marks[0] }); // copy and paste

    await syncDocument(doc, null);
    const [first, copy] = doc.marks;
    expect(copy.id).not.toBe(first.id);
    expect(doc.data!.clusters[copy.id]).toEqual(["a"]);
    expect(doc.data!.options![copy.id]).toEqual(doc.data!.options![first.id]);
    expect(doc.marks.map((m) => m.text)).toEqual(["[1, p. 3]", "[1, p. 3]"]);
  });

  it("keeps a co-author's citation saved while this pane was working", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), ["a"]);

    // A co-author inserts a citation of b; their save lands in the file, and
    // their mark arrives in the document.
    const theirs = structuredClone(doc.data!);
    theirs.clusters.theirs = ["b"];
    theirs.items.b = slimItem(library.b);
    const ourStale = structuredClone(doc.data!);
    doc.data = theirs;
    doc.marks.push({ id: "theirs", text: "(Bee, 2002)" });

    // This pane saves from the copy it read before.
    await doc.saveData(mergeData(await doc.loadData(), ourStale));
    expect(doc.data!.clusters.theirs).toEqual(["b"]);
    expect(doc.data!.items.b.title).toBe("Beta");

    const r = await syncDocument(doc, null);
    expect(r.citations).toBe(2);
    expect(r.unknown).toBe(0);
  });

  it("counts citations whose details have not arrived", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), ["a"]);
    doc.marks.push({ id: "not-saved-yet", text: "(Someone, 2020)" });
    const r = await syncDocument(doc, null);
    expect(r).toMatchObject({ citations: 1, unknown: 1 });
    expect(doc.marks[1].text).toBe("(Someone, 2020)");
  });

  it("moves citations into footnotes for a note style and back out for another", async () => {
    const doc = await newDoc();
    doc.supportsNotes = true;
    await insertCitation(doc, fakeApi(), ["a"]);
    expect(doc.marks[0].note).toBeFalsy();

    await syncDocument(doc, null, { style: "chicago-notes" });
    expect(doc.marks[0].note).toBe(true);
    expect(doc.marks[0].html).toBeTruthy();

    await syncDocument(doc, null, { style: "apa" });
    expect(doc.marks[0].note).toBe(false);
    expect(doc.marks[0].text).toBe("(Ant, 2001)");
  });

  it("leaves a citation the writer put in a footnote there under an author-date style", async () => {
    const doc = await newDoc();
    doc.supportsNotes = true;
    await insertCitation(doc, fakeApi(), ["a"]);
    doc.marks[0].note = true; // inserted with the cursor in one of their footnotes
    await syncDocument(doc, null);
    expect(doc.marks[0].note).toBe(true);
    expect(doc.marks[0].text).toBe("(Ant, 2001)");
  });

  it("renders in the document's language and names the heading in it", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), { docIds: ["a"], refs: { a: { locator: "2" } } });
    await syncDocument(doc, null, { locale: "de-DE", bibHeading: true, createBibliography: true });
    expect(doc.marks[0].text).toBe("(Ant, 2001, S. 2)");
    expect(doc.bibHeading).toBe("Literatur");
  });

  it("falls back to APA for a style this version does not know", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), ["a"]);
    doc.data!.style = "from-the-future" as StoredData["style"];
    await syncDocument(doc, null);
    expect(doc.marks[0].text).toBe("(Ant, 2001)");
  });
});

describe("editing a citation", () => {
  it("previews an edited citation as the document will number it", async () => {
    const doc = await newDoc("ieee");
    const api = fakeApi();
    await insertCitation(doc, api, ["b"]);
    doc.cursor = 1;
    await insertCitation(doc, api, ["a"]);
    expect(doc.marks.map((m) => m.text)).toEqual(["[1]", "[2]"]);
    const second = doc.marks[1].id;

    const items = { a: { ...library.a, id: "a" }, b: { ...library.b, id: "b" } };
    const input = { docIds: ["a", "b"], refs: { a: { locator: "12-15", prefix: "see " } } };
    const preview = await previewCitation(await previewContext(doc), second, input, items, "ieee", "en-US");
    await updateCitation(doc, api, second, input);
    expect(preview).toBe(doc.marks[1].text);
    expect(preview).toMatch(/^\[1\], see \[2, pp?\. 12[–-]15\]$/);
  });

  it("reads back and changes what a citation cites and how", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), ["a"]);
    const id = doc.marks[0].id;

    const c = await readCitation(doc, id);
    expect(c).toMatchObject({ docIds: ["a"], mode: "normal" });

    await updateCitation(doc, fakeApi(), id, { docIds: ["a", "b"], mode: "suppress-author", refs: { b: { locator: "9" } } });
    expect(doc.marks[0].text).toBe("(2001; 2002, p. 9)");
    expect(doc.data!.items.b.title).toBe("Beta");

    await expect(updateCitation(doc, fakeApi(), id, { docIds: [] })).rejects.toThrow(/at least one paper/);
  });

  it("clears a citation's locator and form for good", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), { docIds: ["a"], mode: "suppress-author", refs: { a: { locator: "9" } } });
    const id = doc.marks[0].id;
    expect(doc.marks[0].text).toBe("(2001, p. 9)");

    await updateCitation(doc, fakeApi(), id, { docIds: ["a"] });
    expect(doc.data!.options?.[id]).toBeUndefined();
    expect(doc.marks[0].text).toBe("(Ant, 2001)");
  });
});

describe("citedPapers", () => {
  it("lists each cited paper once, with how often and where first", async () => {
    const doc = await newDoc();
    await insertCitation(doc, fakeApi(), ["a"]);
    doc.cursor = 1;
    await insertCitation(doc, fakeApi(), ["a", "b"]);
    const papers = await citedPapers(doc);
    expect(papers.map((p) => [p.id, p.count, p.firstCluster])).toEqual([
      ["a", 2, doc.marks[0].id],
      ["b", 1, doc.marks[1].id],
    ]);
  });
});

describe("unlinkDocument", () => {
  it("turns citations into text and clears the stored data", async () => {
    const doc = await newDoc("ieee");
    await insertCitation(doc, fakeApi(), ["a"]);
    await unlinkDocument(doc);
    expect(doc.unlinked).toBe(true);
    expect(doc.data).toMatchObject({ style: "ieee", clusters: {}, items: {} });
  });

  it("brings citations restored by Undo back to life", async () => {
    localStorage.clear();
    const doc = await newDoc("ieee");
    await insertCitation(doc, fakeApi(), ["a"]);
    const before = structuredClone(doc.marks);
    await unlinkDocument(doc);
    doc.marks = before; // Word's Undo puts the controls back, not the data
    const r = await syncDocument(doc, null);
    expect(r).toMatchObject({ citations: 1, unknown: 0 });
    expect(doc.marks[0].text).toBe("[1]");
    expect(Object.keys(doc.data!.items)).toEqual(["a"]);
    expect((await citedPapers(doc)).map((p) => p.id)).toEqual(["a"]);
  });

  it("forgets the copy after an hour", async () => {
    localStorage.clear();
    const doc = await newDoc("ieee");
    await insertCitation(doc, fakeApi(), ["a"]);
    const before = structuredClone(doc.marks);
    await unlinkDocument(doc);
    const saved = JSON.parse(localStorage.getItem("technorag.unlinked")!);
    localStorage.setItem("technorag.unlinked", JSON.stringify({ ...saved, at: Date.now() - 2 * 60 * 60 * 1000 }));
    doc.marks = before;
    expect(await syncDocument(doc, null)).toMatchObject({ citations: 0, unknown: 1 });
    expect(localStorage.getItem("technorag.unlinked")).toBeNull();
  });
});

describe("mergeData", () => {
  it("keeps this pane's style and deletions, and adds clusters it never saw", () => {
    const latest: StoredData = {
      version: 1,
      style: "apa",
      clusters: { mine: ["a"], gone: ["c"], theirs: ["b"] },
      options: { theirs: { mode: "narrative" } },
      items: { a: library.a, b: library.b, c: { id: "c", type: "book" } },
    };
    const ours: StoredData = { version: 1, style: "ieee", clusters: { mine: ["a"], gone: ["c"] }, items: { a: library.a } };
    const merged = mergeData(latest, ours);
    expect(merged.style).toBe("ieee");
    expect(Object.keys(merged.clusters).sort()).toEqual(["gone", "mine", "theirs"]);
    expect(Object.keys(merged.items).sort()).toEqual(["a", "b"]); // c stays dropped
    expect(merged.options).toEqual({ theirs: { mode: "narrative" } });
  });
});

describe("bibliographyHeading", () => {
  it("follows the style and language", () => {
    expect(bibliographyHeading("apa")).toBe("References");
    expect(bibliographyHeading("mla")).toBe("Works Cited");
    expect(bibliographyHeading("chicago-notes")).toBe("Bibliography");
    expect(bibliographyHeading("ieee", "fr-FR")).toBe("Bibliographie");
  });
});
