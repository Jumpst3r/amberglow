import { describe, expect, it } from "vitest";
import type { SearchHit } from "./api";
import { buildIndex } from "./libraryIndex";

const hit = (id: string, description: string, authors: string, pub_year = "2020", venue = ""): SearchHit =>
  ({ id, description, authors, venue, pub_year });

const index = buildIndex([
  hit("new", "Self-RAG: Learning to Retrieve", "Akari Asai", "2023", "ICLR"),
  hit("vas", "Attention Is All You Need", "Ashish Vaswani", "2017", "NeurIPS"),
  hit("lew", "Retrieval-Augmented Generation", "Patrick Lewis", "2020", "NeurIPS"),
  hit("mul", "Müller on attention heads", "Jörg Müller", "2019"),
]);

describe("buildIndex", () => {
  it("matches word prefixes, so results follow a word half typed", () => {
    expect(index.search("atten", 10).map((h) => h.id)).toEqual(["vas", "mul"]);
    expect(index.search("retriev", 10).map((h) => h.id)).toEqual(["new", "lew"]);
  });

  it("needs every word typed, across title, authors, venue and year", () => {
    expect(index.search("vaswani 2017", 10).map((h) => h.id)).toEqual(["vas"]);
    expect(index.search("neurips retrieval", 10).map((h) => h.id)).toEqual(["lew"]);
    expect(index.search("vaswani 2020", 10)).toEqual([]);
  });

  it("ignores accents and case", () => {
    expect(index.search("MULLER", 10).map((h) => h.id)).toEqual(["mul"]);
  });

  it("ranks whole-word title matches first, then the newest paper", () => {
    expect(index.search("attention", 10).map((h) => h.id)).toEqual(["vas", "mul"]);
    expect(index.search("ne", 1).map((h) => h.id)).toEqual(["vas"]);
  });
});
