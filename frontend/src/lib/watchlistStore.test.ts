import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const net = vi.hoisted(() => ({ fetch: vi.fn() }));
vi.mock("./authFetch", () => ({ authFetch: net.fetch }));

import {
  UNDO_MS, getWatchlistState, loadWatchlist, onWatchAction, removeWatchLater, requestWatchAction, resetWatchlist,
  restoreWatchItem, undoRemoval, unfollowAuthorLater, type WatchAction,
} from "./watchlistStore";
import type { Watchlist, WatchlistItem } from "./watchlist";

const watch = { id: 7, collection: "Robotics", query: "diffusion policy", created_at: "", paused: false, matches: 1, new: 0 };
const author = { author_id: "A1", name: "Ada", collection: null, created_at: "", works: 1, new: 0 };
const topicPaper: WatchlistItem = {
  doi: "10/t", title: "T", authors: "", pub_year: "", pub_date: "", venue: "", venue_type: "", cited_by: -1,
  first_seen_at: "", is_new: false, sources: [{ kind: "topic", watch_id: 7, query: "diffusion policy", collection: "Robotics" }],
};
const bothPaper: WatchlistItem = {
  ...topicPaper, doi: "10/b",
  sources: [...topicPaper.sources, { kind: "author", author_id: "A1", name: "Ada", collection: null }],
};
const LIST: Watchlist = {
  watches: [watch], authors: [author], items: [topicPaper, bothPaper], unseen: 0, max_watches: 20, max_authors: 100,
};

const ok = (body: unknown = {}) => ({ ok: true, status: 200, json: async () => body });
const calls = () => net.fetch.mock.calls.map((c) => `${(c[1] as RequestInit | undefined)?.method ?? "GET"} ${c[0]}`);

describe("removals that can be taken back", () => {
  beforeEach(async () => {
    vi.useFakeTimers();
    resetWatchlist();
    net.fetch.mockResolvedValueOnce(ok(LIST));
    await loadWatchlist();
    net.fetch.mockClear();
  });
  afterEach(() => { vi.useRealTimers(); vi.resetAllMocks(); });

  it("hides a dropped topic and its papers at once, and asks nothing of the server", () => {
    removeWatchLater(watch);
    const { data } = getWatchlistState();
    expect(data.watches).toEqual([]);
    // The paper only the topic found leaves; the one the author also wrote stays, by them alone.
    expect(data.items.map((i) => i.doi)).toEqual(["10/b"]);
    expect(data.items[0].sources.map((s) => s.kind)).toEqual(["author"]);
    expect(net.fetch).not.toHaveBeenCalled();
  });

  it("undo gives back the same watch, without a request", () => {
    const key = removeWatchLater(watch);
    undoRemoval(key);
    expect(getWatchlistState().data.watches).toEqual([watch]);
    expect(getWatchlistState().data.items).toHaveLength(2);
    vi.advanceTimersByTime(UNDO_MS + 1);
    expect(net.fetch).not.toHaveBeenCalled();
  });

  it("deletes once the undo window has closed", async () => {
    net.fetch.mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok({ ...LIST, watches: [], items: [bothPaper] }));
    unfollowAuthorLater(author);
    await vi.advanceTimersByTimeAsync(UNDO_MS + 1);
    expect(calls()).toEqual(["DELETE /api/user/discovery-authors/A1", "GET /api/user/watchlist"]);
  });

  it("puts a removal the server refused back, and says so", async () => {
    net.fetch.mockResolvedValueOnce({ ok: false, status: 500, json: async () => ({}) });
    removeWatchLater(watch);
    await vi.advanceTimersByTimeAsync(UNDO_MS + 1);
    expect(getWatchlistState().data.watches).toEqual([watch]);
    expect(getWatchlistState().notice).toMatch(/stop watching/i);
  });
});

describe("restoreWatchItem", () => {
  beforeEach(async () => {
    resetWatchlist();
    net.fetch.mockResolvedValueOnce(ok({ ...LIST, items: [bothPaper] }));
    await loadWatchlist();
    net.fetch.mockClear();
  });
  afterEach(() => vi.resetAllMocks());

  it("takes the paper away again when the server keeps the dismissal", async () => {
    net.fetch.mockResolvedValueOnce({ ok: false, status: 500 });
    await expect(restoreWatchItem(topicPaper, 0)).rejects.toThrow(/bring that paper back/);
    expect(getWatchlistState().data.items.map((i) => i.doi)).toEqual(["10/b"]);
  });
});

describe("requests from the sidebar", () => {
  it("waits for the page when it is not open, and is taken once", () => {
    requestWatchAction({ kind: "follow-author" });
    const heard: WatchAction[] = [];
    const off = onWatchAction((a) => heard.push(a));
    expect(heard).toEqual([{ kind: "follow-author" }]);
    requestWatchAction({ kind: "add-topic", collection: "Robotics" });
    expect(heard).toHaveLength(2);
    off();
    const again: WatchAction[] = [];
    const off2 = onWatchAction((a) => again.push(a));
    expect(again).toEqual([]);
    off2();
  });
});
