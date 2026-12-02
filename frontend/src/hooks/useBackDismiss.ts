import { useEffect, useRef } from "react";

/**
 * Lets the phone's back gesture close what is open on top of the page.
 *
 * A sheet is not a route, so without this the Android back button and the iOS
 * edge swipe skip straight past it: the reader means "close this" and lands on
 * the previous page instead. Each open layer here owns one history entry,
 * pushed when it opens. Going back pops that entry and closes the layer;
 * closing the layer any other way (×, swipe, Escape) steps back over its entry
 * so the stack does not fill up with dead ones.
 *
 * The entries carry the router's own state unchanged — same key, same index —
 * so React Router sees a pop to the location it is already on and does
 * nothing. Only `__sheetDepth` is added: the entry's position in the current
 * run of sheet entries, which is what a popstate is compared against. A pop
 * to depth n closes every layer holding an entry deeper than n, top first.
 *
 * `depth` is how many entries the caller wants: 0 when closed, 1 when open,
 * and more for a stack of screens where back should pop one at a time.
 */

interface Layer {
  /** The `__sheetDepth` of each entry this layer pushed, ascending. */
  depths: number[];
  onBack: () => void;
}

const layers: Layer[] = [];
/** Pops we started ourselves and have not seen land yet. */
let pendingPops = 0;
/** Pushes asked for while one of our own pops was in flight. */
const queued: Array<() => void> = [];
let listening = false;

function currentDepth(): number {
  const s = window.history.state as { __sheetDepth?: number } | null;
  return typeof s?.__sheetDepth === "number" ? s.__sheetDepth : 0;
}

function onPopState() {
  if (pendingPops > 0) {
    pendingPops--;
    if (pendingPops === 0) queued.splice(0).forEach((fn) => fn());
    return;
  }
  const depth = currentDepth();
  // Top layer first, so a screen stacked over a sheet closes before it.
  for (let i = layers.length - 1; i >= 0; i--) {
    const layer = layers[i];
    while (layer.depths.length && layer.depths[layer.depths.length - 1] > depth) {
      layer.depths.pop();
      layer.onBack();
    }
  }
}

function ensureListening() {
  if (listening) return;
  listening = true;
  window.addEventListener("popstate", onPopState);
}

function push(layer: Layer) {
  const run = () => {
    const depth = currentDepth() + 1;
    const state = { ...(window.history.state ?? {}), __sheetDepth: depth };
    window.history.pushState(state, "");
    layer.depths.push(depth);
  };
  if (pendingPops > 0) queued.push(run);
  else run();
}

/** Drop `count` of the layer's entries, stepping back over them if they are
 *  still the ones on screen. Entries a navigation has already covered are
 *  left where they are: stepping back over them would undo the navigation. */
function release(layer: Layer, count: number) {
  if (count <= 0) return;
  const dropped = layer.depths.splice(layer.depths.length - count, count);
  if (!dropped.length) return;
  if (currentDepth() === dropped[dropped.length - 1]) {
    pendingPops++;
    window.history.go(-dropped.length);
  }
}

export function useBackDismiss(depth: number, onBack: () => void) {
  const layerRef = useRef<Layer | null>(null);
  if (!layerRef.current) layerRef.current = { depths: [], onBack };
  layerRef.current.onBack = onBack;

  useEffect(() => {
    const layer = layerRef.current!;
    ensureListening();
    if (!layers.includes(layer)) layers.push(layer);
    return () => {
      const i = layers.indexOf(layer);
      if (i >= 0) layers.splice(i, 1);
      // StrictMode unmounts and remounts on the spot; only an unmount that
      // sticks gives its entries back.
      setTimeout(() => {
        if (!layers.includes(layer)) release(layer, layer.depths.length);
      }, 0);
    };
  }, []);

  useEffect(() => {
    const layer = layerRef.current!;
    const want = Math.max(0, depth);
    const have = layer.depths.length;
    if (want > have) for (let n = have; n < want; n++) push(layer);
    else if (want < have) release(layer, have - want);
  }, [depth]);
}

export default useBackDismiss;
