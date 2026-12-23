import type { PDFPageProxy } from "pdfjs-dist";

/**
 * Sharp pictures for a surface that zooms by scaling what is drawn.
 *
 * On a phone every page is drawn once, at fit width, and a zoom only scales it
 * (see VirtualPageList's `drawWidth`), so a pinch costs nothing but a
 * transform. This makes up for the softness: once the surface has been left
 * alone for a moment, the pages in view are drawn again at the size they are
 * shown, one after the other, each into a spare canvas that is revealed when it
 * is done. Until then nothing on screen changes, so the work can be dropped the
 * instant a finger comes down.
 *
 * The spares are part of every page from the start (VirtualPageList renders
 * them): putting an element into a page makes the browser restyle the whole
 * app, a tenth of a second on a phone.
 */

export const SHARP_CLASS = "pdf-page-sharp";
/** How long the surface has to rest first. */
const QUIET_MS = 220;
/** Less gain than this is not worth a drawing. */
const MIN_GAIN = 1.2;
/** Device pixels per page. Past this a phone's memory, and with it every frame
 *  of the next pinch, pays for sharpness nobody can see. */
const MAX_PIXELS = 4_000_000;

export interface SharpView {
  /** CSS width the pages are drawn at, and the width they are shown at. */
  drawWidth: number;
  width: number;
  rotate?: number;
  /** Device pixels per CSS pixel of the ordinary drawing. */
  drawnRatio: number;
}

/** Device pixels per drawn CSS pixel that shows a page sharp at its zoom. */
export function sharpRatio({ drawWidth, width }: SharpView, aspect: number, deviceRatio: number): number {
  return Math.min(deviceRatio * (width / drawWidth), Math.sqrt(MAX_PIXELS / Math.max(1, drawWidth * drawWidth * aspect)));
}

export interface PageSharpener {
  /** A page's ordinary drawing is on screen. */
  pageDrawn: (pageIndex: number, page: PDFPageProxy) => void;
  /** The zoom changed, or the pages did. */
  update: () => void;
  /** The pages are to look different (hidden annotations, a rotation): start over. */
  reset: () => void;
  destroy: () => void;
}

/** Hide a spare, and release its graphics memory at once. */
function clear(canvas: HTMLCanvasElement) {
  canvas.style.visibility = "hidden";
  canvas.width = 0;
  canvas.height = 0;
}

const ordinaryDrawing = (box: HTMLElement) =>
  box.querySelector<HTMLCanvasElement>(`.react-pdf__Page__canvas:not(.${SHARP_CLASS})`);

interface SharpPicture {
  canvas: HTMLCanvasElement;
  ratio: number;
  /** The ordinary drawing, hidden meanwhile: a phone would paint both, filters and all. */
  covered: HTMLCanvasElement | null;
}

export function createPageSharpener(
  root: HTMLElement,
  pageElements: Map<number, HTMLElement>,
  view: () => SharpView,
): PageSharpener {
  const proxies = new Map<number, PDFPageProxy>();
  const sharp = new Map<number, SharpPicture>();
  let timer: number | null = null;
  let touching = false;
  let task: { cancel: () => void } | null = null;
  /** Bumped to abandon whatever is under way. */
  let run = 0;

  const stop = () => {
    if (timer !== null) window.clearTimeout(timer);
    timer = null;
    run += 1;
    task?.cancel();
    task = null;
  };
  const drop = (pageIndex: number) => {
    const held = sharp.get(pageIndex);
    if (!held) return;
    if (held.covered) held.covered.style.opacity = "";
    clear(held.canvas);
    sharp.delete(pageIndex);
  };

  const draw = async () => {
    const mine = run;
    const { drawWidth, rotate, drawnRatio } = view();
    const frame = root.getBoundingClientRect();
    const centre = frame.top + frame.height / 2;
    const near: { pageIndex: number; box: HTMLElement; distance: number }[] = [];
    for (const [pageIndex, slot] of pageElements) {
      const rect = slot.getBoundingClientRect();
      const box = slot.querySelector<HTMLElement>(".react-pdf__Page");
      const held = sharp.get(pageIndex);
      // Kept while it is within a screen of the view, for scrolling back.
      const close = rect.bottom > frame.top - frame.height && rect.top < frame.bottom + frame.height;
      if (held && (!close || !held.canvas.isConnected)) drop(pageIndex);
      if (box && rect.bottom > frame.top && rect.top < frame.bottom) {
        near.push({ pageIndex, box, distance: Math.max(rect.top - centre, centre - rect.bottom, 0) });
      }
    }
    near.sort((a, b) => a.distance - b.distance);

    for (const { pageIndex, box } of near) {
      const page = proxies.get(pageIndex);
      if (!page) continue;
      const rotation = rotate ?? page.rotate;
      const unit = page.getViewport({ scale: 1, rotation });
      const ratio = sharpRatio(view(), unit.height / unit.width, window.devicePixelRatio || 1);
      const held = sharp.get(pageIndex);
      if (ratio < drawnRatio * MIN_GAIN) { drop(pageIndex); continue; }
      // One that is somewhat too sharp shows just as well.
      if (held && held.ratio * MIN_GAIN >= ratio && held.ratio <= ratio * 2) continue;

      const viewport = page.getViewport({ scale: (drawWidth / unit.width) * ratio, rotation });
      const spares = [...box.querySelectorAll<HTMLCanvasElement>(`.${SHARP_CLASS}`)];
      const canvas = spares.find((spare) => spare !== held?.canvas);
      if (!canvas) continue;
      canvas.width = Math.floor(viewport.width);
      canvas.height = Math.floor(viewport.height);
      const context = canvas.getContext("2d", { alpha: false });
      if (!context) return;
      const rendering = page.render({ canvas, canvasContext: context, viewport });
      task = rendering;
      try {
        await rendering.promise;
      } catch {
        clear(canvas);
        if (mine !== run) return;
        continue;
      }
      if (mine !== run) { clear(canvas); return; }
      task = null;
      if (!canvas.isConnected) { clear(canvas); continue; }
      drop(pageIndex);
      const covered = ordinaryDrawing(box);
      canvas.style.visibility = "";
      if (covered) covered.style.opacity = "0";
      sharp.set(pageIndex, { canvas, ratio, covered });
    }
  };

  const update = () => {
    stop();
    if (touching) return;
    timer = window.setTimeout(() => { timer = null; void draw(); }, QUIET_MS);
  };
  const onTouchStart = () => { touching = true; stop(); };
  const onTouchEnd = (event: TouchEvent) => {
    if (event.touches.length > 0) return;
    touching = false;
    update();
  };

  root.addEventListener("touchstart", onTouchStart, { passive: true });
  root.addEventListener("touchend", onTouchEnd, { passive: true });
  root.addEventListener("touchcancel", onTouchEnd, { passive: true });
  root.addEventListener("scroll", update, { passive: true });

  return {
    pageDrawn: (pageIndex, page) => { proxies.set(pageIndex, page); update(); },
    update,
    reset: () => { for (const pageIndex of [...sharp.keys()]) drop(pageIndex); update(); },
    destroy: () => {
      stop();
      for (const pageIndex of [...sharp.keys()]) drop(pageIndex);
      proxies.clear();
      root.removeEventListener("touchstart", onTouchStart);
      root.removeEventListener("touchend", onTouchEnd);
      root.removeEventListener("touchcancel", onTouchEnd);
      root.removeEventListener("scroll", update);
    },
  };
}
