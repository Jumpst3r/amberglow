import { authFetch } from "./authFetch";

// The vector store may be scaled to zero when idle and take a while to start.
// This asks the API to begin waking it while the reader is still typing, so the
// question does not pay the start-up after it is sent. Composers call it on
// focus and on every keystroke; the throttle here (and the server's) turns
// that into at most one request a minute.
const WARM_INTERVAL_MS = 60_000;
let lastWarm = 0;

export function warmSearch(): void {
  const now = Date.now();
  if (now - lastWarm < WARM_INTERVAL_MS) return;
  lastWarm = now;
  authFetch("/api/user/warm-search", { method: "POST", credentials: "include" }).catch(() => {});
}
