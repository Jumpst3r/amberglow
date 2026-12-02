/**
 * Sends browser errors to the backend (POST /api/client-errors), where they
 * land in the same log stream as the API records, carrying the reader's
 * user_ref and, when one failed shortly before, the X-Request-ID of the API
 * call that probably caused them.
 *
 * Reporting is best-effort and quiet: it never throws, never retries, sends
 * the same error at most once a minute and at most MAX_PER_PAGE reports per
 * page load, so a render loop cannot flood the endpoint.
 */

export type ClientErrorKind = "render" | "error" | "unhandledrejection";

export interface ClientErrorReport {
  kind: ClientErrorKind;
  message: string;
  stack?: string;
  component_stack?: string;
  boundary?: string;
  page: string;
  release: string;
  request_id?: string;
}

/** The last API response that came back 5xx, recorded by authFetch. */
export interface ServerErrorRef {
  requestId: string;
  status: number;
  at: number;
}

const MAX_PER_PAGE = 10;
const DEDUPE_MS = 60_000;
/** How long a failed API call stays "recent" enough to attach to an error. */
const RECENT_SERVER_ERROR_MS = 60_000;

let lastServerError: ServerErrorRef | null = null;
let sentThisPage = 0;
const lastSent = new Map<string, number>();

/** Records the request id of a failed API response (5xx). */
export function noteServerError(requestId: string | null, status: number, now = Date.now()): void {
  if (!requestId) return;
  lastServerError = { requestId, status, at: now };
}

/**
 * The request id of an API failure in the last minute, if any: what support
 * needs to find the server side of "something went wrong".
 */
export function recentServerErrorRef(now = Date.now()): ServerErrorRef | null {
  if (!lastServerError || now - lastServerError.at > RECENT_SERVER_ERROR_MS) return null;
  return lastServerError;
}

function release(): string {
  return import.meta.env.VITE_APP_RELEASE || import.meta.env.MODE || "unknown";
}

function currentPage(): string {
  // Path only: the query string can hold a search, the hash a highlight.
  return typeof location === "undefined" ? "-" : location.pathname;
}

/** Normalises anything thrown into a message and stack. */
export function describeError(err: unknown): { message: string; stack?: string } {
  if (err instanceof Error) return { message: `${err.name}: ${err.message}`, stack: err.stack };
  if (typeof err === "string") return { message: err };
  try {
    return { message: JSON.stringify(err) ?? String(err) };
  } catch {
    return { message: String(err) };
  }
}

export function buildReport(
  kind: ClientErrorKind,
  err: unknown,
  extra: { componentStack?: string; boundary?: string } = {},
  now = Date.now(),
): ClientErrorReport {
  const { message, stack } = describeError(err);
  const ref = recentServerErrorRef(now);
  return {
    kind,
    message: message.slice(0, 1000),
    stack: stack?.slice(0, 4000),
    component_stack: extra.componentStack?.slice(0, 4000),
    boundary: extra.boundary,
    page: currentPage(),
    release: release(),
    request_id: ref?.requestId,
  };
}

/** Rate limiting and de-duplication; exported for tests. */
export function shouldSend(report: ClientErrorReport, now = Date.now()): boolean {
  if (sentThisPage >= MAX_PER_PAGE) return false;
  const key = `${report.kind}|${report.message}`;
  const prev = lastSent.get(key);
  if (prev !== undefined && now - prev < DEDUPE_MS) return false;
  lastSent.set(key, now);
  sentThisPage++;
  return true;
}

/** Test hook. */
export function resetErrorReportingForTests(): void {
  lastServerError = null;
  sentThisPage = 0;
  lastSent.clear();
}

export function reportClientError(
  kind: ClientErrorKind,
  err: unknown,
  extra: { componentStack?: string; boundary?: string } = {},
): void {
  try {
    const report = buildReport(kind, err, extra);
    if (!shouldSend(report)) return;
    // keepalive lets the report survive a navigation the error triggered.
    // Deliberately plain fetch, not authFetch: a 401 here must not pop the
    // session-expired modal.
    void fetch("/api/client-errors", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(report),
      credentials: "same-origin",
      keepalive: true,
    }).catch(() => {});
  } catch {
    // Reporting must never be the second error.
  }
}

let installed = false;

/** Reports uncaught errors and unhandled promise rejections. Idempotent. */
export function installGlobalErrorReporting(): void {
  if (installed || typeof window === "undefined") return;
  installed = true;
  window.addEventListener("error", (ev) => {
    // Resource load failures (img/script) have no error object and are noise.
    if (!ev.error && !ev.message) return;
    reportClientError("error", ev.error ?? ev.message);
  });
  window.addEventListener("unhandledrejection", (ev) => {
    // Aborted fetches are routine (navigation, cancelled searches).
    const reason = ev.reason as { name?: string } | undefined;
    if (reason && reason.name === "AbortError") return;
    reportClientError("unhandledrejection", ev.reason);
  });
}
