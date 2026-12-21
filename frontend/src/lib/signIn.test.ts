import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { consumeSigningIn, lastProvider, loginUrl, markSigningIn, providerLoginUrl, rememberProvider, safeRedirect } from "./signIn";

describe("safeRedirect", () => {
  it("keeps same-site paths", () => {
    expect(safeRedirect("/share/abc?x=1")).toBe("/share/abc?x=1");
  });
  it.each(["//evil.com", "https://evil.com", "/\\evil.com", "library", "", null, undefined])(
    "drops %s",
    (p) => {
      expect(safeRedirect(p)).toBeUndefined();
    },
  );
  it.each(["/\t/evil.example", "/\n/evil.example", "/\r/evil.example", "/\u0000x", "\t//evil.example", "/x\\..\\..\\/evil"])(
    "drops a path the URL parser would rewrite: %j",
    (p) => {
      expect(safeRedirect(p)).toBeUndefined();
    },
  );
  it("drops the tab trick as it arrives from a query string", () => {
    const p = new URLSearchParams("redirect=/%09/evil.example").get("redirect");
    expect(safeRedirect(p)).toBeUndefined();
  });
  it("keeps a path that only mentions a scheme in its query", () => {
    expect(safeRedirect("/search?q=https://example.org")).toBe("/search?q=https://example.org");
  });
});

describe("sign-in links", () => {
  it("sends every generic login through the provider-neutral entry point", () => {
    expect(loginUrl()).toBe("/api/auth/login");
    expect(loginUrl({ redirect: "/share/t", invite: "tok" })).toBe("/api/auth/login?redirect=%2Fshare%2Ft&invite=tok");
  });
  it("drops an unsafe redirect rather than passing it on", () => {
    expect(loginUrl({ redirect: "https://evil.com" })).toBe("/api/auth/login");
  });
  it("builds per-provider links with the flow flags", () => {
    expect(providerLoginUrl("google")).toBe("/api/auth/google/login");
    expect(providerLoginUrl("github", { pending: true, redirect: "/library" })).toBe(
      "/api/auth/github/login?redirect=%2Flibrary&pending=1",
    );
    expect(providerLoginUrl("google", { link: true })).toBe("/api/auth/google/login?link=1");
  });
});

describe("last used provider", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("remembers the provider", () => {
    const store = new Map<string, string>();
    vi.stubGlobal("window", {
      localStorage: {
        getItem: (k: string) => store.get(k) ?? null,
        setItem: (k: string, v: string) => void store.set(k, v),
      },
    });
    expect(lastProvider()).toBeNull();
    rememberProvider("google");
    expect(lastProvider()).toBe("google");
  });

  it("ignores junk and unavailable storage", () => {
    vi.stubGlobal("window", {
      localStorage: {
        getItem: () => "myspace",
        setItem: () => {
          throw new Error("blocked");
        },
      },
    });
    expect(lastProvider()).toBeNull();
    expect(() => rememberProvider("github")).not.toThrow();
  });
});

describe("sign-in hand-off mark", () => {
  const store = new Map<string, string>();
  beforeEach(() => {
    store.clear();
    vi.stubGlobal("window", {
      sessionStorage: {
        getItem: (k: string) => store.get(k) ?? null,
        setItem: (k: string, v: string) => void store.set(k, v),
        removeItem: (k: string) => void store.delete(k),
      },
    });
  });
  afterEach(() => vi.unstubAllGlobals());

  it("is read once, on the return from the provider", () => {
    markSigningIn(1_000);
    expect(consumeSigningIn(60_000)).toBe(true);
    expect(consumeSigningIn(61_000)).toBe(false);
  });

  it("does not count a tab that came back long after", () => {
    markSigningIn(0);
    expect(consumeSigningIn(11 * 60_000)).toBe(false);
    expect(store.size).toBe(0);
  });

  it("is absent when no sign-in was started here", () => {
    expect(consumeSigningIn()).toBe(false);
  });
});
