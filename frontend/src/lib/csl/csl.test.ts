// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { type CslItem, DOCUMENT_STYLES, STYLES, renderBibliography, renderBibliographyText, renderCitedDocument } from "./index";

// Items shaped the way the backend's bibgen.CSLItem writes them.
const preprint: CslItem = {
  id: "hu2021lora",
  type: "article",
  "citation-key": "hu2021lora",
  title: "LoRA: Low-rank adaptation of large language models",
  author: [
    { family: "Hu", given: "Edward J." },
    { family: "Shen", given: "Yelong" },
  ],
  number: "2106.09685",
  genre: "Preprint",
  publisher: "arXiv",
  DOI: "10.48550/arXiv.2106.09685",
  issued: { "date-parts": [[2021]] },
};

const paper: CslItem = {
  id: "dvorak2020",
  type: "paper-conference",
  title: "R&D for <GPU> kernels",
  author: [
    { literal: "World Health Organization" },
    { family: "Beethoven", given: "Ludwig", "non-dropping-particle": "van" },
    { family: "King", given: "Martin Luther", suffix: "Jr." },
  ],
  "container-title": "Proceedings of ICML",
  page: "12-20",
  issued: { "date-parts": [[2020, 3]] },
};

const editedBook: CslItem = {
  id: "doe2019",
  type: "book",
  title: "Handbook of things",
  editor: [{ family: "Doe", given: "Jane" }],
  publisher: "MIT Press",
  issued: { "date-parts": [[2019]] },
};

describe("renderBibliography", () => {
  it("renders APA with italics, names and in-text citation", async () => {
    const out = await renderBibliography([paper], "apa");
    expect(out.text).toEqual([
      "World Health Organization, van Beethoven, L., & King, M. L., Jr. (2020). R&D for <GPU> kernels. Proceedings of ICML, 12–20.",
    ]);
    expect(out.html[0]).toContain("<i>Proceedings of ICML</i>");
    expect(out.inText).toBe("(World Health Organization et al., 2020)");
    expect(out.hangingIndent).toBe(true);
  });

  it("escapes field text instead of letting it into the page", async () => {
    const out = await renderBibliography([paper], "apa");
    expect(out.html[0]).not.toContain("<GPU>");
    expect(out.html[0]).toContain("&lt;GPU&gt;");
  });

  it("renders a numbered style with its label", async () => {
    const out = await renderBibliography([preprint], "ieee");
    expect(out.text[0]).toMatch(/^\[1\]\s*E\. J\. Hu and Y\. Shen, “LoRA/);
    expect(out.text[0]).toContain("arXiv: 2106.09685");
    expect(out.inText).toBe("[1]");
  });

  it("credits editors as editors", async () => {
    const out = await renderBibliography([editedBook], "apa");
    expect(out.text[0]).toBe("Doe, J. (Ed.). (2019). Handbook of things. MIT Press.");
  });

  // One test per style, here and below: compiling them all in one came close
  // to the time limit.
  it.each(STYLES)("renders bundled style $id", async (style) => {
    const out = await renderBibliography([paper, preprint, editedBook], style.id);
    expect(out.text, style.id).toHaveLength(3);
    expect(out.inText, style.id).not.toBe("");
  });

  it("disambiguates same-author, same-year works", async () => {
    const a = { ...editedBook, id: "a", title: "Alpha" };
    const b = { ...editedBook, id: "b", title: "Beta" };
    const out = await renderBibliography([a, b], "apa");
    expect(out.text.join("\n")).toContain("(2019a)");
    expect(out.text.join("\n")).toContain("(2019b)");
  });
});

// The export path. jsdom has no Worker, so this runs the page fallback, which
// shares renderText with the worker.
describe("renderBibliographyText", () => {
  it("renders a sorted plain-text reference list", async () => {
    const entries = await renderBibliographyText([preprint, editedBook, paper], "apa");
    expect(entries).toHaveLength(3);
    expect(entries[0]).toMatch(/^Doe, J\. \(Ed\.\)/);
    expect(entries[1]).toMatch(/^Hu, E\. J\./);
    expect(entries.join("\n")).not.toMatch(/<\/?[a-z]/);
  });

  it("numbers entries in citation order for a numbered style", async () => {
    const entries = await renderBibliographyText([preprint, editedBook], "ieee");
    expect(entries[0]).toMatch(/^\[1\]\s*E\. J\. Hu/);
    expect(entries[1]).toMatch(/^\[2\]\s*J\. Doe, Ed\./);
  });
});

