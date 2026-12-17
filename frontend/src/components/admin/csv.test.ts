import { describe, expect, it } from "vitest";
import { toCsv } from "./csv";

describe("toCsv", () => {
  it("quotes every cell and escapes quotes", () => {
    expect(toCsv(["a", "b"], [["x,y", 'say "hi"']])).toBe('"a","b"\r\n"x,y","say ""hi"""\r\n');
  });

  it("defuses spreadsheet formulas and renders empty cells", () => {
    expect(toCsv(["v"], [["=SUM(A1)"], [null], [-3]])).toBe('"v"\r\n"\'=SUM(A1)"\r\n""\r\n"-3"\r\n');
  });

  it("defuses a formula behind a leading tab or carriage return", () => {
    expect(toCsv(["v"], [["\t=1+1"], ["\r=1+1"]])).toBe('"v"\r\n"\'\t=1+1"\r\n"\'\r=1+1"\r\n');
  });
});
