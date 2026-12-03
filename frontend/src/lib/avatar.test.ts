// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { avatarSrc } from "./avatar";

describe("avatarSrc", () => {
  it("keeps same-origin and data URLs", () => {
    expect(avatarSrc("/api/me/avatar.png")).toBe("/api/me/avatar.png");
    expect(avatarSrc("data:image/png;base64,AAAA")).toBe("data:image/png;base64,AAAA");
  });

  it("shows nothing from a host the deployment does not proxy", () => {
    expect(avatarSrc("https://example.com/a.png")).toBeUndefined();
    expect(avatarSrc(null)).toBeUndefined();
    expect(avatarSrc("")).toBeUndefined();
  });
});
