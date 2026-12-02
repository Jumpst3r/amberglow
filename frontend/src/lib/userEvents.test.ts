import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { TrailingThrottle, UserEventStream, USER_EVENTS_URL } from "./userEvents";

class FakeSource {
  static all: FakeSource[] = [];
  listeners = new Map<string, ((e: Event) => void)[]>();
  onerror: (() => void) | null = null;
  closed = false;
  url: string;
  constructor(url: string) {
    this.url = url;
    FakeSource.all.push(this);
  }
  addEventListener(name: string, fn: (e: Event) => void) {
    this.listeners.set(name, [...(this.listeners.get(name) ?? []), fn]);
  }
  close() {
    this.closed = true;
  }
  emit(name: string, data: unknown) {
    const e = { data: JSON.stringify(data) } as unknown as Event;
    for (const fn of this.listeners.get(name) ?? []) fn(e);
  }
  static last() {
    return FakeSource.all[FakeSource.all.length - 1];
  }
}

function fakeDoc() {
  const target = new EventTarget();
  const doc = {
    hidden: false,
    addEventListener: target.addEventListener.bind(target),
    removeEventListener: target.removeEventListener.bind(target),
    setHidden(h: boolean) {
      doc.hidden = h;
      target.dispatchEvent(new Event("visibilitychange"));
    },
  };
  return doc;
}

function make(doc = fakeDoc()) {
  const stream = new UserEventStream({
    makeSource: (url) => new FakeSource(url) as unknown as EventSource,
    doc: doc as unknown as Document,
    win: null,
  });
  return { stream, doc };
}

const snapshot = { jobs: [], citation: { status: "idle" } };

