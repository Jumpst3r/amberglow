// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";

const authFetch = vi.fn();
vi.mock("../lib/authFetch", () => ({ authFetch: (...a: unknown[]) => authFetch(...a) }));
// Read at once rather than after the library has booted.
vi.mock("../lib/afterBoot", () => ({ afterBoot: (cb: () => void) => { cb(); return () => {}; } }));

import ModelIndicator from "./ModelIndicator";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  authFetch.mockReset();
  vi.useRealTimers();
});

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200 });

const running = {
  ollama: true,
  reachable: true,
  version: "0.12.3",
  chat_model: "qwen3:8b",
  loaded: [
    {
      name: "qwen3:8b", role: "chat", parameter_size: "8.2B", quantization: "Q4_K_M", context_length: 32768,
      size_bytes: 6_000_000_000, vram_bytes: 2_880_000_000, gpu_percent: 48,
    },
    { name: "nomic-embed-text:latest", role: "embedding", size_bytes: 600_000_000, vram_bytes: 600_000_000, gpu_percent: 100 },
  ],
  speed: { model: "qwen3:8b", tokens_per_second: 23.4, first_token_ms: 1200, samples: 3, last_at: "2026-12-15T10:00:00Z" },
};

async function mount(enabled: boolean, body: unknown) {
  authFetch.mockImplementation(async () => json(body));
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(<ModelIndicator enabled={enabled} />));
  return host;
}

const trigger = (el: HTMLElement) => el.querySelector<HTMLButtonElement>(".model-ind__trigger");

describe("ModelIndicator", () => {
  it("shows the answer model's state on the rail", async () => {
    const el = await mount(true, running);
    const btn = trigger(el);
    expect(btn).not.toBeNull();
    expect(btn!.title).toBe("Local model: qwen3:8b · 48% GPU / 52% CPU · 23 tok/s");
    expect(btn!.querySelector(".model-ind__dot--partial")).not.toBeNull();
    expect(authFetch).toHaveBeenCalledWith("/api/admin/model-runtime", expect.anything());
  });

  it("opens a panel with the model, its placement and the speed", async () => {
    const el = await mount(true, running);
    await act(async () => trigger(el)!.click());
    const panel = document.querySelector(".model-ind__panel");
    expect(panel).not.toBeNull();
    const text = panel!.textContent ?? "";
    expect(text).toContain("Ollama 0.12.3");
    expect(text).toContain("8.2B · Q4_K_M");
    expect(text).toContain("32,768 tokens");
    expect(text).toContain("48% GPU / 52% CPU");
    expect(text).toContain("Part of the model runs on the CPU");
    expect(text).toContain("23.4 tokens/s");
    expect(text).toContain("1.2 s");
    expect(text).toContain("nomic-embed-text:latest");
    expect(text).toContain("Embeddings");

    await act(async () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
    expect(document.querySelector(".model-ind__panel")).toBeNull();
  });

  it("says when the answer model is not loaded or Ollama is down", async () => {
    let el = await mount(true, { ...running, loaded: [], speed: undefined });
    expect(trigger(el)!.querySelector(".model-ind__dot--idle")).not.toBeNull();
    await act(async () => trigger(el)!.click());
    expect(document.querySelector(".model-ind__panel")!.textContent).toContain("Not loaded");
    expect(document.querySelector(".model-ind__panel")!.textContent).toContain("Nothing timed yet");
    act(() => root?.unmount());
    host?.remove();

    el = await mount(true, { ollama: true, reachable: false, chat_model: "qwen3:8b", loaded: [] });
    expect(trigger(el)!.querySelector(".model-ind__dot--down")).not.toBeNull();
  });

  it("renders nothing, and stops asking, for a chat API that is not Ollama", async () => {
    vi.useFakeTimers();
    const el = await mount(true, { ollama: false, reachable: false, loaded: [] });
    expect(trigger(el)).toBeNull();
    await act(async () => { vi.advanceTimersByTime(60_000); });
    expect(authFetch).toHaveBeenCalledTimes(1);
  });

  it("asks nothing for someone who is not an admin", async () => {
    const el = await mount(false, running);
    expect(trigger(el)).toBeNull();
    expect(authFetch).not.toHaveBeenCalled();
  });
});
