/**
 * Whether the winter holidays are on, in the reader's own time zone:
 * December 1 to January 6 (Epiphany), both days included. The ask page's
 * sleigh (HolidayScene.tsx) shows only then, so the decoration comes
 * and goes by itself each year with no change to the code.
 */
export function isHolidaySeason(now: Date = new Date()): boolean {
  const month = now.getMonth(); // 0 = January, 11 = December
  return month === 11 || (month === 0 && now.getDate() <= 6);
}
