import { describe, expect, it } from "vitest";
import { discoverColumns, discoverTrackList } from "./discoverColumns";

describe("discoverColumns", () => {
  it("shows every column on a wide list", () => {
    expect(discoverColumns(1100)).toEqual(["rank", "title", "authors", "venue", "year", "cited", "overlap", "actions"]);
  });

  it("drops venue, then authors, then the citation count, then year as the list narrows", () => {
    expect(discoverColumns(900)).toEqual(["rank", "title", "authors", "year", "cited", "overlap", "actions"]);
    expect(discoverColumns(660)).toEqual(["rank", "title", "year", "cited", "overlap", "actions"]);
    expect(discoverColumns(550)).toEqual(["rank", "title", "year", "overlap", "actions"]);
    expect(discoverColumns(400)).toEqual(["rank", "title", "overlap", "actions"]);
  });

  it("never drops the rank, the title or the overlap", () => {
    for (const width of [0, 200, 479, 480, 760, 940, 2400]) {
      expect(discoverColumns(width)).toEqual(expect.arrayContaining(["rank", "title", "overlap"]));
    }
  });

  it("gives heads and rows one track per column", () => {
    const cols = discoverColumns(660);
    const tracks = (discoverTrackList(cols) as Record<string, string>)["--dsc-cols"];
    expect(tracks).toBe("1.75rem minmax(10rem, 1fr) 3.25rem 4.5rem 5.25rem 1.5rem");
  });

  it("adds the match column only when the feed has similarities", () => {
    expect(discoverColumns(1100, true)).toEqual(["rank", "title", "authors", "venue", "year", "cited", "match", "overlap", "actions"]);
    expect(discoverColumns(660, true)).not.toContain("match");
    expect(discoverColumns(1100, false)).not.toContain("match");
  });
});
