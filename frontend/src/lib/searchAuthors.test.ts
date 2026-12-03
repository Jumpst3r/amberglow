import { describe, expect, it } from "vitest";
import { matchAuthors, nameMatchesQuery, snippetRuns } from "./searchAuthors";

describe("nameMatchesQuery", () => {
  it("matches the start of any word of the name", () => {
    expect(nameMatchesQuery("Kaiming He", "Ka")).toBe(true);
    expect(nameMatchesQuery("Andrej Karpathy", "ka")).toBe(true);
    expect(nameMatchesQuery("Ashish Vaswani", "ka")).toBe(false);
    expect(nameMatchesQuery("Kaiming He", "ming")).toBe(false);
  });
  it("needs every query word to land", () => {
    expect(nameMatchesQuery("Kaiming He", "ka he")).toBe(true);
    expect(nameMatchesQuery("Kaiming He", "ka zh")).toBe(false);
  });
  it("ignores case, accents and hyphens", () => {
    expect(nameMatchesQuery("Łukasz Kaiser", "kai")).toBe(true);
    expect(nameMatchesQuery("José Álvarez", "alv")).toBe(true);
    expect(nameMatchesQuery("Aner Ben-Efraim", "benef")).toBe(true);
  });
});

describe("matchAuthors", () => {
  const docs = [
    { id: "a", authors: "Kaiming He, Xiangyu Zhang", doi: "10.1/a", pub_year: "2016" },
    { id: "b", authors: "Kaiming He; Ross Girshick", doi: "", pub_year: "2020" },
    { id: "c", authors: "Andrej Karpathy and Li Fei-Fei", doi: "10.1/c", pub_year: "2015" },
    { id: "d", authors: "Ashish Vaswani", doi: "10.1/d", pub_year: "2017" },
  ];

  it("groups a name across papers, most papers first", () => {
    const got = matchAuthors(docs, "Ka");
    expect(got.map((a) => a.name)).toEqual(["Kaiming He", "Andrej Karpathy"]);
    expect(got[0].docIds).toEqual(["b", "a"]);
    expect(got[0]).toMatchObject({ firstYear: 2016, lastYear: 2020 });
  });

  it("resolves against the newest paper that has a DOI", () => {
    expect(matchAuthors(docs, "kaiming")[0].doi).toBe("10.1/a");
  });

  it("finds nothing for an empty query", () => {
    expect(matchAuthors(docs, "  ")).toEqual([]);
  });
});

describe("snippetRuns", () => {
  it("splits marked runs without reading the text as markup", () => {
    expect(snippetRuns("the [[hl]]Kalman[[/hl]] <b>filter</b>")).toEqual([
      { text: "the ", mark: false },
      { text: "Kalman", mark: true },
      { text: " <b>filter</b>", mark: false },
    ]);
  });
});
