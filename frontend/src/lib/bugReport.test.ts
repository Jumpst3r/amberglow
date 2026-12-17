import { describe, expect, it } from "vitest";
import { describeBrowser, githubIssueUrl } from "./bugReport";

describe("describeBrowser", () => {
  it.each([
    ["Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Firefox 133 on Linux"],
    ["Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome 131 on Windows"],
    ["Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.2903.70", "Edge 131 on Windows"],
    ["Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.2 Safari/605.1.15", "Safari 18 on macOS"],
    ["Mozilla/5.0 (iPhone; CPU iPhone OS 18_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.2 Mobile/15E148 Safari/604.1", "Safari 18 on iOS"],
    ["Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36", "Chrome 131 on Android"],
    ["curl/8.0", ""],
  ])("%s", (ua, want) => {
    expect(describeBrowser(ua)).toBe(want);
  });
});

describe("githubIssueUrl", () => {
  it("opens the named form on the core repository", () => {
    const url = new URL(githubIssueUrl("1-bug-hosted.yml"));
    expect(url.origin + url.pathname).toBe("https://github.com/Jumpst3r/amberglow/issues/new");
    expect(url.searchParams.get("template")).toBe("1-bug-hosted.yml");
  });
});
