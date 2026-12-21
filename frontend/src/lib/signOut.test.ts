// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";

const clearListCache = vi.fn(() => Promise.resolve());
vi.mock("./listCache", () => ({ clearListCache: () => clearListCache() }));

import { SIGN_OUT_URL, signOut } from "./signOut";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("signOut", () => {
  it("clears the cached lists, POSTs the sign-out and leaves the app", async () => {
    const fetchMock = vi.fn(() => Promise.resolve(new Response(null, { status: 204 })));
    vi.stubGlobal("fetch", fetchMock);
    const assign = vi.fn();
    vi.stubGlobal("location", { ...window.location, assign });

    await signOut();

    expect(clearListCache).toHaveBeenCalled();
    expect(fetchMock).toHaveBeenCalledWith(SIGN_OUT_URL, expect.objectContaining({ method: "POST", credentials: "include" }));
    expect(assign).toHaveBeenCalledWith("/");
  });

  it("still leaves the app when the request fails", async () => {
    vi.stubGlobal("fetch", vi.fn(() => Promise.reject(new TypeError("offline"))));
    const assign = vi.fn();
    vi.stubGlobal("location", { ...window.location, assign });

    await signOut();

    expect(assign).toHaveBeenCalledWith("/");
  });
});
