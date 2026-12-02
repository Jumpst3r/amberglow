import type { Location } from "react-router-dom";

/**
 * Routes that open as a modal overlay over the app on a desktop viewport.
 *
 * All three are things people do while working in their library — generate a
 * token, copy a command, change a preference — and sending them to a separate
 * page for it costs them their place. On a phone they stay routed pages: a
 * full-screen sheet is the same thing with a worse back button.
 *
 * Settings is here rather than in a component's boolean state so it can be
 * linked to, deep-linked to a tab, and dismissed with the browser's own back.
 *
 * The legal documents are here for a signed-in reader: they are public pages
 * of the site, but opening one from inside the app used to put the public page
 * where the library had been. Signed out they are still ordinary pages — the
 * overlay only applies when there is an app to lay it over. A deployment adds
 * its own (its Terms and Privacy Policy) with addOverlayPaths.
 */
export const OVERLAY_PATHS = ["/mcp", "/extension", "/settings", "/licenses"];

/** Opens more paths as overlays: a deployment's own legal pages. */
export function addOverlayPaths(paths: string[]) {
  for (const p of paths) if (!OVERLAY_PATHS.includes(p)) OVERLAY_PATHS.push(p);
}

/**
 * The overlay a path belongs to, or null if it is an ordinary page.
 *
 * Settings addresses its tabs in the URL (`/settings/appearance`), so matching
 * is by root rather than by equality: the tab is the overlay's own state, not a
 * different overlay.
 */
export function overlayRootOf(pathname: string): string | null {
  for (const root of OVERLAY_PATHS) {
    if (pathname === root || pathname.startsWith(`${root}/`)) return root;
  }
  return null;
}

export function isOverlayPath(pathname: string): boolean {
  return overlayRootOf(pathname) !== null;
}

/** History state carrying the page an overlay was opened from. */
export interface OverlayState {
  backgroundLocation?: Location;
}

export function overlayBackgroundOf(location: Location): Location | undefined {
  return (location.state as OverlayState | null)?.backgroundLocation;
}

/**
 * The state a link to an overlay route should carry, so the page underneath
 * keeps rendering while the dialog is open.
 *
 * Opening one overlay from another (the account menu stays reachable) must not
 * stack them: the second link inherits the first one's background rather than
 * putting the first overlay behind the second. Pair it with `replace` so the
 * history entry is swapped too and closing still steps back to the origin.
 *
 * Moving between Settings' own tabs is the exception the `replace` there
 * handles: each tab replaces the last, so closing returns to the library rather
 * than walking back through every tab that was opened.
 */
export function overlayLinkState(location: Location): OverlayState {
  return {
    backgroundLocation: isOverlayPath(location.pathname)
      ? overlayBackgroundOf(location)
      : location,
  };
}
