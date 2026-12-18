import { clearListCache } from "./listCache";

/** The server's sign-out endpoint. Sign-out links point here: a GET only
 *  shows a page with a sign-out button (opened in a new tab, or before the
 *  app has loaded), and the app turns a click on one into signOut(). */
export const SIGN_OUT_URL = "/api/auth/logout";

/**
 * Signs this browser out: clears the lists kept between visits, so they do
 * not outlive the session on a shared machine, asks the server to clear the
 * session cookie (a POST, so a stray GET such as an image in a shared answer
 * cannot sign anyone out), then reloads the app at its start page.
 */
export async function signOut(): Promise<void> {
  await clearListCache().catch(() => {});
  try {
    await fetch(SIGN_OUT_URL, { method: "POST", credentials: "include" });
  } catch {
    // Offline: the page below still leaves the app; the cookie expires on
    // its own.
  }
  window.location.assign("/");
}
