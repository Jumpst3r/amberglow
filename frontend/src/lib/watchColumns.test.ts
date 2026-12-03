import { describe, expect, it } from "vitest";
import { authorColumns, paperColumns, topicColumns } from "./watchColumns";

describe("watch table columns", () => {
  it("keeps the title and the row tools at any width", () => {
    expect(paperColumns(320, false)).toEqual(["title", "actions"]);
  });

  it("adds columns as the table widens, least load-bearing last", () => {
    expect(paperColumns(1200, false)).toEqual(["title", "authors", "venue", "year", "cited", "from", "actions"]);
    expect(paperColumns(700, false)).toEqual(["title", "authors", "year", "actions"]);
  });

  it("drops From when the list is narrowed to one topic or author", () => {
    expect(paperColumns(1200, true)).not.toContain("from");
  });

  it("fits the topic and author tables the same way", () => {
    expect(topicColumns(360)).toEqual(["title", "papers", "actions"]);
    expect(topicColumns(900)).toEqual(["title", "collection", "status", "papers", "new", "actions"]);
    expect(authorColumns(900)).toEqual(["title", "affiliation", "papers", "new", "actions"]);
  });
});
