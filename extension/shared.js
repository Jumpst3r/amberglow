// Helpers shared by the service worker (importScripts), the popup and the
// options page. Permission checks and requests must build the same pattern,
// so it is defined once, here.

// The URL in `raw` if it is one the extension may save from (HTTPS only:
// the extension never asks for access to plain-HTTP sites), or null.
function parseWebUrl(raw) {
  try {
    const u = new URL(raw);
    return u.protocol === "https:" ? u : null;
  } catch {
    return null;
  }
}

// The host-permission pattern that covers a URL (any port on that host).
function sitePattern(raw) {
  const u = parseWebUrl(raw);
  return u ? `${u.protocol}//${u.hostname}/*` : null;
}
