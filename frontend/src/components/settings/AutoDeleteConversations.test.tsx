// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";

const authFetch = vi.fn();
vi.mock("../../lib/authFetch", () => ({ authFetch: (...a: unknown[]) => authFetch(...a) }));

import AutoDeleteConversations from "./AutoDeleteConversations";
import { onConversationsDeleted } from "../../lib/conversationCache";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  authFetch.mockReset();
});

async function mount(setting: { enabled: boolean; due: number }, put: () => Response) {
  authFetch.mockImplementation(async (_url: string, init?: RequestInit) =>
    init?.method === "PUT" ? put() : new Response(JSON.stringify(setting), { status: 200 }));
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(<AutoDeleteConversations />));
  return host;
}

const toggle = (el: HTMLElement) => el.querySelector<HTMLButtonElement>('[role="switch"]')!;
const button = (el: HTMLElement, text: string) =>
  [...el.querySelectorAll("button")].find((b) => b.textContent === text)!;
const saved = () => authFetch.mock.calls.filter(([, i]) => i?.method === "PUT").map(([, i]) => JSON.parse(i.body));
const ok = (body: unknown) => () => new Response(JSON.stringify(body), { status: 200 });

describe("AutoDeleteConversations", () => {
  it("says how many go, and deletes nothing until that is confirmed", async () => {
    const listed = vi.fn();
    const off = onConversationsDeleted(listed);
    const el = await mount({ enabled: false, due: 12 }, ok({ enabled: true, deleted: 12 }));
    await act(async () => toggle(el).click());
    expect(el.textContent).toContain("This deletes 12 conversations now");
    expect(saved()).toEqual([]);

    await act(async () => button(el, "Turn on and delete").click());
    expect(saved()).toEqual([{ enabled: true }]);
    expect(toggle(el).getAttribute("aria-checked")).toBe("true");
    expect(el.textContent).toContain("Deleted 12 conversations.");
    expect(listed).toHaveBeenCalledOnce();
    off();
  });

  it("stays off when the question is cancelled", async () => {
    const el = await mount({ enabled: false, due: 1 }, ok({}));
    await act(async () => toggle(el).click());
    expect(el.textContent).toContain("This deletes 1 conversation now");
    await act(async () => button(el, "Cancel").click());
    expect(saved()).toEqual([]);
    expect(toggle(el).getAttribute("aria-checked")).toBe("false");
    expect(toggle(el).disabled).toBe(false);
  });

  it("asks nothing when there is nothing old to delete", async () => {
    const el = await mount({ enabled: false, due: 0 }, ok({ enabled: true, deleted: 0 }));
    await act(async () => toggle(el).click());
    expect(saved()).toEqual([{ enabled: true }]);
    expect(toggle(el).getAttribute("aria-checked")).toBe("true");
  });

  it("turns off at once", async () => {
    const el = await mount({ enabled: true, due: 0 }, ok({ enabled: false, deleted: 0 }));
    await act(async () => toggle(el).click());
    expect(saved()).toEqual([{ enabled: false }]);
    expect(toggle(el).getAttribute("aria-checked")).toBe("false");
  });

  it("keeps the old setting and says so when it cannot be saved", async () => {
    const el = await mount({ enabled: true, due: 0 }, () => new Response("{}", { status: 500 }));
    await act(async () => toggle(el).click());
    expect(toggle(el).getAttribute("aria-checked")).toBe("true");
    expect(el.textContent).toContain("Could not save that.");
  });
});
