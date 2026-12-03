import { hosted } from "../ext";

/**
 * Profile pictures go through the app's own /api/avatar proxy, so a viewer's
 * browser never fetches them from the sign-in provider (which would hand it
 * the viewer's IP address). Only the deployment's avatar hosts are proxied
 * (ext.tsx: avatarHosts).
 */
export function avatarSrc(url: string | null | undefined): string | undefined {
  if (!url) return undefined;
  let parsed: URL;
  try {
    parsed = new URL(url, window.location.origin);
  } catch {
    return undefined;
  }
  if (parsed.origin === window.location.origin || parsed.protocol === "data:") return url;
  const size = parsed.protocol === "https:" ? hosted.avatarHosts?.[parsed.hostname] : undefined;
  if (size) {
    return `/api/avatar?src=${encodeURIComponent(size(new URL(parsed.href), AVATAR_PX).href)}`;
  }
  // Any other host is not one we proxy, and the CSP would refuse it anyway.
  return undefined;
}

/** Largest avatar the app shows (the settings page), at 2x density. */
const AVATAR_PX = 160;
