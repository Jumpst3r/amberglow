import { useCallback, useRef, useState } from "react";
import BrandMark from "./BrandMark";

/** Clicks in a row it takes, and the longest pause between two of them. */
const CLICKS = 5;
const WINDOW_MS = 1500;

/**
 * The mark above the new-conversation title, with an easter egg: five quick
 * clicks send the bookmark spinning round the glow, as on the phone launch
 * splash (index.html, #boot-splash). Decorative, so it is neither focusable
 * nor announced; nothing depends on finding it.
 */
export default function SpinningMark({ className }: { className?: string }) {
  const [spinning, setSpinning] = useState(false);
  const count = useRef(0);
  const last = useRef(0);

  const onClick = useCallback(() => {
    if (spinning) return;
    const now = Date.now();
    count.current = now - last.current > WINDOW_MS ? 1 : count.current + 1;
    last.current = now;
    if (count.current >= CLICKS) {
      count.current = 0;
      setSpinning(true);
    }
  }, [spinning]);

  return (
    <span
      className={`spinning-mark${spinning ? " spinning-mark--spin" : ""}${className ? ` ${className}` : ""}`}
      onClick={onClick}
      onAnimationEnd={(e) => {
        // The ribbon's spin is the longer of the two; it ends the trick.
        if (e.animationName === "spinning-mark-spin" || e.animationName === "spinning-mark-pulse") setSpinning(false);
      }}
      aria-hidden="true"
    >
      <BrandMark
        className="spinning-mark__svg"
        ribbonClassName="spinning-mark__ribbon"
        glowClassName="spinning-mark__glow"
      />
    </span>
  );
}
