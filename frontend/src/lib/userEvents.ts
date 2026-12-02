import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import type { UploadJob } from "../types/library";

// ── The signed-in user's live event stream ─────────────────────
// One EventSource per tab, shared by every hook that wants to know about
// jobs, the citation-count job or the notification inbox. No hook polls: they
// read once on mount and then apply what the stream sends.
//
// Every request through the Pages proxy costs a Worker invocation, and an open
// stream costs one for as long as it stays open, so the stream replaces what
// would otherwise be a poll every few seconds per tab.
//
// The server sends a "snapshot" on every (re)connect, and again whenever it
// may have dropped events, so a subscriber never has to fetch to catch up
// after a gap. While the stream is down it retries with a backoff and nothing
// else runs; the snapshot on reconnecting catches up. (A polling fallback used
// to run while it was down; in production it only ever fired for tabs whose
// session had ended, each request a 401.) Status turns "open" only on the
// first snapshot.

export const USER_EVENTS_URL = "/api/user/events";

/** How the stream stands.
 *  - connecting: opening, or reopening after a drop.
 *  - open: snapshot received; events flow.
 *  - down: failed and waiting to retry.
 *  - paused: the tab is hidden; nothing runs until it is shown again.
 *  - signed-out: the session ended (see endUserEvents). Nothing runs until the
 *    page reloads after signing back in. */
export type UserEventsStatus = "connecting" | "open" | "down" | "paused" | "signed-out";

export interface CitationJobState {
  status: string;
  progress?: number;
  done?: number;
  total?: number;
  message?: string;
}

export interface UserEventsSnapshot {
  jobs: UploadJob[];
  citation: CitationJobState;
  /** Set when the server sends this snapshot mid-stream because it may have
   *  dropped events (a full buffer, a LISTEN reconnect). Anything the
   *  snapshot does not carry itself (the inbox, storage) must be re-read. */
  resync?: boolean;
  /** The change topics this server sends (see UserEventTopic). A server that
   *  predates one leaves it out. */
  topics?: string[];
}

/** Change events that carry no state: the client re-reads the thing named.
 *  - library: the reader's own document list moved.
 *  - shared-library: a shared collection's list moved (collection_id says which).
 *  - conversations: the conversation list moved (an answer finished saving).
 *  - discovery-picks: a discovery ranking finished, so the library's picks
 *    may have changed. */
export type UserEventTopic = "library" | "shared-library" | "conversations" | "discovery-picks";

export interface TopicEvent {
  topic?: string;
  collection_id?: string;
}

export interface JobEvent {
  job_id?: string;
  type?: string;
  status?: string;
  stage?: string;
  /** Current state of an ingest job, shaped like one entry of GET /jobs. */
  job?: UploadJob;
  /** Current state of the citation-count job. */
  citation?: CitationJobState;
}

export interface UserEventHandlers {
  snapshot?: (s: UserEventsSnapshot) => void;
  job?: (e: JobEvent) => void;
  notifications?: () => void;
  library?: () => void;
  sharedLibrary?: (e: TopicEvent) => void;
  conversations?: () => void;
  discoveryPicks?: () => void;
}

/** Longest the stream may go without a word (events or the 25s ping) before
 *  it is assumed dead: a laptop waking from sleep, a network change. */
const SILENCE_LIMIT_MS = 70_000;
/** Longest a connection may take to deliver its snapshot. */
const CONNECT_LIMIT_MS = 15_000;
const WATCHDOG_MS = 10_000;
const RETRY_MIN_MS = 2_000;
/** Nothing polls while the stream is down, so it is the only way updates
 *  arrive: keep the gap after an outage short. A retry is one cheap request. */
const RETRY_MAX_MS = 60_000;

type Listener = () => void;

/** Exported for tests; the app uses the module-level instance below. */
export class UserEventStream {
  private handlers = new Set<UserEventHandlers>();
  private statusListeners = new Set<Listener>();
  private status: UserEventsStatus = "paused";
  private topics = new Set<string>();
  private es: EventSource | null = null;
  private retryTimer: ReturnType<typeof setTimeout> | undefined;
  private watchdog: ReturnType<typeof setInterval> | undefined;
  private retryDelay = RETRY_MIN_MS;
  private lastHeard = 0;
  private connectStarted = 0;
  private detach: (() => void) | null = null;
  private signedOut = false;

  private readonly makeSource: (url: string) => EventSource;
  private readonly doc: Pick<Document, "hidden" | "addEventListener" | "removeEventListener"> | null;
  private readonly win: Pick<Window, "addEventListener" | "removeEventListener"> | null;

