import { describe, expect, it } from "vitest";
import { sidebarOrigin } from "./gdocs";

describe("sidebarOrigin", () => {
  it("accepts the Apps Script sandbox origin", () => {
    expect(sidebarOrigin("https://n-abc123-0lu-script.googleusercontent.com/userCodeAppPanel")).toBe(
      "https://n-abc123-0lu-script.googleusercontent.com",
    );
  });

  it("prefers the ancestor origin the browser reports", () => {
    expect(sidebarOrigin("", ["https://n-x-script.googleusercontent.com"])).toBe("https://n-x-script.googleusercontent.com");
  });

  it("refuses any other framer", () => {
    expect(sidebarOrigin("https://evil.example/googleusercontent.com")).toBeNull();
    expect(sidebarOrigin("https://googleusercontent.com.evil.example/")).toBeNull();
    expect(sidebarOrigin("http://n-x-script.googleusercontent.com/")).toBeNull();
    expect(sidebarOrigin("")).toBeNull();
  });
});
