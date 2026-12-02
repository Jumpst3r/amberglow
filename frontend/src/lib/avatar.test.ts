// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { avatarSrc, sized } from "./avatar";

describe("avatar sizing", () => {
  it("asks GitHub for a sized picture and keeps its other params", () => {
    expect(sized(new URL("https://avatars.githubusercontent.com/u/1?v=4")).href)
      .toBe("https://avatars.githubusercontent.com/u/1?v=4&s=160");
  });

  it("replaces Google's size option, or adds one", () => {
    expect(sized(new URL("https://lh3.googleusercontent.com/a/ABC=s96-c")).href)
      .toBe("https://lh3.googleusercontent.com/a/ABC=s160-c");
    expect(sized(new URL("https://lh3.googleusercontent.com/a/ABC")).href)
      .toBe("https://lh3.googleusercontent.com/a/ABC=s160-c");
  });

  it("routes provider avatars through the proxy, sized", () => {
    expect(avatarSrc("https://avatars.githubusercontent.com/u/1?v=4"))
      .toBe(`/api/avatar?src=${encodeURIComponent("https://avatars.githubusercontent.com/u/1?v=4&s=160")}`);
    expect(avatarSrc("https://example.com/a.png")).toBeUndefined();
  });
});
