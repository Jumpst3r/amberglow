import { describe, expect, it } from "vitest";
import { externalDoi, externalLinkLabel, externalUrl, isExternalDocId } from "./externalSource";

describe("external sources", () => {
  it("recognises an external paper's id", () => {
    expect(isExternalDocId("external:10.1/x")).toBe(true);
    expect(isExternalDocId("3f2a6c1e-0000-4000-8000-000000000000")).toBe(false);
    expect(isExternalDocId(undefined)).toBe(false);
    expect(externalDoi("external:10.1/x")).toBe("10.1/x");
    expect(externalDoi("abc")).toBe("");
  });
  it("links to the stored page, else the DOI", () => {
    expect(externalUrl({ doc_id: "external:10.1/x", url: "https://example.org/oa.pdf" })).toBe("https://example.org/oa.pdf");
    expect(externalUrl({ doc_id: "external:10.1/x" })).toBe("https://doi.org/10.1/x");
    // Only a web link is followed.
    expect(externalUrl({ doc_id: "external:10.1/x", url: "javascript:alert(1)" })).toBe("https://doi.org/10.1/x");
  });
  it("names the site its link goes to", () => {
    expect(externalLinkLabel("https://arxiv.org/abs/1706.03762")).toBe("View on arXiv");
    expect(externalLinkLabel("https://www.example.org/paper.pdf")).toBe("View on example.org");
    expect(externalLinkLabel("https://export.arxiv.org/abs/1")).toBe("View on arXiv");
    expect(externalLinkLabel("https://doi.org/10.1/x")).toBe("View on the publisher's site");
    expect(externalLinkLabel("not a url")).toBe("View the paper's page");
  });
});
