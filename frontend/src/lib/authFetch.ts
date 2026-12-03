import { noteServerError } from "./errorReporting";

/**
 * Wrapper around the native fetch API that dispatches a custom
 * "session-expired" window event whenever the server returns
 * HTTP 401 Unauthorized.  App.tsx listens for this event and shows
 * the SessionExpiredModal so the user knows they must log in again.
 *
 * It also remembers the X-Request-ID of the last 5xx response, so an error
 * shown or reported shortly afterwards can carry the id that finds the
 * server side of the failure in the logs.
 */
export function authFetch(
  input: RequestInfo | URL,
  init?: RequestInit
): Promise<Response> {
  return fetch(input, init).then((res) => {
    if (res.status === 401) {
      window.dispatchEvent(new CustomEvent("session-expired"));
    }
    if (res.status >= 500) {
      noteServerError(res.headers.get("X-Request-ID"), res.status);
    }
    return res;
  });
}
