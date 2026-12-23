// What a figure is shown on in dark mode. Line art and text (most plots,
// diagrams and tables) can be shown light on dark; a photograph would become a
// negative and a heat map would read backwards, so those keep their white
// paper. When in doubt, the paper stays: it is always right, only brighter.

export type Ground = "dark" | "paper";

/** The longest side the image is read at. */
const READ_SIZE = 320;
const TILE = 8;
/** A channel value from which a pixel counts as paper. */
const WHITE = 235;
/** Line art is mostly paper. Photographs, heat maps and grids are not. */
const LEAST_WHITE = 0.6;
/** A tile without paper and with this many shades is a piece of a photograph
 *  or a colour gradient: a flat fill has one, a line across it a few. */
const PHOTO_SHADES = 24;
/** A single such tile can be a chance pile-up of thin coloured lines. */
const PHOTO_TILES = 2;

/** Whether an image, given as RGBA pixels, is line art that can be shown
 *  light on dark. */
export function groundOf({ data, width, height }: Pick<ImageData, "data" | "width" | "height">): Ground {
  let white = 0;
  let photo = 0;
  for (let ty = 0; ty < height; ty += TILE) {
    for (let tx = 0; tx < width; tx += TILE) {
      const shades = new Set<number>();
      let tileWhite = 0;
      for (let y = ty; y < Math.min(ty + TILE, height); y++) {
        for (let x = tx; x < Math.min(tx + TILE, width); x++) {
          const i = (y * width + x) * 4;
          const r = data[i], g = data[i + 1], b = data[i + 2];
          if (Math.min(r, g, b) >= WHITE) tileWhite++;
          shades.add(((r >> 4) << 8) | ((g >> 4) << 4) | (b >> 4));
        }
      }
      white += tileWhite;
      if (tileWhite <= 3 && shades.size >= PHOTO_SHADES) photo++;
    }
  }
  return white >= LEAST_WHITE * width * height && photo < PHOTO_TILES ? "dark" : "paper";
}

/** The ground for a loaded image; paper when the browser will not let its
 *  pixels be read. */
export function readGround(img: HTMLImageElement): Ground {
  const { naturalWidth: w, naturalHeight: h } = img;
  if (!w || !h) return "paper";
  try {
    const scale = Math.min(1, READ_SIZE / Math.max(w, h));
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(w * scale));
    canvas.height = Math.max(1, Math.round(h * scale));
    const ctx = canvas.getContext("2d", { willReadFrequently: true });
    if (!ctx) return "paper";
    ctx.fillStyle = "#fff";
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
    return groundOf(ctx.getImageData(0, 0, canvas.width, canvas.height));
  } catch {
    return "paper";
  }
}

// By image address, for the visit: an answer is drawn anew when its stream
// ends, and a figure must not change then.
const read = new Map<string, Ground>();
const chosen = new Map<string, Ground>();

/** The ground to show an image on, null while it has not been read. */
export const knownGround = (src: string): Ground | null => chosen.get(src) ?? read.get(src) ?? null;
export const rememberRead = (src: string, ground: Ground) => void read.set(src, ground);
/** The reader's own choice for one figure, which wins. */
export const rememberChoice = (src: string, ground: Ground) => void chosen.set(src, ground);
