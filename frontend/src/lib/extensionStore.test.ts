import { describe, expect, it } from "vitest";
import { isFirefox } from "./extensionStore";

describe("isFirefox", () => {
  it("recognises desktop Firefox", () => {
    expect(isFirefox("Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0")).toBe(true);
  });
  it("does not take Chromium browsers for Firefox", () => {
    expect(isFirefox("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36")).toBe(false);
    expect(isFirefox("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36 Edg/142.0.0.0")).toBe(false);
  });
});
