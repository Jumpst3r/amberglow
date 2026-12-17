/**
 * Sign-in links and the "last used" provider hint.
 *
 * Every "Log in" link in the app goes through the provider-neutral
 * /api/auth/login, which always forwards to the /login page, keeping
 * `redirect` and `invite`.
 * The /login page links to /api/auth/<provider>/login itself.
 */

export type SignInProvider = "google" | "github" | "oidc";

/** Button names. The OpenID Connect provider's is set by the server
 *  (OIDC_NAME), through setProviderLabels. */
export const PROVIDER_LABEL: Record<SignInProvider, string> = {
  google: "Google",
  github: "GitHub",
  oidc: "Single sign-on",
};

/** Adopts the button names /api/auth/providers sends. */
export function setProviderLabels(labels: Record<string, string> | undefined): void {
  for (const [k, v] of Object.entries(labels ?? {})) {
    if (isSignInProvider(k) && typeof v === "string" && v.trim()) PROVIDER_LABEL[k] = v.trim();
  }
}

export function isSignInProvider(p: unknown): p is SignInProvider {
  return p === "google" || p === "github" || p === "oidc";
}

// Tabs and line breaks are dropped by the URL parser ("/\t/host" reads as
// "//host"), and a backslash reads as a slash; neither belongs in a path.
// eslint-disable-next-line no-control-regex
const UNSAFE_REDIRECT_CHARS = /[\u0000-\u001f\u007f\\]/;

/** Only same-site paths are carried through sign-in, as the server enforces. */
export function safeRedirect(path: string | null | undefined): string | undefined {
  if (!path || UNSAFE_REDIRECT_CHARS.test(path) || !path.startsWith("/") || path.startsWith("//")) {
    return undefined;
  }
  const origin = typeof window !== "undefined" && window.location?.origin && window.location.origin !== "null"
    ? window.location.origin
    : "http://localhost";
  let url: URL;
  try {
    url = new URL(path, origin);
  } catch {
    return undefined;
  }
  if (url.origin !== origin || !url.pathname.startsWith("/") || url.pathname.startsWith("//")) {
    return undefined;
  }
  return path;
}

interface LoginParams {
  redirect?: string | null;
  invite?: string | null;
}

function query(params: Record<string, string | null | undefined>): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v) q.set(k, v);
  }
  const s = q.toString();
  return s ? `?${s}` : "";
}

/** The provider-neutral sign-in entry point. */
export function loginUrl({ redirect, invite }: LoginParams = {}): string {
  return `/api/auth/login${query({ redirect: safeRedirect(redirect), invite })}`;
}

/** Start sign-in with one provider. */
export function providerLoginUrl(
  provider: SignInProvider,
  { redirect, invite, pending, link }: LoginParams & { pending?: boolean; link?: boolean } = {},
): string {
  return `/api/auth/${provider}/login${query({
    redirect: safeRedirect(redirect),
    invite,
    pending: pending ? "1" : undefined,
    link: link ? "1" : undefined,
  })}`;
}

const LAST_PROVIDER_KEY = "techno-rag:last-sign-in-provider";

/** The provider this browser last signed in with, if remembered. */
export function lastProvider(): SignInProvider | null {
  try {
    const v = window.localStorage.getItem(LAST_PROVIDER_KEY);
    return isSignInProvider(v) ? v : null;
  } catch {
    return null;
  }
}

/** Remember the provider so the sign-in page can point it out next time:
 *  the cheapest guard against creating a second account by accident. */
export function rememberProvider(provider: SignInProvider): void {
  try {
    window.localStorage.setItem(LAST_PROVIDER_KEY, provider);
  } catch {
    // Storage unavailable (private window): the hint is a convenience only.
  }
}

const SIGNING_IN_KEY = "techno-rag:signing-in";
/** How long a trip to the provider and back may take and still count as the
 *  same sign-in. Longer than that, the tab was left and came back cold. */
const SIGNING_IN_TTL_MS = 10 * 60_000;

/** Note that this tab is leaving for the provider's sign-in page, so the app
 *  can pick the motion up where the sign-in page left off when it returns
 *  (components/ArrivalVeil). Per tab: sessionStorage survives the round trip
 *  and nothing else. Also read by public/theme-init.js. */
export function markSigningIn(now: number = Date.now()): void {
  try {
    window.sessionStorage.setItem(SIGNING_IN_KEY, String(now));
  } catch {
    // Storage blocked: the app simply opens without the hand-off.
  }
}

/** Whether this page load is the return from a sign-in started in this tab.
 *  Reads the mark once and clears it, so a later reload opens plainly. */
export function consumeSigningIn(now: number = Date.now()): boolean {
  try {
    const raw = window.sessionStorage.getItem(SIGNING_IN_KEY);
    if (raw === null) return false;
    window.sessionStorage.removeItem(SIGNING_IN_KEY);
    const at = Number(raw);
    return Number.isFinite(at) && now - at >= 0 && now - at < SIGNING_IN_TTL_MS;
  } catch {
    return false;
  }
}
