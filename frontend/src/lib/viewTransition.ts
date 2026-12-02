import { flushSync } from "react-dom";

/**
 * Motion for the library list when its order or membership changes — a sort,
 * a filter, a delete and its undo — through the View Transitions API: rows
 * that stay slide to their new place, rows that go fade where they were, rows
 * that come fade in where they land. Where the API is missing, or the reader
 * asked for less motion, the update simply happens.
 *
 * Only rows on screen inside the list's own viewport take part. A snapshot is
 * drawn above the page, unclipped, so a row scrolled out of the list — or
 * tucked under its sticky toolbar — would otherwise be seen flying across the
 * chrome. Open menus are named too, which keeps them painted above the rows
 * moving beneath them. Styles: styles/21-shell-and-motion.css (.vt-list).
 */

type ViewTransition = { finished: Promise<void> };
type VTDocument = Document & { startViewTransition?: (cb: () => void) => ViewTransition };

/** More than this and the capture costs more than the motion is worth. */
const MAX_ROWS = 60;
/** Things drawn over the list. The transition paints its snapshots above the
 *  whole page, so anything that should stay on top of the rows — an open
 *  menu, a toast, the cookie banner — is captured as its own layer too. */
const ABOVE = ".lib-facet__menu, .lib-tab-menu, .lib-metastats__menu, .importing-tray, .cookie-banner";
/** Bands pinned to the top of the list that rows scroll beneath. */
const STICKY = ".lib-sticky-controls, .lib-scopebar, .lib-table__head";

// "capturing": a transition has been asked for and its update has not run
// yet. Updates made meanwhile join it, in order, rather than overtaking it.
// "animating": the DOM is already updated; later updates apply directly.
let phase: "idle" | "capturing" | "animating" = "idle";
const queued: Array<() => void> = [];

function prefersLessMotion(): boolean {
  return typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

function vtName(id: string): string {
  return `vt-row-${id.replace(/[^a-zA-Z0-9_-]/g, "_")}`;
}

function name(el: HTMLElement, value: string, named: HTMLElement[]) {
  el.style.setProperty("view-transition-name", value);
  named.push(el);
}

function nameAbove(named: HTMLElement[]) {
  document.querySelectorAll<HTMLElement>(ABOVE).forEach((el, i) => name(el, `vt-above-${i}`, named));
}

/** Name the rows that are wholly visible in `scroller`, below its sticky bands. */
function nameVisible(scroller: HTMLElement, named: HTMLElement[]) {
  const box = scroller.getBoundingClientRect();
  let top = Math.max(box.top, 0);
  scroller.querySelectorAll<HTMLElement>(STICKY).forEach((el) => {
    const r = el.getBoundingClientRect();
    if (r.height > 0 && r.top < box.top + box.height / 2) top = Math.max(top, r.bottom);
  });
  const bottom = Math.min(box.bottom, window.innerHeight);
  const seen = new Set<string>();
  let count = 0;
  for (const el of scroller.querySelectorAll<HTMLElement>(".lib-card[data-doc-id]")) {
    if (count >= MAX_ROWS) break;
    const r = el.getBoundingClientRect();
    if (r.bottom <= top) continue;
    if (r.top >= bottom) break;
    if (r.top < top || r.bottom > bottom) continue;
    const id = el.dataset.docId!;
    if (seen.has(id)) continue;
    seen.add(id);
    name(el, vtName(id), named);
    count++;
  }
}

/** The first opaque background at or above `el`. */
function canvasOf(el: HTMLElement): string {
  for (let n: HTMLElement | null = el; n; n = n.parentElement) {
    const bg = getComputedStyle(n).backgroundColor;
    if (bg && bg !== "transparent" && !/rgba\([^)]*,\s*0\)$/.test(bg)) return bg;
  }
  return "var(--bg)";
}

function unname(named: HTMLElement[]) {
  for (const el of named) el.style.removeProperty("view-transition-name");
  named.length = 0;
}

/**
 * How the list should move:
 *  - "move": rows that stay slide to their new place. For changes that keep
 *    most rows in their relative order — a filter, a delete, an undo.
 *  - "fade": the list's visible area cross-fades as one picture. For a
 *    re-sort, where every row would cross every other and the eye can follow
 *    none of them.
 */
export type ListMotion = "move" | "fade";

/**
 * Run a state update that reorders or changes the rows under `scroller`,
 * animating the change. The update always happens: at once when there is
 * nothing to animate, otherwise a frame later, once the browser has captured
 * the old rows (React state is flushed synchronously inside the transition).
 */
export function animateListChange(scroller: HTMLElement | null, update: () => void, motion: ListMotion = "move"): void {
  if (phase === "capturing") {
    queued.push(update);
    return;
  }
  const d = document as VTDocument;
  if (!scroller || phase === "animating" || !d.startViewTransition || prefersLessMotion() || document.hidden) {
    update();
    return;
  }
  phase = "capturing";
  queued.push(update);
  const before: HTMLElement[] = [];
  const after: HTMLElement[] = [];
  const root = document.documentElement;
  const runQueued = () => {
    const batch = queued.splice(0);
    for (const fn of batch) fn();
  };
  const done = () => {
    unname(before);
    unname(after);
    root.classList.remove("vt-list", "vt-list--fade");
    root.style.removeProperty("--vt-canvas");
    phase = "idle";
  };
  root.classList.add("vt-list");
  // Row snapshots are as transparent as the rows, so two passing each other
  // would show both titles at once. Back them with the list's own canvas.
  root.style.setProperty("--vt-canvas", canvasOf(scroller));
  root.classList.toggle("vt-list--fade", motion === "fade");
  const nameAll = (into: HTMLElement[]) => {
    if (motion === "fade") name(scroller, "vt-list-body", into);
    else nameVisible(scroller, into);
    nameAbove(into);
  };
  nameAll(before);
  let transition: ViewTransition;
  try {
    transition = d.startViewTransition(() => {
      unname(before);
      flushSync(runQueued);
      phase = "animating";
      nameAll(after);
    });
  } catch {
    done();
    runQueued();
    return;
  }
  // A transition the browser skips (a duplicate name, a hidden tab) still
  // runs the update; either way, put the page back as it was.
  transition.finished.catch(() => {}).finally(done);
}