  constructor(opts: {
    makeSource?: (url: string) => EventSource;
    doc?: Pick<Document, "hidden" | "addEventListener" | "removeEventListener"> | null;
    win?: Pick<Window, "addEventListener" | "removeEventListener"> | null;
  } = {}) {
    this.makeSource = opts.makeSource ?? ((url) => new EventSource(url, { withCredentials: true }));
    this.doc = opts.doc !== undefined ? opts.doc : typeof document === "undefined" ? null : document;
    this.win = opts.win !== undefined ? opts.win : typeof window === "undefined" ? null : window;
  }

  getStatus = (): UserEventsStatus => this.status;

  /** Whether the stream is open and its server sends this topic. */
  isLive = (topic: UserEventTopic): boolean => this.status === "open" && this.topics.has(topic);

  /** The session is gone: every request would answer 401, so stop the stream
   *  and its retries for good.
   *  Signing back in reloads the page, which starts a fresh stream. */
  signOut(): void {
    if (this.signedOut) return;
    this.signedOut = true;
    this.close();
    this.setStatus("signed-out");
  }

  onStatus = (l: Listener): (() => void) => {
    this.statusListeners.add(l);
    return () => this.statusListeners.delete(l);
  };

  subscribe(h: UserEventHandlers): () => void {
    this.handlers.add(h);
    if (this.handlers.size === 1) this.start();
    return () => {
      this.handlers.delete(h);
      if (this.handlers.size === 0) this.stop();
    };
  }

  private setStatus(s: UserEventsStatus) {
    if (s === this.status) return;
    this.status = s;
    for (const l of [...this.statusListeners]) l();
  }

  private start() {
    if (this.signedOut) return;
    const onVisibility = () => (this.doc?.hidden ? this.pause() : this.resume());
    const onOnline = () => {
      if (this.status === "down") this.connect();
    };
    this.doc?.addEventListener("visibilitychange", onVisibility);
    this.win?.addEventListener("online", onOnline);
    this.detach = () => {
      this.doc?.removeEventListener("visibilitychange", onVisibility);
      this.win?.removeEventListener("online", onOnline);
    };
    this.watchdog = setInterval(() => this.check(), WATCHDOG_MS);
    if (this.doc?.hidden) this.setStatus("paused");
    else this.connect();
  }

  private stop() {
    this.detach?.();
    this.detach = null;
    clearInterval(this.watchdog);
    this.close();
    if (!this.signedOut) this.setStatus("paused");
  }

  private pause() {
    if (this.signedOut) return;
    this.close();
    this.setStatus("paused");
  }

  private resume() {
    if (this.status === "paused") {
      this.retryDelay = RETRY_MIN_MS;
      this.connect();
    }
  }

  private close() {
    clearTimeout(this.retryTimer);
    this.retryTimer = undefined;
    this.es?.close();
    this.es = null;
  }

  private connect() {
    if (this.signedOut) return;
    this.close();
    this.setStatus("connecting");
    this.connectStarted = Date.now();
    let es: EventSource;
    try {
      es = this.makeSource(USER_EVENTS_URL);
    } catch {
      this.fail();
      return;
    }
    this.es = es;

    const heard = () => { this.lastHeard = Date.now(); };
    const parse = <T,>(e: Event): T | null => {
      try {
        return JSON.parse((e as MessageEvent<string>).data) as T;
      } catch {
        return null;
      }
    };

    es.addEventListener("snapshot", (e) => {
      heard();
      const snap = parse<UserEventsSnapshot>(e);
      if (!snap) return;
      this.retryDelay = RETRY_MIN_MS;
      const before = [...this.topics].sort().join(",");
      this.topics = new Set(Array.isArray(snap.topics) ? snap.topics : []);
      const topicsChanged = before !== [...this.topics].sort().join(",");
      if (this.status === "open" && topicsChanged) {
        // A reconnect can land on a replica of another version mid-deploy;
        // hooks re-read isLive on a status change, so announce it.
        for (const l of [...this.statusListeners]) l();
      }
      this.setStatus("open");
      this.each((h) => h.snapshot?.(snap));
    });
    es.addEventListener("job", (e) => {
      heard();
      const ev = parse<JobEvent>(e) ?? {};
      this.each((h) => h.job?.(ev));
    });
    es.addEventListener("notifications", () => {
      heard();
      this.each((h) => h.notifications?.());
    });
    es.addEventListener("library", () => {
      heard();
      this.each((h) => h.library?.());
    });
    es.addEventListener("shared-library", (e) => {
      heard();
      const ev = parse<TopicEvent>(e) ?? {};
      this.each((h) => h.sharedLibrary?.(ev));
    });
    es.addEventListener("conversations", () => {
      heard();
      this.each((h) => h.conversations?.());
    });
    es.addEventListener("discovery-picks", () => {
      heard();
      this.each((h) => h.discoveryPicks?.());
    });
    es.addEventListener("ping", heard);
    // The browser would retry on its own every few seconds, forever. Each
    // retry is a proxied request, so retries are ours, with a backoff.
    es.onerror = () => {
      if (this.es === es) this.fail();
    };
  }

