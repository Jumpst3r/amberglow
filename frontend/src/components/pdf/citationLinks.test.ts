import { describe, expect, it } from "vitest";
import type { Citation } from "../../types/library";
import type { TextContent } from "./types";
import type { PdfDocument } from "./types";
import {
  citationForReferenceText,
  citationNumberFromText,
  classifyDestinationName,
  classifySourceText,
  extractReferenceDoi,
  resolveInternalLink,
} from "./citationLinks";

const citation = (id: number, title: string, doi: string): Citation => ({
  id,
  document_id: "paper",
  raw_reference: title,
  parsed_title: title,
  parsed_authors: "Author",
  parsed_year: "2025",
  matched_doc_id: null,
  dblp_rec: "",
  reference_doi: doi,
});

const content = (lines: Array<{ text: string; x?: number; y: number }>): TextContent => ({
  items: lines.map(({ text, x = 72, y }) => ({ str: text, transform: [1, 0, 0, 1, x, y], width: text.length * 4, hasEOL: true })),
});

const fakePdf = (pages: Record<number, TextContent>) => ({
  getPage: async (n: number) => ({ getTextContent: async () => pages[n] ?? { items: [] } }),
}) as unknown as PdfDocument;

/** The bibliography entry a citation link (named so it is never taken for navigation) reads at `dest`. */
async function referenceTextAtDestination(page: TextContent, dest: unknown, citationNumber: number | null): Promise<string> {
  const target = await resolveInternalLink(fakePdf({ 1: page }), { pageNumber: 1, dest, destName: "cite.ref", citationNumber });
  return target.kind === "reference" ? target.rawReference : "";
}

describe("PDF citation-link resolution", () => {
  it("extracts a numbered bibliography entry instead of the whole destination page", async () => {
    const page = content([
      { text: "References", y: 720 },
      { text: "[1] Ada Lovelace. Analytical Engines in Practice. 2024.", y: 690 },
      { text: "Journal of Useful Machines. doi:10.1234/ENGINE.1", y: 672 },
      { text: "[2] Grace Hopper. Compilers and Their Design. 2025.", y: 640 },
    ]);
    expect(await referenceTextAtDestination(page, [0, { name: "FitH" }, 720], 1)).toBe(
      "Ada Lovelace. Analytical Engines in Practice. 2024. Journal of Useful Machines. doi:10.1234/ENGINE.1",
    );
  });

  it("uses the actual destination for an author-year citation", async () => {
    const page = content([
      { text: "Lovelace, A. Analytical Engines in Practice. 2024.", y: 690 },
      { text: "Hopper, G. Compilers and Their Design. 2025.", y: 640 },
    ]);
    expect(await referenceTextAtDestination(page, [0, { name: "XYZ" }, 72, 642, null], null)).toContain("Compilers and Their Design");
  });

  it("matches by bibliography text rather than citation row position", () => {
    const citations = [
      citation(1, "Compilers and Their Design", "10.2/compiler"),
      citation(2, "Analytical Engines in Practice", "10.1/engine"),
    ];
    expect(citationForReferenceText("[1] Ada Lovelace. Analytical Engines in Practice. 2024.", citations)?.id).toBe(2);
  });

  it("prefers an exact DOI and normalizes trailing punctuation", () => {
    const citations = [citation(1, "An unrelated indexed title", "10.1234/engine.1")];
    expect(extractReferenceDoi("Available at https://doi.org/10.1234/ENGINE.1.")).toBe("10.1234/engine.1");
    expect(citationForReferenceText("Available at https://doi.org/10.1234/ENGINE.1.", citations)?.id).toBe(1);
  });

  it("prefers the destination over a stray numbered line elsewhere on the page", async () => {
    const page = content([
      { text: "3. We release the code.", y: 760 },
      { text: "References", y: 720 },
      { text: "[3] Ada Lovelace. Analytical Engines in Practice. 2024.", y: 690 },
    ]);
    expect(await referenceTextAtDestination(page, [0, { name: "XYZ" }, 72, 700, null], 3)).toContain("Analytical Engines");
  });

  it("does not take the previous entry's last line for a destination just above an entry", async () => {
    const page = content([
      { text: "Lovelace, A. Analytical Engines in Practice.", y: 700 },
      { text: "Journal of Useful Machines, 2024.", x: 80, y: 690 },
      { text: "Hopper, G. Compilers and Their Design. 2025.", y: 676 },
      { text: "Proceedings of Compilers, 2025.", x: 80, y: 666 },
      { text: "Knuth, D. The Art of Programming. 1968.", y: 652 },
    ]);
    // hyperref puts the target a little above the first line of the entry.
    const text = await referenceTextAtDestination(page, [0, { name: "XYZ" }, 72, 686, null], null);
    expect(text).toBe("Hopper, G. Compilers and Their Design. 2025. Proceedings of Compilers, 2025.");
  });

  it("stays in the destination's column of a two-column bibliography", async () => {
    const page = content([
      { text: "[1] Left column entry about engines, 2020.", x: 72, y: 690 },
      { text: "[9] Right column entry about compilers, 2021.", x: 320, y: 690 },
    ]);
    expect(await referenceTextAtDestination(page, [0, { name: "XYZ" }, 320, 700, null], null)).toContain("compilers");
  });

  it("reads the linked number, not a neighbour's", () => {
    expect(citationNumberFromText("4]")).toBe(4);
    expect(citationNumberFromText("[12")).toBe(12);
    expect(citationNumberFromText("Smith et al. 2020")).toBeNull();
  });

  it("classifies links by their named destination and visible text", () => {
    expect(classifyDestinationName("cite.vaswani2017attention")).toBe("reference");
    expect(classifyDestinationName("bib12")).toBe("reference");
    expect(classifyDestinationName("figure.caption.3")).toBe("navigation");
    expect(classifyDestinationName("section.2")).toBe("navigation");
    expect(classifyDestinationName("equation.2.3")).toBe("navigation");
    expect(classifyDestinationName("Hfootnote.4")).toBe("navigation");
    expect(classifySourceText("Figure 3")).toBe("navigation");
    expect(classifySourceText("Sec. 4.2")).toBe("navigation");
    expect(classifySourceText("12")).toBe("reference");
    expect(classifySourceText("Vaswani et al., 2017")).toBe("reference");
  });
});

