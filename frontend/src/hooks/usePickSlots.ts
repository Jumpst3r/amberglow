import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { pickKey, type LibraryPick } from "../lib/libraryPicks";

/** A row of the strip as drawn: staying, arriving, or on its way out. */
export interface PickSlot {
  pick: LibraryPick;
  motion: "stay" | "enter" | "leave";
}

/** How long a row takes to arrive or leave (the CSS keyframes match). */
export const PICK_MOTION_MS = 320;

/**
 * The rows to draw when the picks change from `prev` to `next`: the new
 * order, with each pick that left kept where it was, leaving, so a pick that
 * replaces another arrives in its place as the old one goes.
 */
export function mergePickSlots(prev: PickSlot[], next: LibraryPick[]): PickSlot[] {
  const nextKeys = new Set(next.map(pickKey));
  const had = new Set(prev.filter((s) => s.motion !== "leave").map((s) => pickKey(s.pick)));
  const out: PickSlot[] = [];
  const emitted = new Set<string>();
  let j = 0;
  const emitThrough = (k: string | null) => {
    while (j < next.length) {
      const n = next[j++];
      const nk = pickKey(n);
      if (!emitted.has(nk)) {
        emitted.add(nk);
        out.push({ pick: n, motion: had.has(nk) ? "stay" : "enter" });
      }
      if (nk === k) return;
    }
  };
  for (const s of prev) {
    const k = pickKey(s.pick);
    if (nextKeys.has(k)) {
      if (!emitted.has(k)) emitThrough(k);
    } else if (s.motion !== "leave") {
      out.push({ pick: s.pick, motion: "leave" });
    }
  }
  emitThrough(null);
  return out;
}

/** The strip's rows, animated as picks come and go. The first rows drawn,
 *  from the cache or the first fetch, appear without motion. */
export function usePickSlots(picks: LibraryPick[], shelfKey: string): PickSlot[] {
  const [slots, setSlots] = useState<PickSlot[]>(() => picks.map((pick) => ({ pick, motion: "stay" })));
  const keys = picks.map(pickKey).join(",");
  const lastKeys = useRef(keys);
  // Another shelf is another strip: drawn at once, not animated from the last.
  const lastShelf = useRef(shelfKey);
  if (lastShelf.current !== shelfKey) {
    lastShelf.current = shelfKey;
    lastKeys.current = "";
  }
  const timer = useRef<number | null>(null);
  useEffect(() => () => { if (timer.current !== null) window.clearTimeout(timer.current); }, []);
  useLayoutEffect(() => {
    if (keys === lastKeys.current) {
      // The same picks, perhaps with new details (a badge): update in place.
      setSlots((cur) => {
        const byKey = new Map(picks.map((p) => [pickKey(p), p]));
        return cur.map((s) => (byKey.has(pickKey(s.pick)) ? { ...s, pick: byKey.get(pickKey(s.pick))! } : s));
      });
      return;
    }
    const first = lastKeys.current === "";
    lastKeys.current = keys;
    setSlots((cur) => (first ? picks.map((pick) => ({ pick, motion: "stay" })) : mergePickSlots(cur, picks)));
    if (first) return;
    if (timer.current !== null) window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => {
      timer.current = null;
      setSlots((cur) => cur.filter((s) => s.motion !== "leave").map((s) => (s.motion === "enter" ? { ...s, motion: "stay" } : s)));
    }, PICK_MOTION_MS);
  }, [keys, picks]);
  return slots;
}
