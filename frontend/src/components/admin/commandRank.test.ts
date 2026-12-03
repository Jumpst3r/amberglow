import { describe, expect, it } from "vitest";
import { rankCommands } from "./commandRank";

const items = [
  { label: "Users", haystack: "Users Manage accounts approve" },
  { label: "AI usage", haystack: "AI usage Monitor" },
  { label: "Ada Lovelace (ada)", haystack: "ada Ada Lovelace ada@example.org approved" },
  { label: "Maintenance", haystack: "Maintenance Manage" },
];

describe("rankCommands", () => {
  it("puts prefix matches before word and substring matches", () => {
    expect(rankCommands(items, "u").map((i) => i.label)).toEqual(["Users", "AI usage"]);
  });

  it("matches keywords in the haystack", () => {
    expect(rankCommands(items, "approve").map((i) => i.label)).toEqual(["Ada Lovelace (ada)", "Users"]);
  });

  it("returns the first items for an empty query", () => {
    expect(rankCommands(items, "", 2)).toHaveLength(2);
  });
});
