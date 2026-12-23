import { describe, expect, it } from "vitest";
import { groundOf, knownGround, rememberChoice, rememberRead } from "./figureGround";

type Rgb = [number, number, number];
function image(width: number, height: number, at: (x: number, y: number) => Rgb) {
  const data = new Uint8ClampedArray(width * height * 4);
  for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) data.set([...at(x, y), 255], (y * width + x) * 4);
  return { data, width, height };
}
const PAPER: Rgb = [255, 255, 255];
/** Stands in for a photograph: every pixel its own shade. */
const photo = (x: number, y: number): Rgb => [(x * 37 + y * 11) % 200, (x * 17 + y * 53) % 200, (x * 71 + y * 29) % 200];

describe("groundOf", () => {
  it("shows line art and filled boxes light on dark", () => {
    expect(groundOf(image(160, 80, (_, y) => (y % 20 === 0 ? [0, 0, 0] : PAPER)))).toBe("dark");
    expect(groundOf(image(160, 80, (x, y) => (x < 60 && y < 60 ? [250, 200, 160] : PAPER)))).toBe("dark");
  });
  it("keeps photographs on paper, also a small one in a diagram", () => {
    expect(groundOf(image(160, 80, photo))).toBe("paper");
    expect(groundOf(image(160, 80, (x, y) => (x < 24 && y < 24 ? photo(x, y) : PAPER)))).toBe("paper");
  });
  it("keeps what is mostly colour on paper, like a heat map", () => {
    expect(groundOf(image(160, 80, (x) => (x < 100 ? [120, 20, 90] : PAPER)))).toBe("paper");
  });
});

it("lets the reader's choice win over what was read", () => {
  expect(knownGround("a")).toBeNull();
  rememberRead("a", "dark");
  expect(knownGround("a")).toBe("dark");
  rememberChoice("a", "paper");
  rememberRead("a", "dark");
  expect(knownGround("a")).toBe("paper");
});
