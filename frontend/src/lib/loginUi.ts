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

/** The sign-in page's heading and lead, and whether to add that the same
 *  buttons sign an existing account in. */
export interface ChooserCopy {
  title: string;
  body: string;
  existingHint: boolean;
}

/**
 * What the sign-in page says. It is one page for new and returning people,
 * but a link from a sign-up button (`?intent=signup`) speaks to someone
 * creating an account, unless this browser has signed in before (it most
 * likely has one) or a stranger cannot sign up here: invite-only without a
 * live invite, or an invite that has expired.
 */
export function chooserCopy(o: {
  inviteStatus: InviteStatus;
  signupMode: "approval" | "invite" | "open";
  signupIntent: boolean;
  returning: boolean;
  /** The providers, as "GitHub or Google". */
  names: string;
  approvalNote?: string;
  signupNote?: string;
}): ChooserCopy {
  if (o.inviteStatus === "live") {
    return {
      title: "You’re invited",
      body: `Your invite skips the review: you’re in as soon as you sign in with ${o.names}.`,
      existingHint: false,
    };
  }
  const approvalNote = o.approvalNote ?? "New accounts are reviewed by an administrator before they can be used.";
  const signingUp =
    o.signupIntent && !o.returning && o.signupMode !== "invite" && o.inviteStatus !== "expired";
  if (signingUp) {
    const notes = [o.signupMode === "approval" ? approvalNote : null, o.signupNote ?? null].filter(Boolean);
    return {
      title: o.signupMode === "approval" ? "Request access" : "Create your account",
      body: [`Continue with ${o.names} to create your account.`, ...notes].join(" "),
      existingHint: true,
    };
  }
  const note =
    o.signupMode === "approval" ? approvalNote : o.signupMode === "invite" ? "New accounts need an invite link from an administrator." : null;
  return {
    title: o.signupMode === "approval" ? "Sign in or request access" : "Sign in",
    body: [`Continue with ${o.names}.`, note].filter(Boolean).join(" "),
    existingHint: false,
  };
}

const SIGN_IN_ERRORS: Record<string, { title: string; body: string }> = {
  auth_failed: {
    title: "Sign-in didn’t complete",
    body: "Please try again.",
  },
  cancelled: {
    title: "Sign-in was cancelled",
    body: "Nothing was shared. Choose a sign-in method to try again.",
  },
  // backend/auth/oauth.go: SIGNUP_DAILY_LIMIT_PER_IP new accounts from this
  // address today already. Signing in to an existing account still works.
  signup_limited: {
    title: "Too many new accounts from this network today",
    body: "To keep sign-ups fair, only a few new accounts can be created from one network each day. Try again tomorrow, or from another network. If you already have an account, sign in with the method you used before.",
  },
  // backend/auth/oauth.go: an older account carries this username, but
  // nothing on record shows it belongs to the account that just signed in.
  account_unverified: {
    title: "We couldn’t confirm this account is yours",
    body: "An older account uses this username, and we can’t confirm it belongs to the account you signed in with. Ask the administrator to restore your access.",
  },
};

/** The title and explanation for the `?error=` a failed sign-in returns
 *  with; an unknown code reads as a sign-in that did not complete. Advice to
 *  switch browsers is only given inside an app's built-in browser, where it
 *  is the likely cause: anywhere else it sends people on a useless detour. */
export function signInError(code: string, inApp: boolean): { title: string; body: string } {
  const known = Object.prototype.hasOwnProperty.call(SIGN_IN_ERRORS, code);
  const err = known ? SIGN_IN_ERRORS[code] : SIGN_IN_ERRORS.auth_failed;
  if (inApp && err === SIGN_IN_ERRORS.auth_failed) {
    return { ...err, body: "Open this page in your default browser and try again." };
  }
  return err;
}
