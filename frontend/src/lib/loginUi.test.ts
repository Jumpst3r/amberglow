import { describe, expect, it } from "vitest";
import { asInviteStatus, chooserCopy, inAppBrowser, orderProviders, signInError } from "./loginUi";

const UA = {
  safari:
    "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
  chromeAndroid:
    "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Mobile Safari/537.36",
  desktopChrome:
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36",
  instagram:
    "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 Instagram 355.0.0.0.0 (iPhone15,2; iOS 18_1; en_US)",
  facebook:
    "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 [FBAN/FBIOS;FBAV/480.0.0.0;FBBV/1]",
  linkedin:
    "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 [LinkedInApp]/9.30",
  androidWebView:
    "Mozilla/5.0 (Linux; Android 14; Pixel 8; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/130.0.0.0 Mobile Safari/537.36",
  slackDesktop:
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Slack/4.41.97 Chrome/128.0.0.0 Electron/32.0.0 Safari/537.36",
};

describe("inAppBrowser", () => {
  it("leaves real browsers alone", () => {
    expect(inAppBrowser(UA.safari)).toBeNull();
    expect(inAppBrowser(UA.chromeAndroid)).toBeNull();
    expect(inAppBrowser(UA.desktopChrome)).toBeNull();
  });

  it("names the app whose browser it is", () => {
    expect(inAppBrowser(UA.instagram)).toBe("Instagram");
    expect(inAppBrowser(UA.facebook)).toBe("Facebook");
    expect(inAppBrowser(UA.linkedin)).toBe("LinkedIn");
    expect(inAppBrowser(UA.slackDesktop)).toBe("Slack");
  });

  it("flags an unnamed Android WebView", () => {
    expect(inAppBrowser(UA.androidWebView)).toBe("an app");
  });
});

describe("orderProviders", () => {
  it("puts the last-used provider first", () => {
    expect(orderProviders(["google", "github"], "github")).toEqual(["github", "google"]);
  });

  it("keeps the order when nothing, or an unconfigured provider, was last used", () => {
    expect(orderProviders(["google", "github"], null)).toEqual(["google", "github"]);
    expect(orderProviders(["github"], "google")).toEqual(["github"]);
  });
});

describe("asInviteStatus", () => {
  it("accepts the known answers and treats anything else as none", () => {
    expect(asInviteStatus("live")).toBe("live");
    expect(asInviteStatus("expired")).toBe("expired");
    expect(asInviteStatus("bogus")).toBe("none");
    expect(asInviteStatus(undefined)).toBe("none");
  });
});

describe("signInError", () => {
  it("gives generic advice for a failed sign-in in a real browser", () => {
    expect(signInError("auth_failed", false)).toEqual({ title: "Sign-in didn’t complete", body: "Please try again." });
    expect(signInError("whatever", false).body).toBe("Please try again.");
  });

  it("suggests the default browser only inside an app's browser", () => {
    expect(signInError("auth_failed", true).body).toMatch(/default browser/);
    expect(signInError("unknown_code", true).body).toMatch(/default browser/);
  });

  it("keeps the specific explanations as they are", () => {
    expect(signInError("cancelled", true).title).toBe("Sign-in was cancelled");
    expect(signInError("signup_limited", false).body).not.toMatch(/default browser/);
    expect(signInError("toString", false).title).toBe("Sign-in didn’t complete");
  });
});

describe("chooserCopy", () => {
  const base = {
    inviteStatus: "none" as const,
    signupMode: "open" as const,
    signupIntent: false,
    returning: false,
    names: "GitHub or Google",
  };

  it("says sign in without a sign-up intent", () => {
    expect(chooserCopy(base)).toEqual({ title: "Sign in", body: "Continue with GitHub or Google.", existingHint: false });
    expect(chooserCopy({ ...base, signupMode: "approval" }).title).toBe("Sign in or request access");
  });

  it("greets a new account from a sign-up button, with the deployment's note", () => {
    expect(chooserCopy({ ...base, signupIntent: true, signupNote: "Free during the beta." })).toEqual({
      title: "Create your account",
      body: "Continue with GitHub or Google to create your account. Free during the beta.",
      existingHint: true,
    });
  });

  it("asks for access under approval signup, keeping the approval note", () => {
    const c = chooserCopy({ ...base, signupMode: "approval", signupIntent: true, approvalNote: "Reviewed weekly." });
    expect(c.title).toBe("Request access");
    expect(c.body).toBe("Continue with GitHub or Google to create your account. Reviewed weekly.");
  });

  it("keeps sign-in wording for a browser that has signed in before", () => {
    expect(chooserCopy({ ...base, signupIntent: true, returning: true }).title).toBe("Sign in");
  });

  it("keeps sign-in wording where a stranger cannot sign up", () => {
    expect(chooserCopy({ ...base, signupMode: "invite", signupIntent: true }).title).toBe("Sign in");
    expect(chooserCopy({ ...base, inviteStatus: "expired", signupIntent: true }).title).toBe("Sign in");
  });

  it("lets a live invite win", () => {
    expect(chooserCopy({ ...base, inviteStatus: "live", signupIntent: true }).title).toBe("You’re invited");
  });
});
