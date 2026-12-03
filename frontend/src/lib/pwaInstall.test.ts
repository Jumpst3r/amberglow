import { describe, expect, it } from "vitest";
import { isIosSafari } from "./pwaInstall";

const IPHONE_SAFARI = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1";
const IPHONE_CHROME = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/120.0 Mobile/15E148 Safari/604.1";
const IPAD_SAFARI = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15";
const ANDROID_CHROME = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36";

describe("isIosSafari", () => {
  it("accepts iPhone Safari", () => expect(isIosSafari(IPHONE_SAFARI, 5)).toBe(true));
  it("accepts iPadOS Safari, which reports as a Mac with touch", () => expect(isIosSafari(IPAD_SAFARI, 5)).toBe(true));
  it("rejects a desktop Mac", () => expect(isIosSafari(IPAD_SAFARI, 0)).toBe(false));
  it("rejects Chrome on iOS", () => expect(isIosSafari(IPHONE_CHROME, 5)).toBe(false));
  it("rejects Android", () => expect(isIosSafari(ANDROID_CHROME, 5)).toBe(false));
});