describe("renderCitedDocument", () => {
  it("numbers a numeric style by first citation in reading order", async () => {
    const out = await renderCitedDocument(
      [preprint, paper, editedBook],
      [
        { id: "c1", items: [{ id: "doe2019" }] },
        { id: "c2", items: [{ id: "hu2021lora" }, { id: "doe2019" }] },
        { id: "c3", items: [{ id: "dvorak2020" }] },
      ],
      "ieee",
    );
    expect(out.citations).toEqual({ c1: "[1]", c2: "[1], [2]", c3: "[3]" });
    expect(out.bibliography.text).toHaveLength(3);
    expect(out.bibliography.text[0]).toContain("Handbook of things");
    expect(out.bibliography.text[2]).toContain("R&D for <GPU> kernels");
    // Which paper each entry is, in the same order, for links to it.
    expect(out.bibliography.ids).toEqual(["doe2019", "hu2021lora", "dvorak2020"]);
  });

  it("renders author-date citations and skips items it does not know", async () => {
    const out = await renderCitedDocument(
      [preprint],
      [
        { id: "a", items: [{ id: "hu2021lora" }] },
        { id: "b", items: [{ id: "not-in-the-document" }] },
      ],
      "apa",
    );
    expect(out.citations).toEqual({ a: "(Hu & Shen, 2021)" });
    expect(out.bibliography.text).toHaveLength(1);
  });

  it("renders locators, prefixes, suffixes and suppressed authors", async () => {
    const out = await renderCitedDocument(
      [preprint],
      [
        { id: "a", items: [{ id: "hu2021lora", locator: "12-14", prefix: "see", suffix: "for details" }] },
        { id: "b", items: [{ id: "hu2021lora", locator: "3", label: "chapter" }], mode: "suppress-author" },
      ],
      "apa",
    );
    expect(out.citations.a).toBe("(see Hu & Shen, 2021, pp. 12–14 for details)");
    expect(out.citations.b).toBe("(2021, Chapter 3)");
  });

  it("writes narrative citations, naming the authors before a number in numeric styles", async () => {
    const clusters = [{ id: "n", items: [{ id: "hu2021lora" }], mode: "narrative" as const }];
    expect((await renderCitedDocument([preprint], clusters, "apa")).citations.n).toBe("Hu & Shen (2021)");
    expect((await renderCitedDocument([preprint], clusters, "ieee")).citations.n).toBe("Hu and Shen [1]");
  });

  it("escapes the names it writes before a number in HTML", async () => {
    const crafted: CslItem = { ...preprint, author: [{ family: '<a href="https://evil.example">Hu</a><img src=x>' }] };
    const clusters = [{ id: "n", items: [{ id: "hu2021lora" }], mode: "narrative" as const }];
    const out = await renderCitedDocument([crafted], clusters, "ieee");
    expect(out.citationsHtml.n).not.toMatch(/<a |<img/);
    expect(out.citationsHtml.n).toContain("&#60;a href=");
    expect(out.citations.n).toBe('<a href="https://evil.example">Hu</a><img src=x> [1]');
  });

  it("renders in the document's language", async () => {
    const out = await renderCitedDocument(
      [preprint],
      [{ id: "a", items: [{ id: "hu2021lora", locator: "4" }] }],
      "apa",
      { locale: "de-DE" },
    );
    expect(out.citations.a).toBe("(Hu & Shen, 2021, S. 4)");
  });

  it("shortens a repeated note in a note style", async () => {
    const out = await renderCitedDocument(
      [preprint],
      [
        { id: "a", items: [{ id: "hu2021lora" }], noteIndex: 1 },
        { id: "b", items: [{ id: "hu2021lora" }], noteIndex: 2 },
      ],
      "chicago-notes",
    );
    expect(out.citations.a).toContain("LoRA");
    expect(out.citations.b.length).toBeLessThan(out.citations.a.length);
    expect(out.citationsHtml.a).toMatch(/<i>|“/);
  });
});

const STYLE_FILES = import.meta.glob<string>("./styles/*.csl", { query: "?raw", import: "default", eager: true });

