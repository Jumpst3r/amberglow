// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter, useNavigate } from "react-router-dom";
import {
  WHATS_NEW_SEEN_KEY,
  isInternalHref,
  isOnWhatsNew,
  isUnread,
  readSeen,
  resetWhatsNewForTests,
  useWhatsNew,
  writeSeen,
  type SeenStore,
  type WhatsNewEntry,
} from "./whatsNew";
import type { WhatsNew } from "../ext";

// Test the core alone: a deployment's own whatsNew slot (src/hosted) would
// otherwise stand in for the missing config below.
vi.mock("../ext", () => ({ hosted: {} }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("isUnread", () => {
  it("says nothing to a browser that has recorded nothing", () => {
    expect(isUnread("2026-12-18", null)).toBe(false);
  });
  it("is unread when the newest entry is not the one seen", () => {
    expect(isUnread("2026-12-18", "2026-12-01")).toBe(true);
  });
  it("is read once the newest entry was seen", () => {
    expect(isUnread("2026-12-18", "2026-12-18")).toBe(false);
  });
  it("is never unread without an entry", () => {
    expect(isUnread(undefined, "2026-12-01")).toBe(false);
    expect(isUnread("", "2026-12-01")).toBe(false);
  });
});

describe("hrefs", () => {
  it("tells pages of the app from other sites", () => {
    expect(isInternalHref("/changelog")).toBe(true);
    expect(isInternalHref("//example.org/changelog")).toBe(false);
    expect(isInternalHref("https://example.org/changelog")).toBe(false);
  });
  it("matches the page whatever its query, hash or trailing slash", () => {
    expect(isOnWhatsNew("/changelog", "/changelog")).toBe(true);
    expect(isOnWhatsNew("/changelog#2026-12-18", "/changelog/")).toBe(true);
    expect(isOnWhatsNew("/changelog?from=menu", "/changelog")).toBe(true);
    expect(isOnWhatsNew("/changelog", "/changelogs")).toBe(false);
    expect(isOnWhatsNew("/changelog", "/library")).toBe(false);
    expect(isOnWhatsNew("https://example.org/changelog", "/changelog")).toBe(false);
  });
});

describe("storage", () => {
  it("reads and writes the seen id", () => {
    const map = new Map<string, string>();
    const store: SeenStore = { getItem: (k) => map.get(k) ?? null, setItem: (k, v) => void map.set(k, v) };
    expect(readSeen(store)).toBeNull();
    expect(writeSeen("2026-12-18", store)).toBe(true);
    expect(map.get(WHATS_NEW_SEEN_KEY)).toBe("2026-12-18");
    expect(readSeen(store)).toBe("2026-12-18");
  });
  it("reads unreadable storage as nothing recorded, and survives a refused write", () => {
    const store: SeenStore = {
      getItem: () => { throw new Error("blocked"); },
      setItem: () => { throw new Error("blocked"); },
    };
    expect(readSeen(store)).toBeNull();
    expect(writeSeen("2026-12-18", store)).toBe(false);
    expect(readSeen(null)).toBeNull();
  });
});

describe("useWhatsNew", () => {
  let root: Root | null = null;
  let host: HTMLDivElement | null = null;
  let entry: WhatsNewEntry | null = null;
  let go: (to: string) => void = () => {};

  function Probe({ config }: { config?: WhatsNew }) {
    entry = useWhatsNew(config);
    const navigate = useNavigate();
    go = navigate;
    return null;
  }

  function mount(config: WhatsNew | undefined, path = "/library") {
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
    act(() => {
      root!.render(
        <MemoryRouter initialEntries={[path]}>
          <Probe config={config} />
        </MemoryRouter>,
      );
    });
  }

  beforeEach(() => {
    window.localStorage.clear();
    resetWhatsNewForTests();
  });

  afterEach(() => {
    act(() => root?.unmount());
    host?.remove();
    root = null;
    host = null;
    entry = null;
  });

  const config: WhatsNew = { href: "/changelog", latest: "2026-12-18" };

  it("is null without the deployment's slot, and stores nothing", () => {
    mount(undefined);
    expect(entry).toBeNull();
    expect(window.localStorage.getItem(WHATS_NEW_SEEN_KEY)).toBeNull();
  });

  it("takes the current entry as seen on a browser's first load", () => {
    mount(config);
    expect(entry).toMatchObject({ href: "/changelog", label: "What's new", internal: true, unread: false });
    expect(window.localStorage.getItem(WHATS_NEW_SEEN_KEY)).toBe("2026-12-18");
  });

  it("shows the dot for an entry newer than the one seen, until it is opened", () => {
    window.localStorage.setItem(WHATS_NEW_SEEN_KEY, "2026-12-01");
    mount({ ...config, label: "Changelog" });
    expect(entry?.unread).toBe(true);
    expect(entry?.label).toBe("Changelog");
    act(() => entry!.markSeen());
    expect(entry?.unread).toBe(false);
    expect(window.localStorage.getItem(WHATS_NEW_SEEN_KEY)).toBe("2026-12-18");
  });

  it("counts visiting the page as seeing it", () => {
    window.localStorage.setItem(WHATS_NEW_SEEN_KEY, "2026-12-01");
    mount(config);
    expect(entry?.unread).toBe(true);
    act(() => go("/changelog"));
    expect(entry?.unread).toBe(false);
    expect(window.localStorage.getItem(WHATS_NEW_SEEN_KEY)).toBe("2026-12-18");
  });

  it("arriving straight on the page clears the dot", () => {
    window.localStorage.setItem(WHATS_NEW_SEEN_KEY, "2026-12-01");
    mount(config, "/changelog");
    expect(entry?.unread).toBe(false);
  });

  it("opens another site in place of an app page", () => {
    mount({ href: "https://example.org/changes", latest: "7" });
    expect(entry?.internal).toBe(false);
  });
});
