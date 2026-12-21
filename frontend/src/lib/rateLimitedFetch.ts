import { authFetch } from "./authFetch";
import { emitAICreditsRefused, isCreditsRefusal } from "./aiCredits";

async function isCreditsRefusalResponse(res: Response): Promise<boolean> {
  const body = await res.clone().json().catch(() => null);
  if (!isCreditsRefusal(body)) return false;
  emitAICreditsRefused();
  return true;
}

/**
 * A 429 from our own API is the server asking for a pause, not a failure:
 * the per-user budgets in backend/middleware/budgets.go refill steadily and
 * every refusal says when to come back in Retry-After. Callers that push a
 * batch through a limited endpoint (a 40-PDF drop on the upload page) use this
 * instead of authFetch so the overflow waits its turn instead of failing.
 *
 * Only 429 is retried; any other status is returned as-is for the caller to
 * handle. The request body must be re-sendable (a string or FormData), which
 * every caller here already uses.
 */

// How long a single request may keep waiting on the limiter before its 429 is
// handed back to the caller. Generous on purpose: a large batch at the
// steady-state ingest rate (one confirm every four seconds) takes minutes.
const DEFAULT_MAX_WAIT_MS = 30 * 60 * 1000;
// Used when a 429 carries no usable Retry-After.
const FALLBACK_WAIT_MS = 5000;

interface RateLimitedFetchOptions {
  /** Total time to spend waiting on 429s before giving up. */
  maxWaitMs?: number;
  /** Called before each wait, e.g. to show "waiting" in the UI. */
  onWait?: (ms: number) => void;
  /** Injected for tests. */
  fetchImpl?: typeof authFetch;
  sleep?: (ms: number) => Promise<void>;
  random?: () => number;
}

const defaultSleep = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));

export function retryAfterMs(res: Response): number {
  const header = res.headers.get("Retry-After");
  if (header) {
    const secs = Number(header);
    if (Number.isFinite(secs) && secs >= 0) return secs * 1000;
    const date = Date.parse(header);
    if (!Number.isNaN(date)) return Math.max(0, date - Date.now());
  }
  return FALLBACK_WAIT_MS;
}

export async function rateLimitedFetch(
  input: RequestInfo | URL,
  init?: RequestInit,
  opts: RateLimitedFetchOptions = {},
): Promise<Response> {
  const {
    maxWaitMs = DEFAULT_MAX_WAIT_MS,
    onWait,
    fetchImpl = authFetch,
    sleep = defaultSleep,
    random = Math.random,
  } = opts;
  let waited = 0;
  for (;;) {
    const res = await fetchImpl(input, init);
    if (res.status !== 429) return res;
    // Out of AI credits is a 429 too, but no wait gets past it before the
    // month renews: hand it back at once for the caller to say so.
    if (await isCreditsRefusalResponse(res)) return res;
    // Jitter (up to +50%) so parallel lanes that were refused together do not
    // all come back in the same instant and get refused together again.
    const wait = Math.max(250, Math.round(retryAfterMs(res) * (1 + random() * 0.5)));
    if (waited + wait > maxWaitMs) return res;
    // Release the refused response's connection before sleeping.
    await res.body?.cancel().catch(() => {});
    onWait?.(wait);
    await sleep(wait);
    waited += wait;
  }
}
