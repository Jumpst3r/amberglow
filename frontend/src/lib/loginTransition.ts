import { flushSync } from "react-dom";

/**
 * The step from a public page (a landing page, a shared conversation) to the
 * sign-in page, as one motion instead of a page load: the page cross-fades
 * into the sign-in page and the brand glyph in its header grows into the
 * sign-in page's logo (styles in components/LoginPage.css, html.vt-login).
 *
 * Sign-in links keep their /api/auth/login href, so a new tab, a
 * copied link or a visit without JavaScript still goes through the server.
 */

type ViewTransition = { finished: Promise<void> };
type VTDocument = Document & { startViewTransition?: (cb: () => Promise<void> | void) => ViewTransition };

/** The images the sign-in page paints behind its card, for this theme and
 *  screen. Mirrors the media queries in LoginPage.css. */
function backdropUrls(): string[] {
  const dark = document.documentElement.classList.contains("theme-dark");
  const phone = typeof window.matchMedia === "function"
    && window.matchMedia("(max-width: 767.98px), (max-height: 500px) and (pointer: coarse)").matches;
  const theme = dark ? "dark" : "light";
  return [phone ? `/screenshots/login/phone-library-${theme}.webp` : `/screenshots/login/library-${theme}.webp`];
}

let preloaded = false;

/** Fetch the sign-in page's code and backdrop ahead of the click. */
export function preloadLogin(): void {
  if (preloaded) return;
  preloaded = true;
  void import("../components/LoginPage").catch(() => {
    preloaded = false;
  });
  for (const url of backdropUrls()) {
    const img = new Image();
    img.decoding = "async";
    img.src = url;
  }
}

function prefersLessMotion(): boolean {
  return typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

/** Resolve once `selector` is in the document, or after `timeout` ms. */
function whenRendered(selector: string, timeout: number): Promise<void> {
  return new Promise((resolve) => {
    if (document.querySelector(selector)) return resolve();
    const done = () => {
      observer.disconnect();
      clearTimeout(timer);
      resolve();
    };
    const observer = new MutationObserver(() => {
      if (document.querySelector(selector)) done();
    });
    observer.observe(document.body, { childList: true, subtree: true });
    const timer = setTimeout(done, timeout);
  });
}

/** Go to `to` (the sign-in page) with the landing-to-sign-in transition where
 *  the browser has the View Transitions API and the reader has not asked for
 *  less motion; otherwise just go. */
export function navigateToLogin(navigate: (to: string) => void, to = "/login"): void {
  const doc = document as VTDocument;
  if (!doc.startViewTransition || prefersLessMotion()) {
    navigate(to);
    return;
  }
  const root = document.documentElement;
  root.classList.add("vt-login");
  // The page is frozen on its old frame until the update resolves, so wait
  // for the sign-in card itself rather than snapshotting a loading fallback.
  // The cap keeps a slow chunk from holding the old page up for long.
  const t = doc.startViewTransition(async () => {
    flushSync(() => navigate(to));
    await whenRendered(".login-page .auth-card", 900);
  });
  t.finished.finally(() => {
    // html.vt-login holds the card's entrance animation off. Dropping the
    // class would hand the animation back to a card that is already on
    // screen and replay it from opacity 0, a blink at the very end, so the
    // cards it covered keep "none" on their own.
    document.querySelectorAll<HTMLElement>(".login-page .auth-card").forEach((card) => {
      card.style.animation = "none";
    });
    root.classList.remove("vt-login");
  });
}
