import { describe, expect, it } from "vitest";
import { asInviteStatus, inAppBrowser, orderProviders, signInError } from "./loginUi";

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
