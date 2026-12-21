import { isHolidaySeason } from "../lib/holidaySeason";
import HolidaySleigh from "./HolidaySleigh";

/**
 * A winter-holiday decoration for the ask page: now and then Santa's sleigh
 * and two reindeer cross the top of the page. Shown only in the holiday
 * season (isHolidaySeason), so it switches itself on and off each year.
 *
 * Pure decoration: hidden from assistive technology and never takes a
 * click. The sleigh flies by a small simulation (HolidaySleigh.tsx) and stays
 * away when the reader asks for reduced motion.
 */

interface Props {
  /** The phone's ask screen: a smaller sleigh on a flatter course. */
  compact?: boolean;
  /** For tests and previews; defaults to the reader's clock. */
  now?: Date;
}

export default function HolidayScene({ compact = false, now }: Props) {
  if (!isHolidaySeason(now)) return null;
  return (
    <div className={`holiday-scene${compact ? " holiday-scene--compact" : ""}`} aria-hidden="true">
      <HolidaySleigh compact={compact} />
    </div>
  );
}
