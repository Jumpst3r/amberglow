/** The published Amberglow Importer listing on the Chrome Web Store. It also
 *  installs in Edge, Brave and other Chromium browsers. */
export const CHROME_WEB_STORE_URL =
  "https://chromewebstore.google.com/detail/techno-rag-importer/nbjbifokonhnlkhomcgfolpkepiaefjo";

/** Whether this browser is Firefox, to lead with its install link. */
export function isFirefox(ua: string = typeof navigator === "undefined" ? "" : navigator.userAgent): boolean {
  return /\bFirefox\//.test(ua) && !/\bSeamonkey\//i.test(ua);
}
