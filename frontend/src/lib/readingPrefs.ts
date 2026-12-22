/**
 * Reading preferences for generated answers.
 *
 * The answer body is the one place in the app people actually *read* rather
 * than scan, so it gets its own typographic controls: typeface, text size,
 * leading, measure (line length) and justification. Preferences are stored in
 * localStorage and projected onto `<html>` as custom properties, which
 * `.answer-text` and friends consume, so every answer on the page (main
 * answer, follow-ups, TL;DR) follows the same settings.
 *
 * Everything above `applyPrefs` is pure so it can be unit-tested in node.
 */

import { onSyncedPref, writeSyncedPref } from "./uiPrefs";

export type AnswerFont = "sans" | "serif" | "mono" | "hyperlegible";
export type Leading = "compact" | "normal" | "relaxed";
export type Measure = "narrow" | "normal" | "wide";
export type Align = "start" | "justify";

export interface ReadingPrefs {
  font: AnswerFont;
  /** Base size of the answer body copy, in px. Headings/code scale off it. */
  size: number;
  leading: Leading;
  measure: Measure;
  align: Align;
}

const STORAGE_KEY = "answer-reading-prefs";

/** 16px ragged-right on a ~68ch measure: the most legible default we can pick. */
export const DEFAULT_PREFS: ReadingPrefs = {
  font: "sans",
  size: 16,
  leading: "normal",
  measure: "normal",
  align: "start",
};

export const SIZE_MIN = 14;
export const SIZE_MAX = 24;
export const SIZE_STEP = 1;

/**
 * Typeface stacks. Each names real fallbacks so the answer stays on-brand even
 * before (or without) the webfont; `webFont` marks the ones we load on demand
 * rather than up front, so picking sans/mono costs no extra network.
 */
export const FONT_STACKS: Record<
  AnswerFont,
  { label: string; hint: string; stack: string; webFont?: () => Promise<unknown> }
> = {
  sans: {
    label: "Sans",
    hint: "DM Sans",
    stack: "var(--font-body)",
  },
  serif: {
    label: "Serif",
    hint: "Source Serif",
    stack:
      '"Source Serif 4 Variable", "Source Serif 4", "Iowan Old Style", Charter, "Bitstream Charter", Georgia, "Times New Roman", serif',
    webFont: () =>
      Promise.all([
        import("@fontsource-variable/source-serif-4/opsz.css"),
        import("@fontsource-variable/source-serif-4/opsz-italic.css"),
      ]),
  },
  hyperlegible: {
    label: "Hyperlegible",
    hint: "High-clarity letterforms",
    stack: '"Atkinson Hyperlegible", var(--font-body)',
    webFont: () =>
      Promise.all([
        import("@fontsource/atkinson-hyperlegible/400.css"),
        import("@fontsource/atkinson-hyperlegible/700.css"),
        import("@fontsource/atkinson-hyperlegible/400-italic.css"),
        import("@fontsource/atkinson-hyperlegible/700-italic.css"),
      ]),
  },
  mono: {
    label: "Mono",
    hint: "JetBrains Mono",
    stack: "var(--font-mono)",
  },
};

/** Line height. Longer measures and larger text want a little more air. */
export const LEADING_VALUES: Record<Leading, { label: string; value: string }> = {
  compact: { label: "Tight", value: "1.5" },
  normal: { label: "Normal", value: "1.7" },
  relaxed: { label: "Airy", value: "1.9" },
};

/**
 * Measure, in `ch`. 45–75 characters per line is the classic readable range;
 * `ch` is a rough proxy (it measures "0"), so these run a touch wide on purpose.
 */
export const MEASURE_VALUES: Record<Measure, { label: string; value: string }> = {
  narrow: { label: "Narrow", value: "56ch" },
  normal: { label: "Normal", value: "68ch" },
  wide: { label: "Wide", value: "82ch" },
};

export const ALIGN_LABELS: Record<Align, string> = {
  start: "Left",
  justify: "Justified",
};

function isKeyOf<T extends object>(obj: T, key: unknown): key is keyof T {
  return typeof key === "string" && Object.prototype.hasOwnProperty.call(obj, key);
}

export function clampSize(size: number): number {
  if (!Number.isFinite(size)) return DEFAULT_PREFS.size;
  return Math.min(SIZE_MAX, Math.max(SIZE_MIN, Math.round(size)));
}

/**
 * Coerce anything (old schema, hand-edited localStorage, `null`) into a valid
 * set of preferences. Unknown fields fall back to the default individually, so
 * one bad value never discards the rest.
 */
export function normalizePrefs(raw: unknown): ReadingPrefs {
  if (raw === null || typeof raw !== "object") return { ...DEFAULT_PREFS };
  const r = raw as Partial<Record<keyof ReadingPrefs, unknown>>;
  return {
    font: isKeyOf(FONT_STACKS, r.font) ? r.font : DEFAULT_PREFS.font,
    size: typeof r.size === "number" ? clampSize(r.size) : DEFAULT_PREFS.size,
    leading: isKeyOf(LEADING_VALUES, r.leading) ? r.leading : DEFAULT_PREFS.leading,
    measure: isKeyOf(MEASURE_VALUES, r.measure) ? r.measure : DEFAULT_PREFS.measure,
    align: isKeyOf(ALIGN_LABELS, r.align) ? r.align : DEFAULT_PREFS.align,
  };
}

