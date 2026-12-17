import { hosted } from "../ext";
import { defaultBugReportUrl } from "./bugReport";

/** The deployment's bug report link, or null when it has none. Apart from
 *  bugReport.ts so a deployment can build its URL without importing ext. */
export function bugReportUrl(): string | null {
  if (hosted.bugReportUrl === null) return null;
  return (hosted.bugReportUrl ?? defaultBugReportUrl)();
}
