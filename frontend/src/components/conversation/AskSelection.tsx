import { useCallback, useContext, useEffect, useRef, useState, type RefObject } from "react";
import { AskAboutContext, selectedPassage } from "../../lib/askAbout";
import type { AskAbout } from "../../types/conversation";

interface Spot {
  about: AskAbout;
  top: number;
  left: number;
  below: boolean;
}

/** The button's height with its gap, and half its width, for placing it. */
const HEIGHT = 44;
const HALF_WIDTH = 72;
/** How long a selection rests before the button shows: a selection drawn
 *  with the keyboard or a phone's handles changes many times on its way. */
const SETTLE_MS = 180;

/**
 * "Ask about this", beside text selected in a saved answer: it hands the
 * passage to the composer. One serves every answer under `rootRef`, whose
 * answers carry their conversation's id (data-conversation).
 */
export default function AskSelection({ rootRef }: { rootRef: RefObject<HTMLElement | null> }) {
  const ask = useContext(AskAboutContext);
  const [spot, setSpot] = useState<Spot | null>(null);
  const pressed = useRef(false);

  const place = useCallback(() => {
    const root = rootRef.current;
    const found = root && selectedPassage(root, window.getSelection());
    if (!found) return setSpot(null);
    const rects = Array.from(found.range.getClientRects()).filter((r) => r.width > 0 && r.height > 0);
    if (rects.length === 0) return setSpot(null);
    // A phone's own menu opens above the selection, so there it goes below.
    const touch = window.matchMedia?.("(pointer: coarse)").matches ?? false;
    const first = rects[0], last = rects[rects.length - 1];
    const below = touch || first.top < HEIGHT + 8;
    const at = below ? last : first;
    const edge = below ? last.bottom : first.top;
    // The composer rests on the bottom edge: the button stays above it.
    const dock = document.querySelector(".followup-dock")?.getBoundingClientRect();
    const floor = dock && dock.height > 0 ? Math.min(dock.top, window.innerHeight) : window.innerHeight;
    // Scrolled out of sight, it would point at nothing.
    if (last.bottom < 0 || first.top > floor) return setSpot(null);
    const left = Math.min(Math.max(at.left + at.width / 2, HALF_WIDTH + 8), window.innerWidth - HALF_WIDTH - 8);
    // The phone's selection handles hang under the last line.
    const top = below ? Math.min(edge + (touch ? 28 : 8), floor - HEIGHT - 8) : edge - 8;
    setSpot({ about: found.about, top, left, below });
  }, [rootRef]);

  const enabled = !!ask;
  useEffect(() => {
    const root = rootRef.current;
    if (!root || !enabled) return;
    let timer = 0;
    let frame = 0;
    const settle = (delay: number) => {
      window.clearTimeout(timer);
      timer = window.setTimeout(place, delay);
    };
    const onChange = () => {
      if (window.getSelection()?.isCollapsed ?? true) {
        window.clearTimeout(timer);
        setSpot(null);
      } else if (!pressed.current) settle(SETTLE_MS);
    };
    const onDown = (e: PointerEvent) => { pressed.current = e.pointerType === "mouse"; };
    const onUp = () => {
      pressed.current = false;
      settle(0);
    };
    const onMove = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => { if (!pressed.current) place(); });
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") setSpot(null); };
    document.addEventListener("selectionchange", onChange);
    document.addEventListener("pointerdown", onDown);
    document.addEventListener("pointerup", onUp);
    document.addEventListener("pointercancel", onUp);
    document.addEventListener("keydown", onKey);
    // Captured: the column scrolls on a desktop, the page on a phone.
    document.addEventListener("scroll", onMove, { passive: true, capture: true });
    window.addEventListener("resize", onMove);
    return () => {
      window.clearTimeout(timer);
      cancelAnimationFrame(frame);
      document.removeEventListener("selectionchange", onChange);
      document.removeEventListener("pointerdown", onDown);
      document.removeEventListener("pointerup", onUp);
      document.removeEventListener("pointercancel", onUp);
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("scroll", onMove, { capture: true });
      window.removeEventListener("resize", onMove);
    };
  }, [rootRef, enabled, place]);

  if (!ask || !spot) return null;
  return (
    <button
      type="button"
      className={`ask-selection${spot.below ? " ask-selection--below" : ""}`}
      style={{ top: spot.top, left: spot.left }}
      // Keeps the text selected until it is handed over.
      onPointerDown={(e) => e.preventDefault()}
      onMouseDown={(e) => e.preventDefault()}
      onClick={() => {
        window.getSelection()?.removeAllRanges();
        setSpot(null);
        ask(spot.about);
      }}
    >
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M21 11.5a8.4 8.4 0 0 1-12.2 7.5L3 21l2-5.8A8.4 8.4 0 1 1 21 11.5z" />
      </svg>
      Ask about this
    </button>
  );
}
