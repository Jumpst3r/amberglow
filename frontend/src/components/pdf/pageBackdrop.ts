/**
 * Keep pages' pictures on screen across a zoom.
 *
 * react-pdf keys a page's canvas by its scale, so a new zoom throws the drawn
 * canvas away and mounts a blank one that stays hidden until pdf.js has
 * redrawn it — a blank page for a frame or more, on every visible page.
 * Called just before the new zoom is committed, this copies each drawn canvas
 * into a backdrop that stretches over its page (blurry for a moment rather
 * than blank). `VirtualPageList` drops it once the page reports the redraw.
 */

export const PAGE_BACKDROP_CLASS = "pdf-page-zoom-backdrop";

export function holdPagePictures(root: HTMLElement): void {
  for (const page of root.querySelectorAll<HTMLElement>(".react-pdf__Page")) {
    // Mid-redraw from an earlier zoom, the canvas is blank and the backdrop
    // already there still shows the last good picture.
    if (page.querySelector(`.${PAGE_BACKDROP_CLASS}`)) continue;
    const canvas = page.querySelector<HTMLCanvasElement>(`canvas.react-pdf__Page__canvas:not(.${PAGE_BACKDROP_CLASS})`);
    if (!canvas || canvas.width === 0 || canvas.style.visibility === "hidden") continue;
    const backdrop = document.createElement("canvas");
    backdrop.width = canvas.width;
    backdrop.height = canvas.height;
    // The canvas class carries the theme filters (dark inversion, sepia, night).
    backdrop.className = `react-pdf__Page__canvas ${PAGE_BACKDROP_CLASS}`;
    backdrop.setAttribute("aria-hidden", "true");
    backdrop.getContext("2d")?.drawImage(canvas, 0, 0);
    // Right after the canvas: being positioned, it paints over the replacement
    // canvas, while the text and annotation layers after it stay on top.
    canvas.after(backdrop);
  }
}

export function releasePagePicture(slot: HTMLElement | undefined): void {
  slot?.querySelector(`.${PAGE_BACKDROP_CLASS}`)?.remove();
}
