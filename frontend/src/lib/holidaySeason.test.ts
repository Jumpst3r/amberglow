import { describe, expect, it } from "vitest";
import { isHolidaySeason } from "./holidaySeason";

// Local-time dates (month is 0-based), as the reader's clock sees them.
const at = (y: number, m: number, d: number, h = 12) => new Date(y, m, d, h);

describe("isHolidaySeason", () => {
  it("is on from the first of December", () => {
    expect(isHolidaySeason(at(2026, 11, 1, 0))).toBe(true);
    expect(isHolidaySeason(at(2026, 11, 18))).toBe(true);
    expect(isHolidaySeason(at(2026, 11, 31, 23))).toBe(true);
  });

  it("stays on through Epiphany", () => {
    expect(isHolidaySeason(at(2027, 0, 1))).toBe(true);
    expect(isHolidaySeason(at(2027, 0, 6, 23))).toBe(true);
  });

  it("is off the rest of the year", () => {
    expect(isHolidaySeason(at(2026, 10, 30, 23))).toBe(false);
    expect(isHolidaySeason(at(2027, 0, 7, 0))).toBe(false);
    expect(isHolidaySeason(at(2027, 6, 15))).toBe(false);
  });
});
