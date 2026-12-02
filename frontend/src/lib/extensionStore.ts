/** The published Amberglow Importer listing on the Chrome Web Store. It also
 *  installs in Edge, Brave and other Chromium browsers. */
export const CHROME_WEB_STORE_URL =
  "https://chromewebstore.google.com/detail/techno-rag-importer/nbjbifokonhnlkhomcgfolpkepiaefjo";

/** The Mozilla-signed, self-distributed Firefox build (desktop, Firefox 140+).
 *  Served by this site; installed copies update from updates.json beside it.
 *  Released with extension/tools/release_firefox.py. */
export const FIREFOX_XPI_URL = "/downloads/firefox/amberglow-importer.xpi";

/** Whether this browser is Firefox, to lead with its install link. */
export function isFirefox(ua: string = typeof navigator === "undefined" ? "" : navigator.userAgent): boolean {
  return /\bFirefox\//.test(ua) && !/\bSeamonkey\//i.test(ua);
}
