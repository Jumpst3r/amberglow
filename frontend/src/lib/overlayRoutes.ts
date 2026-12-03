import type { Location } from "react-router-dom";

/**
 * Routes that open as a modal overlay over the app on a desktop viewport.
 *
 * These are things people do while working in their library (generate a
 * token, copy a command, change a preference), and a separate page would cost
 * them their place. On a phone they stay routed pages.
 *
 * Settings is a route rather than component state so it can be linked to,
 * deep-linked to a tab, and dismissed with the browser's own back.
 *
 * Legal pages open as overlays for a signed-in reader so they do not replace
 * the library; signed out they are ordinary pages. A deployment adds its own
 * (Terms, Privacy Policy) with addOverlayPaths.
 */
const OVERLAY_PATHS = ["/mcp", "/extension", "/settings", "/licenses"];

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
interface OverlayState {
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