describe("DOCUMENT_STYLES", () => {
  it("includes the popover's styles, and names each file's own citation format", () => {
    for (const s of STYLES) expect(DOCUMENT_STYLES.map((d) => d.id)).toContain(s.id);
    for (const s of DOCUMENT_STYLES) {
      const xml = STYLE_FILES[`./styles/${s.id}.csl`];
      expect(xml, s.id).toBeDefined();
      expect(xml, s.id).not.toMatch(/independent-parent/);
      const format = xml.match(/citation-format="([a-z-]+)"/)?.[1];
      // MLA's "author" format cites like an author-date style.
      expect(format === "author" ? "author-date" : format, s.id).toBe(s.kind);
    }
  });

  it.each(DOCUMENT_STYLES)("renders document style $id", async (style) => {
    const out = await renderCitedDocument(
      [paper, preprint, editedBook],
      [{ id: "c", items: [{ id: "dvorak2020" }, { id: "hu2021lora" }] }, { id: "d", items: [{ id: "doe2019" }] }],
      style.id,
    );
    expect(out.citations.c, style.id).toBeTruthy();
    expect(out.bibliography.text.length, style.id).toBeGreaterThan(0);
  });
});

describe("served styles", () => {
  // index.json's rows: [name, title, short title, kind, parent].
  const rows: [string, string, string, string, string][] = [
    ["apa", "American Psychological Association 7th edition", "APA", "a", ""],
    ["chicago-notes-bibliography", "Chicago Manual of Style 18th edition (notes and bibliography)", "", "o", ""],
    ["society-house", "Society for Neuroscience", "", "a", ""],
    ["journal-of-neuroscience", "Journal of Neuroscience", "J. Neurosci.", "a", "society-house"],
    ["neuron", "Neuron", "", "n", "society-house"],
    ["../etc/passwd", "Bad", "", "a", ""],
  ];

  async function withServer<T>(files: Record<string, string>, run: () => Promise<T>): Promise<{ result: T; urls: string[] }> {
    const { resetStyleIndex } = await import("./index");
    resetStyleIndex();
    const urls: string[] = [];
    const real = globalThis.fetch;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      urls.push(url);
      if (url.endsWith("/index.json")) return new Response(JSON.stringify(rows));
      const name = /\/styles\/([a-z0-9-]+)\.txt$/.exec(url)?.[1];
      // As a static host with an SPA fallback does: a missing file is the app's page, 200.
      return new Response(name && files[name] ? files[name] : "<!doctype html><html></html>", { status: 200 });
    }) as typeof fetch;
    try {
      return { result: await run(), urls };
    } finally {
      globalThis.fetch = real;
      resetStyleIndex();
    }
  }

  it("accepts bundled ids and well-formed served ids only", async () => {
    const { isDocumentStyle } = await import("./index");
    expect(isDocumentStyle("apa")).toBe(true);
    expect(isDocumentStyle("csl:journal-of-neuroscience")).toBe(true);
    for (const bad of ["csl:", "csl:../x", "csl:A_B", "nope", 3, null]) expect(isDocumentStyle(bad), String(bad)).toBe(false);
  });

  it("lists a bundled style once, under its own id, and drops malformed names", async () => {
    const { buildStyleIndex } = await import("./index");
    const index = buildStyleIndex(rows);
    expect(index.list.map((s) => s.id)).toEqual(["apa", "chicago-notes", "csl:society-house", "csl:journal-of-neuroscience", "csl:neuron"]);
    expect(index.byId.get("chicago-notes")).toMatchObject({ label: "Chicago (notes and bibliography)", kind: "note", bundled: true });
    expect(index.byId.get("csl:journal-of-neuroscience")).toMatchObject({ short: "J. Neurosci.", parent: "society-house", bundled: false });
  });

  it("finds a journal by the start of each word of its title or abbreviation", async () => {
    const { buildStyleIndex, searchStyles } = await import("./index");
    const index = buildStyleIndex(rows);
    const ids = (q: string) => searchStyles(index, q).map((s) => s.id);
    expect(ids("j neurosci")).toEqual(["csl:journal-of-neuroscience"]);
    expect(ids("neuro")).toEqual(["csl:neuron", "csl:journal-of-neuroscience", "csl:society-house"]);
    expect(ids("neuron")[0]).toBe("csl:neuron");
    expect(ids("apa")).toEqual(["apa"]);
    expect(ids("  ")).toEqual([]);
  });

  it("renders a journal's style from its publisher's file, fetched from the app", async () => {
    const { renderCitedDocument, styleKind } = await import("./index");
    const { result, urls } = await withServer({ "society-house": STYLE_FILES["./styles/apa.csl"] }, () =>
      renderCitedDocument([preprint], [{ id: "a", items: [{ id: "hu2021lora" }] }], "csl:journal-of-neuroscience"),
    );
    expect(result.citations.a).toBe("(Hu & Shen, 2021)");
    expect(urls.some((u) => u.endsWith("/styles/society-house.txt"))).toBe(true);
    expect(styleKind("csl:journal-of-neuroscience")).toBe("author-date");
  });

  it("refuses what is not a style, such as the app's page for a missing file", async () => {
    const { renderCitedDocument } = await import("./index");
    await expect(
      withServer({}, () => renderCitedDocument([preprint], [{ id: "a", items: [{ id: "hu2021lora" }] }], "csl:neuron")),
    ).rejects.toThrow(/Couldn't load the style “Neuron”/);
  });

  it("says when a style is not in the list", async () => {
    const { loadStyleMeta } = await import("./index");
    await expect(withServer({}, () => loadStyleMeta("csl:gone-journal"))).rejects.toThrow(/no longer available/);
  });
});

