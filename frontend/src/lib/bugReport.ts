/**
 * Where "Report a bug" goes: a GitHub issue form, with the reader's browser
 * filled in so the report starts with it. Nothing else of the account goes
 * into the link; the form says what not to paste.
 */

/** The open-source repository's issue tracker. */
export const CORE_REPO = "https://github.com/Jumpst3r/amberglow";

/** "Firefox 133 on Linux", from a user-agent string; "" when unrecognised. */
export function describeBrowser(ua: string = typeof navigator === "undefined" ? "" : navigator.userAgent): string {
  const match = (re: RegExp) => ua.match(re)?.[1];
  const major = (v: string | undefined) => v?.split(".")[0];
  let browser = "";
  if (match(/Edg(?:A|iOS)?\/([\d.]+)/)) browser = `Edge ${major(match(/Edg(?:A|iOS)?\/([\d.]+)/))}`;
  else if (match(/OPR\/([\d.]+)/)) browser = `Opera ${major(match(/OPR\/([\d.]+)/))}`;
  else if (match(/(?:Firefox|FxiOS)\/([\d.]+)/)) browser = `Firefox ${major(match(/(?:Firefox|FxiOS)\/([\d.]+)/))}`;
  else if (match(/(?:Chrome|CriOS)\/([\d.]+)/)) browser = `Chrome ${major(match(/(?:Chrome|CriOS)\/([\d.]+)/))}`;
  else if (/Safari\//.test(ua) && match(/Version\/([\d.]+)/)) browser = `Safari ${major(match(/Version\/([\d.]+)/))}`;
  const os = /iPhone|iPad|iPod/.test(ua) ? "iOS"
    : /Android/.test(ua) ? "Android"
    : /Windows/.test(ua) ? "Windows"
    : /Mac OS X|Macintosh/.test(ua) ? "macOS"
    : /CrOS/.test(ua) ? "ChromeOS"
    : /Linux/.test(ua) ? "Linux"
    : "";
  return [browser, os].filter(Boolean).join(" on ");
}

/** A new issue from one of a repository's issue forms, browser filled in. */
export function githubIssueUrl(template: string, repo: string = CORE_REPO): string {
  const params = new URLSearchParams({ template });
  const browser = describeBrowser();
  if (browser) params.set("browser", browser);
  return `${repo}/issues/new?${params}`;
}

/** The core's own target: the form for a self-hosted instance. */
export const defaultBugReportUrl = (): string => githubIssueUrl("2-bug-self-hosted.yml");
