/* The tint the OS bars are painted with.
 *
 * On a phone, `<meta name="theme-color">` is what colours the status bar of an
 * installed app and the URL bar in the browser. index.html carries two of them,
 * keyed on `prefers-color-scheme`, which is the right no-JS default — but the
 * app's own theme is a three-way preference (light / dark / system, see
 * ThemeToggle) that is free to disagree with the OS. A reader on a light phone
 * who pins the app to dark got a cream bar sitting on top of a dark app.
 *
 * So the resolved theme, not the OS, decides the colour: every theme-color tag
 * is written with the same value, and whichever one's media query happens to
 * match then paints the right thing.
 */

// --bg on :root / :root.theme-dark in index.css, for the one moment the
// stylesheet is not parsed yet (theme-init.js runs in <head>). Everything after
// first paint reads the live value, so these only have to be close enough for
// the first frame. Keep them in sync with the palette.
const FALLBACK_LIGHT = "#fafaf9";
const FALLBACK_DARK = "#1a1715";

/** The colour currently behind the status bar: the page canvas. */
export function currentThemeColor(root: HTMLElement = document.documentElement): string {
  const bg = getComputedStyle(root).getPropertyValue("--bg").trim();
  if (bg) return bg;
  return root.classList.contains("theme-dark") ? FALLBACK_DARK : FALLBACK_LIGHT;
}

/** Write the resolved theme's canvas colour onto every theme-color tag. */
export function syncThemeColor(): void {
  const color = currentThemeColor();
  document
    .querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')
    .forEach((tag) => tag.setAttribute("content", color));
}

/**
 * Keep the bars in step with the theme for the life of the page.
 *
 * Watching the class on <html> rather than hooking ThemeToggle covers every
 * way the theme moves — the toggle (which is only mounted while a sidebar or
 * menu is open), the OS flipping under a "system" preference, and the theme
 * arriving from the user's account on a second machine.
 *
 * Returns a teardown for symmetry; the app never stops watching.
 */
export function startThemeColorSync(): () => void {
  syncThemeColor();
  const observer = new MutationObserver(syncThemeColor);
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
  return () => observer.disconnect();
}
