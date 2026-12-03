import { describe, expect, it } from "vitest";
import { bibFeedUrl } from "./bibFeeds";

describe("bibFeedUrl", () => {
  it("builds an absolute link against the app origin", () => {
    expect(bibFeedUrl({ path: "/api/bib/abc.bib" }, "https://papers.example.org")).toBe(
      "https://papers.example.org/api/bib/abc.bib",
    );
  });

  it("ignores a trailing path on the origin", () => {
    expect(bibFeedUrl({ path: "/api/bib/abc.bib" }, "https://papers.example.org/library")).toBe(
      "https://papers.example.org/api/bib/abc.bib",
    );
  });
});
