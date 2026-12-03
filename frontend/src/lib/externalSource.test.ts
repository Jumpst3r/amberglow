import { describe, expect, it } from "vitest";
import { externalDoi, externalUrl, isExternalDocId } from "./externalSource";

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
});