describe("web pages", () => {
  const page: CslItem = {
    id: "fenton2015",
    type: "webpage",
    title: "Baltimore Police used secret technology",
    author: [{ family: "Fenton", given: "Justin" }],
    "container-title": "baltimoresun.com",
    URL: "https://www.baltimoresun.com/story.html",
    issued: { "date-parts": [[2015, 4, 8]] },
    accessed: { "date-parts": [[2022, 2, 7]] },
  };

  it("prints the access date and address, IEEE's way", async () => {
    const out = await renderBibliography([page], "ieee");
    expect(out.text[0]).toBe(
      "[1] J. Fenton, “Baltimore Police used secret technology,” baltimoresun.com. Accessed: Feb. 07, 2022. [Online]. Available: https://www.baltimoresun.com/story.html",
    );
  });

  it("keeps a domain-named site as written in title-casing styles", async () => {
    const apa = await renderBibliography([page], "apa");
    expect(apa.text[0]).toBe("Fenton, J. (2015, April 8). Baltimore Police used secret technology. baltimoresun.com. https://www.baltimoresun.com/story.html");
    const mla = await renderBibliography([page], "mla");
    expect(mla.text[0]).toContain("baltimoresun.com, 8 Apr. 2015");
  });

  it("dates an undated page n.d. and says when it was retrieved", async () => {
    const undated: CslItem = { id: "u", type: "webpage", title: "Galileo OSNMA", URL: "https://example.eu/osnma", accessed: { "date-parts": [[2021, 12, 7]] } };
    const apa = await renderBibliography([undated], "apa");
    expect(apa.text[0]).toBe("Galileo OSNMA. (n.d.). Retrieved December 7, 2021, from https://example.eu/osnma");
  });
});

describe("works that are not papers", () => {
  const standard: CslItem = {
    id: "rfc9110",
    type: "standard",
    title: "HTTP Semantics",
    author: [{ literal: "Internet Engineering Task Force" }],
    publisher: "IETF",
    number: "RFC 9110",
    issued: { "date-parts": [[2022, 6]] },
  };
  const talk: CslItem = {
    id: "lee2023",
    type: "speech",
    title: "Fast Things",
    author: [{ family: "Lee", given: "Ann" }],
    "event-title": "FOSDEM",
    event: "FOSDEM",
    "event-place": "Brussels",
    issued: { "date-parts": [[2023, 2, 4]] },
  };
  const software: CslItem = {
    id: "gnss",
    type: "software",
    title: "gnss-sdr",
    author: [{ literal: "GNSS-SDR" }],
    version: "0.0.19",
    URL: "https://github.com/gnss-sdr/gnss-sdr",
    issued: { "date-parts": [[2024]] },
  };

  it("prints a standard's number and issuer", async () => {
    const out = await renderBibliography([standard], "apa");
    expect(out.text[0]).toContain("RFC 9110");
    expect(out.text[0]).toContain("IETF");
  });
  it("prints where a talk was given", async () => {
    const out = await renderBibliography([talk], "apa");
    expect(out.text[0]).toContain("FOSDEM");
    expect(out.text[0]).toContain("Brussels");
  });
  it("prints software's version", async () => {
    const out = await renderBibliography([software], "apa");
    expect(out.text[0]).toContain("0.0.19");
  });
});