  private fail() {
    if (this.signedOut) return;
    this.close();
    this.setStatus("down");
    const delay = this.retryDelay;
    this.retryDelay = Math.min(this.retryDelay * 2, RETRY_MAX_MS);
    this.retryTimer = setTimeout(() => this.connect(), delay);
  }

  private check() {
    const now = Date.now();
    if (this.status === "connecting" && this.es && now - this.connectStarted > CONNECT_LIMIT_MS) this.fail();
    else if (this.status === "open" && now - this.lastHeard > SILENCE_LIMIT_MS) this.fail();
  }

  private each(fn: (h: UserEventHandlers) => void) {
    for (const h of [...this.handlers]) {
      try {
        fn(h);
      } catch {
        // One subscriber's bug must not starve the rest.
      }
    }
  }
}

const stream = new UserEventStream();

/** Called once the app knows the session has ended (a 401 for a signed-in
 *  user). Without it a visible tab left on the "signed out" screen keeps
 *  retrying the stream, each attempt a 401, for as long as it stays open. */
export function endUserEvents(): void {
  stream.signOut();
}

/** Subscribes to the stream for the life of the component. Handlers are read
 *  through a ref, so they need not be memoized. */
export function useUserEvents(handlers: UserEventHandlers): void {
  const ref = useRef(handlers);
  useEffect(() => { ref.current = handlers; });
  useEffect(
    () =>
      stream.subscribe({
        snapshot: (s) => ref.current.snapshot?.(s),
        job: (e) => ref.current.job?.(e),
        notifications: () => ref.current.notifications?.(),
        library: () => ref.current.library?.(),
        sharedLibrary: (e) => ref.current.sharedLibrary?.(e),
        conversations: () => ref.current.conversations?.(),
        discoveryPicks: () => ref.current.discoveryPicks?.(),
      }),
    [],
  );
}

/** Runs `fn` at most once per `intervalMs`, trailing: the first call in a
 *  quiet spell runs after `minDelayMs`, later ones fold into a single run
 *  when the interval is up. For events that come in bursts (one per paper of
 *  an import) where only the end state matters. */
export class TrailingThrottle {
  private timer: ReturnType<typeof setTimeout> | undefined;
  private lastRun = -Infinity;
  private readonly fn: () => void;
  private readonly intervalMs: number;
  private readonly minDelayMs: number;

  constructor(fn: () => void, intervalMs: number, minDelayMs = 1_000) {
    this.fn = fn;
    this.intervalMs = intervalMs;
    this.minDelayMs = minDelayMs;
  }

  trigger = (): void => {
    if (this.timer !== undefined) return;
    const wait = Math.max(this.minDelayMs, this.lastRun + this.intervalMs - Date.now());
    this.timer = setTimeout(() => {
      this.timer = undefined;
      this.lastRun = Date.now();
      this.fn();
    }, wait);
  };

  cancel(): void {
    clearTimeout(this.timer);
    this.timer = undefined;
  }
}

/** A TrailingThrottle for the life of the component; `fn` need not be
 *  memoized. Returns its trigger. */
export function useTrailingThrottle(fn: () => void, intervalMs: number, minDelayMs = 1_000): () => void {
  const fnRef = useRef(fn);
  useEffect(() => { fnRef.current = fn; });
  const [throttle] = useState(() => new TrailingThrottle(() => fnRef.current(), intervalMs, minDelayMs));
  useEffect(() => () => throttle.cancel(), [throttle]);
  return throttle.trigger;
}

/** The stream's status. */
export function useUserEventsStatus(): UserEventsStatus {
  return useSyncExternalStore(stream.onStatus, stream.getStatus, stream.getStatus);
}



/** Whether a job transition can change the document list: the PDF pipeline
 *  inserts the row when it enters "saving", and a finished or failed job of
 *  any kind may have added, updated or rolled back documents. */
export function eventTouchesDocuments(ev: Pick<JobEvent, "status" | "stage">): boolean {
  return ev.stage === "saving" || ev.stage === "done" || ev.stage === "failed"
    || ev.status === "completed" || ev.status === "failed";
}
