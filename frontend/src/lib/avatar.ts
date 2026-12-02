/**
 * Profile pictures go through the app's own /api/avatar proxy, so a viewer's
 * browser never fetches them from GitHub or Google (which would hand those
 * services the viewer's IP address). The Privacy Policy relies on this.
 */
const PROXIED_HOSTS = new Set(["avatars.githubusercontent.com", "lh3.googleusercontent.com"]);

export function avatarSrc(url: string | null | undefined): string | undefined {
  if (!url) return undefined;
  let parsed: URL;
  try {
    parsed = new URL(url, window.location.origin);
  } catch {
    return undefined;
  }
  if (parsed.origin === window.location.origin || parsed.protocol === "data:") return url;
  if (parsed.protocol === "https:" && PROXIED_HOSTS.has(parsed.hostname)) {
    return `/api/avatar?src=${encodeURIComponent(sized(parsed).href)}`;
  }
  // Any other host is not one we proxy, and the CSP would refuse it anyway.
  return undefined;
}

/** Largest avatar the app shows (the settings page), at 2x density. */
const AVATAR_PX = 160;

/**
 * Ask the provider for a picture the size the app shows. Unsized, GitHub sends
 * the original upload (385KB for a 28px sidebar slot); both hosts resize on
 * request. Exported for tests.
 */
export function sized(url: URL): URL {
  const out = new URL(url.href);
  if (out.hostname === "avatars.githubusercontent.com") {
    out.searchParams.set("s", String(AVATAR_PX));
  } else if (out.hostname === "lh3.googleusercontent.com") {
    // Google's options ride the end of the path: ".../photo=s96-c".
    const eq = out.pathname.lastIndexOf("=");
    const base = eq >= 0 ? out.pathname.slice(0, eq) : out.pathname;
    out.pathname = `${base}=s${AVATAR_PX}-c`;
  }
  return out;
}
