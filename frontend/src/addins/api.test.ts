import { afterEach, describe, expect, it } from "vitest";
import { type NoticeUpdate, createApi } from "./api";
import { noticeSummary } from "./ui-helpers";

const realFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = realFetch;
});

function serve(body: unknown) {
  globalThis.fetch = (async () => new Response(JSON.stringify(body), { status: 200 })) as typeof fetch;
}

const retraction = { status: "retraction", notice_doi: "10.1/n", date: "2024-03", source: "publisher" };
const published = { dblp_rec: "conf/icml/X24", venue: "ICML", year: "2024" };

describe("notices from the API", () => {
  it("reports the index's retractions and published versions, and clears papers without", async () => {
    serve({
      entries: [
        { id: "r", description: "Retracted", authors: "", venue: "", pub_year: "", retraction },
        { id: "p", description: "Preprint", authors: "", venue: "", pub_year: "", published_version: published },
        { id: "c", description: "Clean", authors: "", venue: "", pub_year: "" },
      ],
      truncated: false,
    });
    const updates: NoticeUpdate[] = [];
    await createApi("k", "", (u) => updates.push(u)).index();
    expect(updates).toEqual([{ r: { retraction }, p: { published_version: published }, c: null }]);
  });

  it("reports the notices on the CSL of cited papers, keyed by document id", async () => {
    serve({
      items: [
        { doc_id: "r", csl: { id: "key-r", type: "article" }, retraction },
        { doc_id: "c", csl: { id: "key-c", type: "article" } },
      ],
      missing: [],
    });
    const updates: NoticeUpdate[] = [];
    const out = await createApi("k", "", (u) => updates.push(u)).fetchCsl(["r", "c"]);
    expect(out.items.r.id).toBe("r");
    expect(updates).toEqual([{ r: { retraction }, c: null }]);
  });
});

describe("noticeSummary", () => {
  it("counts retracted papers and preprints since published, once each", () => {
    const notices = { a: { retraction }, b: { published_version: published }, c: { published_version: published }, d: { retraction, published_version: published } };
    expect(noticeSummary(["a", "b", "c", "d", "e"], notices)).toBe(
      " 2 cited papers have a retraction or editorial notice. 2 cited preprints have a published version.",
    );
    expect(noticeSummary(["b"], notices)).toBe(" 1 cited preprint has a published version.");
    expect(noticeSummary(["e"], notices)).toBe("");
  });
});
