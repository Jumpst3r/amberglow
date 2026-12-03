import { describe, expect, it } from "vitest";
import { isPaperHostUrl, paperShareUrl, parsePaperLink } from "./paperLink";

describe("parsePaperLink", () => {
  it("turns an arXiv abstract page into its PDF", () => {
    expect(parsePaperLink("https://arxiv.org/abs/1706.03762")).toEqual({ kind: "url", url: "https://arxiv.org/pdf/1706.03762" });
    expect(parsePaperLink("https://arxiv.org/pdf/1706.03762v7.pdf")).toEqual({ kind: "url", url: "https://arxiv.org/pdf/1706.03762v7" });
  });

  it("finds a link inside shared text and drops trailing punctuation", () => {
    expect(parsePaperLink("Check this out: https://www.biorxiv.org/content/10.1101/2024.01.01.123.full.pdf.")).toEqual({
      kind: "url",
      url: "https://www.biorxiv.org/content/10.1101/2024.01.01.123.full.pdf",
    });
  });

  it("reads DOIs, bare or as doi.org links", () => {
    expect(parsePaperLink("10.18653/v1/N19-1423")).toEqual({ kind: "doi", doi: "10.18653/v1/N19-1423" });
    expect(parsePaperLink("https://doi.org/10.1145/3397271.3401075")).toEqual({ kind: "doi", doi: "10.1145/3397271.3401075" });
    expect(parsePaperLink("doi: 10.1000/xyz123)")).toEqual({ kind: "doi", doi: "10.1000/xyz123" });
  });

  it("accepts a bare arXiv id", () => {
    expect(parsePaperLink("arXiv:2401.01234v2")).toEqual({ kind: "url", url: "https://arxiv.org/pdf/2401.01234v2" });
  });

  it("returns null for text with no reference", () => {
    expect(parsePaperLink("")).toBeNull();
    expect(parsePaperLink("attention is all you need")).toBeNull();
  });
});

describe("paperShareUrl", () => {
  const origin = "https://app.example";
  it("prefers the DOI", () => {
    expect(paperShareUrl({ id: "d1", doi: "10.48550/arXiv.2610.03089" }, origin)).toBe("https://doi.org/10.48550/arXiv.2610.03089");
  });
  it("normalises a doi.org URL or doi: prefix", () => {
    expect(paperShareUrl({ id: "d1", doi: "https://doi.org/10.1145/1.2" }, origin)).toBe("https://doi.org/10.1145/1.2");
    expect(paperShareUrl({ id: "d1", doi: "doi:10.1145/1.2" }, origin)).toBe("https://doi.org/10.1145/1.2");
  });
  it("falls back to the app link", () => {
    expect(paperShareUrl({ id: "d1", doi: "" }, origin)).toBe("https://app.example/library/doc/d1");
  });
});

describe("isPaperHostUrl", () => {
  it("knows the hosts papers are imported from", () => {
    expect(isPaperHostUrl("https://arxiv.org/pdf/1706.03762")).toBe(true);
    expect(isPaperHostUrl("https://export.arxiv.org/abs/1706.03762")).toBe(true);
    expect(isPaperHostUrl("https://www.biorxiv.org/content/x.full.pdf")).toBe(true);
    expect(isPaperHostUrl("https://www.medrxiv.org/content/x")).toBe(true);
  });
  it("treats any other address as a web page", () => {
    expect(isPaperHostUrl("https://gnss-sdr.org/")).toBe(false);
    expect(isPaperHostUrl("https://notarxiv.org/x")).toBe(false);
    expect(isPaperHostUrl("not a url")).toBe(false);
  });
});

describe("publisher pages that carry a DOI", () => {
  it("reads the DOI off the address instead of keeping a web page", () => {
    expect(parsePaperLink("https://dl.acm.org/doi/10.1145/3292500.3330701")).toEqual({ kind: "doi", doi: "10.1145/3292500.3330701" });
    expect(parsePaperLink("https://link.springer.com/article/10.1007/s11263-015-0816-y")).toEqual({ kind: "doi", doi: "10.1007/s11263-015-0816-y" });
  });
  it("leaves paper hosts and plain pages alone", () => {
    expect(parsePaperLink("https://www.biorxiv.org/content/10.1101/2020.01.01.123456v1")?.kind).toBe("url");
    expect(parsePaperLink("https://example.org/blog/post")).toEqual({ kind: "url", url: "https://example.org/blog/post" });
  });
});
