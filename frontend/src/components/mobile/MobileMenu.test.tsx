// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import type { HostedApp } from "../../ext";

const mockHosted = vi.hoisted(() => ({ value: {} as HostedApp }));
vi.mock("../../ext", () => ({
  get hosted() { return mockHosted.value; },
}));
vi.mock("../../hooks/NotificationsContext", () => ({
  useNotificationsState: () => ({ refresh: () => {}, markAllSeen: () => {} }),
}));
vi.mock("../../hooks/usePendingApprovals", () => ({ usePendingApprovals: () => ({ count: 0 }) }));
vi.mock("../../hooks/useStorageUsage", () => ({ useStorageUsage: () => ({ usage: null }) }));
vi.mock("../../hooks/useAICredits", () => ({ useAICredits: () => ({ credits: null }) }));
vi.mock("../../hooks/useBackDismiss", () => ({ useBackDismiss: () => {} }));
vi.mock("../UsageMeter", () => ({ default: () => null }));
vi.mock("../ThemeToggle", () => ({ default: () => null }));
vi.mock("../library/CollectionTree", () => ({ default: () => null }));
vi.mock("../NotificationInbox", () => ({ ClearNotificationsButton: () => null, NotificationFeed: () => null }));
vi.mock("./MobileScreen", () => ({
  default: ({ children }: { children: ReactNode }) => <div data-testid="screen">{children}</div>,
}));

import MobileMenu from "./MobileMenu";
import { WHATS_NEW_SEEN_KEY, resetWhatsNewForTests } from "../../lib/whatsNew";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

beforeEach(() => {
  window.localStorage.clear();
  resetWhatsNewForTests();
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  mockHosted.value = {};
});

function openMenu() {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => {
    root!.render(
      <MemoryRouter initialEntries={["/library"]}>
        <MobileMenu
          user={{ name: "Ada", email: "ada@example.org", avatar_url: "", role: "user" }}
          isAdmin={false}
          conversations={[]}
          onDeleteConversation={() => {}}
        />
      </MemoryRouter>,
    );
  });
  act(() => { window.dispatchEvent(new Event("mobilemenu:toggle")); });
}

function row(label: string): HTMLButtonElement | undefined {
  return Array.from(host!.querySelectorAll<HTMLButtonElement>("button.mrow"))
    .find((b) => b.querySelector(".mrow__label")?.textContent === label);
}

describe("MobileMenu: What's new", () => {
  it("has no entry on a build without the slot", () => {
    mockHosted.value = { bugReportUrl: null };
    openMenu();
    expect(row("Settings")).toBeDefined();
    expect(row("What's new")).toBeUndefined();
    expect(window.localStorage.getItem(WHATS_NEW_SEEN_KEY)).toBeNull();
  });

  it("shows the entry, without a dot on a browser's first load", () => {
    mockHosted.value = { bugReportUrl: null, whatsNew: { href: "/changelog", latest: "2026-12-18" } };
    openMenu();
    const entry = row("What's new");
    expect(entry).toBeDefined();
    expect(entry!.querySelector(".mrow__dot")).toBeNull();
  });

  it("shows a dot for a newer entry, and clears it once opened", () => {
    window.localStorage.setItem(WHATS_NEW_SEEN_KEY, "2026-12-01");
    mockHosted.value = {
      bugReportUrl: null,
      whatsNew: { href: "/changelog", latest: "2026-12-18", label: "Changelog" },
    };
    openMenu();
    const entry = row("Changelog");
    expect(entry!.querySelector(".mrow__dot")).not.toBeNull();
    act(() => entry!.click());
    expect(window.localStorage.getItem(WHATS_NEW_SEEN_KEY)).toBe("2026-12-18");
  });
});
