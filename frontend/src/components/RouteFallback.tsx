import { useState } from "react";

/** The content area while a page's code is still arriving: the same outline
 *  the boot shell paints (styles/21-shell-and-motion.css). Held back a beat so a
 *  warm cache never flashes it — unless the boot shell is on screen right now,
 *  in which case it takes over from it at once rather than leaving a gap. */
export default function RouteFallback() {
  const [now] = useState(() => document.documentElement.classList.contains("boot-app"));
  return (
    <div className={`boot-skel route-fallback${now ? " route-fallback--now" : ""}`} aria-busy="true" aria-label="Loading">
      <div className="boot-skel__bar" />
      {Array.from({ length: 7 }, (_, i) => (
        <div key={i} className="boot-skel__row"><i /><i /></div>
      ))}
    </div>
  );
}