describe("resolveInternalLink", () => {
  const bibliography = content([
    { text: "References", y: 740 },
    { text: "[1] Ada Lovelace. Analytical Engines in Practice. 2024.", y: 700 },
    { text: "[2] Grace Hopper. Compilers and Their Design. 2025.", y: 680 },
  ]);
  const body = content([
    { text: "Figure 2: Accuracy of the model over 2024 epochs.", y: 500 },
    { text: "3 Method", y: 420 },
    { text: "We train the model as in prior work.", y: 400 },
  ]);

  it("opens a citation", async () => {
    const pdf = fakePdf({ 2: body, 9: bibliography });
    const target = await resolveInternalLink(pdf, { pageNumber: 9, dest: [0, { name: "XYZ" }, 72, 702, null], sourcePageNumber: 2, sourceText: "2", citationNumber: 2 });
    expect(target).toEqual({ kind: "reference", rawReference: "Grace Hopper. Compilers and Their Design. 2025." });
  });

  it("follows a link to a figure even when its caption mentions a year", async () => {
    const pdf = fakePdf({ 2: body, 3: body, 9: bibliography });
    const target = await resolveInternalLink(pdf, { pageNumber: 3, dest: [0, { name: "XYZ" }, 72, 505, null], sourcePageNumber: 2, sourceText: "2", citationNumber: 2 });
    expect(target).toEqual({ kind: "navigate" });
  });

  it("follows a link to a section", async () => {
    const pdf = fakePdf({ 1: body, 3: body });
    const target = await resolveInternalLink(pdf, { pageNumber: 3, dest: [0, { name: "XYZ" }, 72, 425, null], sourcePageNumber: 1, sourceText: "3", citationNumber: 3 });
    expect(target).toEqual({ kind: "navigate" });
  });

  it("trusts a named destination over everything else", async () => {
    const pdf = fakePdf({ 9: bibliography });
    expect(await resolveInternalLink(pdf, { pageNumber: 9, dest: [0, { name: "XYZ" }, 72, 702, null], destName: "figure.3", sourceText: "2" })).toEqual({ kind: "navigate" });
  });
});