beforeEach(() => {
  FakeSource.all = [];
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

describe("UserEventStream", () => {
  it("connects on first subscriber and turns open only on the snapshot", () => {
    const { stream } = make();
    const onSnap = vi.fn();
    stream.subscribe({ snapshot: onSnap });
    expect(FakeSource.last().url).toBe(USER_EVENTS_URL);
    expect(stream.getStatus()).toBe("connecting");
    FakeSource.last().emit("snapshot", snapshot);
    expect(stream.getStatus()).toBe("open");
    expect(onSnap).toHaveBeenCalledWith(snapshot);
  });

  it("shares one connection between subscribers and closes after the last leaves", () => {
    const { stream } = make();
    const a = stream.subscribe({});
    const b = stream.subscribe({});
    expect(FakeSource.all).toHaveLength(1);
    a();
    expect(FakeSource.last().closed).toBe(false);
    b();
    expect(FakeSource.last().closed).toBe(true);
    expect(stream.getStatus()).toBe("paused");
  });

  it("dispatches job and notification events", () => {
    const { stream } = make();
    const job = vi.fn();
    const notifications = vi.fn();
    stream.subscribe({ job, notifications });
    FakeSource.last().emit("job", { job_id: "j1", stage: "saving" });
    FakeSource.last().emit("notifications", { topic: "notifications" });
    expect(job).toHaveBeenCalledWith({ job_id: "j1", stage: "saving" });
    expect(notifications).toHaveBeenCalledTimes(1);
  });

  it("dispatches library, shared-library and conversation events", () => {
    const { stream } = make();
    const library = vi.fn();
    const sharedLibrary = vi.fn();
    const conversations = vi.fn();
    stream.subscribe({ library, sharedLibrary, conversations });
    const src = FakeSource.last();
    src.emit("snapshot", snapshot);
    src.emit("library", { topic: "library" });
    src.emit("shared-library", { topic: "shared-library", collection_id: "c1" });
    src.emit("conversations", { topic: "conversations" });
    expect(library).toHaveBeenCalledTimes(1);
    expect(sharedLibrary).toHaveBeenCalledWith({ topic: "shared-library", collection_id: "c1" });
    expect(conversations).toHaveBeenCalledTimes(1);
  });

  it("is live for a topic only while open and only if the server sends it", () => {
    const { stream } = make();
    const onStatus = vi.fn();
    stream.onStatus(onStatus);
    stream.subscribe({});
    expect(stream.isLive("library")).toBe(false);
    // A server that predates the topic: open, but the hook keeps polling.
    FakeSource.last().emit("snapshot", snapshot);
    expect(stream.getStatus()).toBe("open");
    expect(stream.isLive("library")).toBe(false);
    // A resync snapshot from a newer replica announces the change.
    onStatus.mockClear();
    FakeSource.last().emit("snapshot", { ...snapshot, topics: ["library"], resync: true });
    expect(onStatus).toHaveBeenCalled();
    expect(stream.isLive("library")).toBe(true);
    expect(stream.isLive("shared-library")).toBe(false);
    FakeSource.last().onerror?.();
    expect(stream.isLive("library")).toBe(false);
  });

  it("goes down on error and retries with a growing backoff", () => {
    const { stream } = make();
    stream.subscribe({});
    FakeSource.last().onerror?.();
    expect(stream.getStatus()).toBe("down");
    expect(FakeSource.all).toHaveLength(1);
    vi.advanceTimersByTime(2_000);
    expect(FakeSource.all).toHaveLength(2);
    FakeSource.last().onerror?.();
    vi.advanceTimersByTime(2_000);
    expect(FakeSource.all).toHaveLength(2); // now waiting 4s
    vi.advanceTimersByTime(2_000);
    expect(FakeSource.all).toHaveLength(3);
  });

  it("stops retrying for good once signed out", () => {
    const doc = fakeDoc();
    const { stream } = make(doc);
    const unsub = stream.subscribe({});
    FakeSource.last().onerror?.();
    expect(stream.getStatus()).toBe("down");
    stream.signOut();
    expect(stream.getStatus()).toBe("signed-out");
    vi.advanceTimersByTime(10 * 60_000);
    expect(FakeSource.all).toHaveLength(1);
    // Neither a hide/show cycle nor a fresh subscriber reopens it.
    doc.setHidden(true);
    doc.setHidden(false);
    unsub();
    stream.subscribe({});
    expect(FakeSource.all).toHaveLength(1);
    expect(stream.getStatus()).toBe("signed-out");
  });

  it("caps the retry backoff at a minute", () => {
    const { stream } = make();
    stream.subscribe({});
    for (let i = 0; i < 10; i++) {
      FakeSource.last().onerror?.();
      vi.advanceTimersByTime(60_000);
    }
    const before = FakeSource.all.length;
    FakeSource.last().onerror?.();
    vi.advanceTimersByTime(59_999);
    expect(FakeSource.all).toHaveLength(before);
    vi.advanceTimersByTime(1);
    expect(FakeSource.all).toHaveLength(before + 1);
  });

  it("gives up on a connection that never sends its snapshot", () => {
    const { stream } = make();
    stream.subscribe({});
    vi.advanceTimersByTime(20_000);
    expect(stream.getStatus()).not.toBe("connecting");
    expect(FakeSource.all[0].closed).toBe(true);
  });

  it("reconnects when an open stream goes silent, and stays open while pinged", () => {
    const { stream } = make();
    stream.subscribe({});
    FakeSource.last().emit("snapshot", snapshot);
    for (let i = 0; i < 6; i++) {
      vi.advanceTimersByTime(25_000);
      FakeSource.last().emit("ping", {});
    }
    expect(stream.getStatus()).toBe("open");
    expect(FakeSource.all).toHaveLength(1);
    vi.advanceTimersByTime(90_000);
    expect(FakeSource.all[0].closed).toBe(true);
  });

  it("pauses while the tab is hidden and reconnects when shown", () => {
    const { stream, doc } = make();
    stream.subscribe({});
    FakeSource.last().emit("snapshot", snapshot);
    doc.setHidden(true);
    expect(stream.getStatus()).toBe("paused");
    expect(FakeSource.last().closed).toBe(true);
    doc.setHidden(false);
    expect(stream.getStatus()).toBe("connecting");
    expect(FakeSource.all).toHaveLength(2);
  });

  it("keeps delivering to other subscribers when one throws", () => {
    const { stream } = make();
    const ok = vi.fn();
    stream.subscribe({ job: () => { throw new Error("boom"); } });
    stream.subscribe({ job: ok });
    FakeSource.last().emit("job", {});
    expect(ok).toHaveBeenCalled();
  });
});

describe("TrailingThrottle", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("folds a burst into one run per interval, the last one trailing", () => {
    const fn = vi.fn();
    const t = new TrailingThrottle(fn, 15_000, 1_000);
    t.trigger();
    vi.advanceTimersByTime(999);
    expect(fn).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(fn).toHaveBeenCalledTimes(1);

    // 300 events over the next 30s: one per 100ms.
    for (let i = 0; i < 300; i++) {
      t.trigger();
      vi.advanceTimersByTime(100);
    }
    // Runs at 15s and 30s after the first: two more, not 300.
    expect(fn).toHaveBeenCalledTimes(3);
    vi.advanceTimersByTime(15_000);
    expect(fn).toHaveBeenCalledTimes(3);
  });

  it("runs after the short delay once the interval has passed", () => {
    const fn = vi.fn();
    const t = new TrailingThrottle(fn, 15_000, 1_000);
    t.trigger();
    vi.advanceTimersByTime(1_000);
    vi.advanceTimersByTime(60_000);
    t.trigger();
    vi.advanceTimersByTime(1_000);
    expect(fn).toHaveBeenCalledTimes(2);
  });

  it("cancel drops a pending run", () => {
    const fn = vi.fn();
    const t = new TrailingThrottle(fn, 15_000);
    t.trigger();
    t.cancel();
    vi.advanceTimersByTime(60_000);
    expect(fn).not.toHaveBeenCalled();
  });
});
