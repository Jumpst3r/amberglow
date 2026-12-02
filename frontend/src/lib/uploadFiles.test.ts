import { describe, expect, it } from "vitest";
import { classifyLibraryDrop, formatFileSize, isPdf, isZoteroExport } from "./uploadFiles";

describe("isPdf", () => {
  it("accepts by extension, any case", () => {
    expect(isPdf({ name: "Paper.PDF", type: "" })).toBe(true);
  });
  it("accepts by MIME type when the extension is missing", () => {
    expect(isPdf({ name: "download", type: "application/pdf" })).toBe(true);
  });
  it("rejects other files", () => {
    expect(isPdf({ name: "notes.txt", type: "text/plain" })).toBe(false);
  });
});

describe("isZoteroExport", () => {
  it("accepts .rdf and .zip", () => {
    expect(isZoteroExport({ name: "My Library.rdf" })).toBe(true);
    expect(isZoteroExport({ name: "export.ZIP" })).toBe(true);
  });
  it("rejects anything else", () => {
    expect(isZoteroExport({ name: "library.bib" })).toBe(false);
  });
});

describe("formatFileSize", () => {
  it("formats each magnitude", () => {
    expect(formatFileSize(820)).toBe("820 B");
    expect(formatFileSize(200_000)).toBe("195 KB");
    expect(formatFileSize(2.4 * 1024 * 1024)).toBe("2.4 MB");
    expect(formatFileSize(38 * 1024 * 1024)).toBe("38 MB");
  });
});

describe("classifyLibraryDrop", () => {
  it("sends a reference file to the reference importer, with a zip as its PDFs", () => {
    const r = classifyLibraryDrop([{ name: "pdfs.zip" }, { name: "refs.bib" }]);
    expect(r).toEqual({ kind: "refs", file: { name: "refs.bib" }, pdfs: { name: "pdfs.zip" } });
    expect(classifyLibraryDrop([{ name: "Export.json" }]).kind).toBe("refs");
    expect(classifyLibraryDrop([{ name: "x.RIS" }]).kind).toBe("refs");
  });
  it("sends an .rdf or a zip alone to the Zotero importer", () => {
    expect(classifyLibraryDrop([{ name: "My Library.rdf" }])).toEqual({ kind: "zotero", file: { name: "My Library.rdf" } });
    expect(classifyLibraryDrop([{ name: "export.zip" }]).kind).toBe("zotero");
  });
  it("rejects anything else", () => {
    expect(classifyLibraryDrop([{ name: "paper.pdf" }]).kind).toBe("none");
  });
});