export function isDefaultPrefs(prefs: ReadingPrefs): boolean {
  return (
    prefs.font === DEFAULT_PREFS.font &&
    prefs.size === DEFAULT_PREFS.size &&
    prefs.leading === DEFAULT_PREFS.leading &&
    prefs.measure === DEFAULT_PREFS.measure &&
    prefs.align === DEFAULT_PREFS.align
  );
}

/** The custom properties `.answer-text` reads. Keys are the property names. */
export function prefsToCssVars(prefs: ReadingPrefs): Record<string, string> {
  return {
    "--answer-font": FONT_STACKS[prefs.font].stack,
    "--answer-size": `${prefs.size}px`,
    "--answer-leading": LEADING_VALUES[prefs.leading].value,
    "--answer-measure": MEASURE_VALUES[prefs.measure].value,
    "--answer-align": prefs.align,
    // Hyphenation only earns its keep when justifying; on ragged-right it just
    // breaks words for no gain.
    "--answer-hyphens": prefs.align === "justify" ? "auto" : "manual",
  };
}

// ── Persistence + DOM projection ────────────────────────────
// Guarded for `document`/`localStorage` so the pure half above stays importable
// from node tests.

function loadPrefs(): ReadingPrefs {
  if (typeof localStorage === "undefined") return { ...DEFAULT_PREFS };
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    return normalizePrefs(raw ? JSON.parse(raw) : null);
  } catch {
    return { ...DEFAULT_PREFS };
  }
}

function savePrefs(prefs: ReadingPrefs): void {
  if (typeof localStorage === "undefined") return;
  // Through the sync layer, so the reading setup follows the account to
  // another machine. It writes localStorage first, so the save is synchronous.
  writeSyncedPref(STORAGE_KEY, JSON.stringify(prefs));
}

const loadedWebFonts = new Set<AnswerFont>();

/**
 * Pull in a reading font the first time it is chosen. Every font is bundled
 * with the app and served from its own origin: sans and mono ship in
 * styles/00-fonts.css, and serif and hyperlegible are split into their own
 * stylesheets, fetched when picked or when the font chooser is open. Nothing is requested from a
 * third-party font service, so choosing a font sends no reader's IP address
 * anywhere (a deployment's privacy policy may rely on this).
 */
function ensureWebFont(font: AnswerFont): void {
  const load = FONT_STACKS[font].webFont;
  if (!load || typeof document === "undefined" || loadedWebFonts.has(font)) return;
  loadedWebFonts.add(font);
  // A failed chunk leaves the fallback stack in place; allow a later retry.
  load().catch(() => loadedWebFonts.delete(font));
}

/** Fetch every reading font, for a chooser that shows each option in its own
 *  letters. */
export function loadReadingFonts(): void {
  for (const font of Object.keys(FONT_STACKS) as AnswerFont[]) ensureWebFont(font);
}

export function applyPrefs(prefs: ReadingPrefs): void {
  if (typeof document === "undefined") return;
  const style = document.documentElement.style;
  for (const [prop, value] of Object.entries(prefsToCssVars(prefs))) {
    style.setProperty(prop, value);
  }
  ensureWebFont(prefs.font);
}

// ── Tiny shared store ───────────────────────────────────────
// The controls live in the main answer's toolbar but the vars are global, so a
// module-level store keeps every mounted `useReadingPrefs` in sync without
// threading a context through the conversation tree.

let current: ReadingPrefs | null = null;
const listeners = new Set<() => void>();

/**
 * Reads (and on first call, hydrates) the current preferences. Pure with
 * respect to the DOM (`useReadingPrefs` applies them in an effect), so it is
 * safe to use as a `useSyncExternalStore` snapshot. The returned object is
 * cached, so the reference stays stable until `setPrefs` replaces it.
 */
export function getPrefs(): ReadingPrefs {
  if (current === null) current = loadPrefs();
  return current;
}

export function setPrefs(next: ReadingPrefs): void {
  current = normalizePrefs(next);
  savePrefs(current);
  applyPrefs(current);
  for (const listener of listeners) listener();
}

export function subscribePrefs(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

// The account's stored typography arrives after sign-in, and on another machine
// it will differ from whatever this browser had. Re-read and re-project it so
// the answer reflows rather than waiting for a reload.
onSyncedPref(STORAGE_KEY, (value) => {
  current = normalizePrefs(value ? safeParse(value) : null);
  applyPrefs(current);
  for (const listener of listeners) listener();
});

function safeParse(raw: string): unknown {
  try {
    return JSON.parse(raw);
  } catch {
    return null;
  }
}
