import { describe, expect, it } from "vitest";
import { literalNames, shortAuthors } from "./authors";

describe("shortAuthors", () => {
  it("is empty for no authors", () => {
    expect(shortAuthors("")).toBe("");
  });
  it("gives one family name", () => {
    expect(shortAuthors("Ashish Vaswani")).toBe("Vaswani");
  });
  it("joins two", () => {
    expect(shortAuthors("Ashish Vaswani, Noam Shazeer")).toBe("Vaswani & Shazeer");
  });
  it("shortens three or more to et al.", () => {
    expect(shortAuthors("Ashish Vaswani, Noam Shazeer and Niki Parmar")).toBe("Vaswani et al.");
  });
  it("keeps particles in the family name", () => {
    expect(shortAuthors("Stephan van Schaik; Kaveh Razavi; Herbert Bos")).toBe("van Schaik et al.");
  });
  it("keeps an institutional author whole", () => {
    const literal = literalNames([{ literal: "World Health Organization" }]);
    expect(shortAuthors("World Health Organization", literal)).toBe("World Health Organization");
    expect(shortAuthors("World Health Organization, Jane Doe", literal)).toBe("World Health Organization & Doe");
  });
});
