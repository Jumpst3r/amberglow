import type { SignInProvider } from "./signIn";

/**
 * The built-in browsers of apps that open links without leaving the app.
 * Google refuses to sign anyone in from most of them ("disallowed_useragent")
 * and GitHub's session cookies rarely survive them, so the sign-in page warns
 * before a click rather than after a failed round trip. Order matters: the
 * Facebook pattern also matches inside Messenger and Instagram on some builds,
 * so the more specific apps are tried first.
 */
const IN_APP: Array<[RegExp, string]> = [
  [/\bInstagram\b/i, "Instagram"],
  [/\bFB_IAB\b|\bFBAN\/|\bFBAV\//, "Facebook"],
  [/\bLinkedInApp\b/i, "LinkedIn"],
  [/\bSnapchat\b/i, "Snapchat"],
  [/\bmusical_ly\b|\bBytedanceWebview\b|\bTikTok\b/i, "TikTok"],
  [/\bTwitter(?:Android)?\b/i, "X"],
  [/\bMicroMessenger\b/i, "WeChat"],
  [/\bLine\/\d/, "LINE"],
  [/\bSlack\b/i, "Slack"],
  [/\bDiscord\b/i, "Discord"],
  [/\bTelegram\b/i, "Telegram"],
];

/** The app whose built-in browser this is, "an app" for an unnamed Android
 *  WebView, or null for a real browser. */
export function inAppBrowser(userAgent: string): string | null {
  for (const [pattern, name] of IN_APP) {
    if (pattern.test(userAgent)) return name;
  }
  // Android marks an embedded WebView with "; wv)" in its platform section.
  if (/Android/.test(userAgent) && /;\s*wv\)/.test(userAgent)) return "an app";
  return null;
}

/** The providers with the one this browser last used first, so the likely
 *  choice is also the first one reached, by eye and by Tab. */
export function orderProviders(providers: SignInProvider[], last: SignInProvider | null): SignInProvider[] {
  if (!last || !providers.includes(last)) return providers;
  return [last, ...providers.filter((p) => p !== last)];
}

/** What the invite on a sign-in link will do, as /api/auth/invite-status
 *  answers it. */
export type InviteStatus = "live" | "expired" | "none";

export function asInviteStatus(value: unknown): InviteStatus {
  return value === "live" || value === "expired" ? value : "none";
}
