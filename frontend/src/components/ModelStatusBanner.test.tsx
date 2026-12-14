// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";

const authFetch = vi.fn();
vi.mock("../lib/authFetch", () => ({ authFetch: (...a: unknown[]) => authFetch(...a) }));
// Read at once rather than after the library has booted.
vi.mock("../lib/afterBoot", () => ({ afterBoot: (cb: () => void) => { cb(); return () => {}; } }));

import ModelStatusBanner from "./ModelStatusBanner";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  authFetch.mockReset();
  window.sessionStorage.clear();
});

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200 });

const failing = {
  ok: false,
  checked_at: "2026-12-14T10:00:00Z",
  problems: [
    { component: "chat", message: "Ollama has no model llama3.1: run `ollama pull llama3.1`." },
    { component: "context", message: "Ollama runs qwen3:8b with a 4096-token context; answers need at least 24576 (32768 is better)." },
  ],
};

async function mount(enabled: boolean, body: unknown) {
  authFetch.mockResolvedValue(json(body));
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(<ModelStatusBanner enabled={enabled} />));
  return host;
}

const banner = (el: HTMLElement) => el.querySelector(".model-status-banner");

describe("ModelStatusBanner", () => {
  it("lists each problem for an admin, with commands as code", async () => {
    const el = await mount(true, failing);
    expect(banner(el)).not.toBeNull();
    const items = el.querySelectorAll(".model-status-banner__list li");
    expect(items).toHaveLength(2);
    expect(items[0].querySelector("code")?.textContent).toBe("ollama pull llama3.1");
    expect(items[1].textContent).toContain("4096-token context");
    expect(authFetch).toHaveBeenCalledWith("/api/admin/model-status", expect.anything());
  });

  it("stays hidden when the check passes, was skipped or has not run", async () => {
    expect(banner(await mount(true, { ok: true, checked_at: "2026-12-14T10:00:00Z", problems: [] }))).toBeNull();
    act(() => root?.unmount());
    expect(banner(await mount(true, { ok: true, checked_at: null, skipped: true, problems: [] }))).toBeNull();
    act(() => root?.unmount());
    expect(banner(await mount(true, { ok: true, checked_at: null, problems: [] }))).toBeNull();
  });

  it("never asks for non-admins", async () => {
    expect(banner(await mount(false, failing))).toBeNull();
    expect(authFetch).not.toHaveBeenCalled();
  });

  it("checks again on request and goes away once the setup works", async () => {
    const el = await mount(true, failing);
    authFetch.mockResolvedValueOnce(json({ ok: true, checked_at: "2026-12-14T10:01:00Z", problems: [] }));
    const button = el.querySelector(".model-status-banner__check") as HTMLButtonElement;
    expect(button.textContent).toBe("Check again");
    await act(async () => button.click());
    expect(authFetch).toHaveBeenLastCalledWith("/api/admin/model-status/check", expect.objectContaining({ method: "POST" }));
    expect(banner(el)).toBeNull();
  });

  it("says so when the re-check itself fails", async () => {
    const el = await mount(true, failing);
    authFetch.mockResolvedValueOnce(new Response("", { status: 500 }));
    await act(async () => (el.querySelector(".model-status-banner__check") as HTMLButtonElement).click());
    expect(banner(el)).not.toBeNull();
    expect(el.querySelector(".model-status-banner__error")?.textContent).toContain("Couldn't run the check");
  });

  it("dismisses for the rest of the session", async () => {
    const el = await mount(true, failing);
    act(() => (el.querySelector(".model-status-banner__dismiss") as HTMLButtonElement).click());
    expect(banner(el)).toBeNull();
    expect(window.sessionStorage.getItem("model-status-dismissed")).toBe("1");

    act(() => root?.unmount());
    authFetch.mockReset();
    const again = await mount(true, failing);
    expect(banner(again)).toBeNull();
    expect(authFetch).not.toHaveBeenCalled();
  });
});
