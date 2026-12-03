import { describe, expect, it } from "vitest";
import { toCsv } from "./csv";

describe("toCsv", () => {
  it("quotes every cell and escapes quotes", () => {
    expect(toCsv(["a", "b"], [["x,y", 'say "hi"']])).toBe('"a","b"\r\n"x,y","say ""hi"""\r\n');
  });

  it("defuses spreadsheet formulas and renders empty cells", () => {
    expect(toCsv(["v"], [["=SUM(A1)"], [null], [-3]])).toBe('"v"\r\n"\'=SUM(A1)"\r\n""\r\n"-3"\r\n');
  });
});
