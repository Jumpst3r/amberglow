import { describe, expect, it } from "vitest";
import {
  formatBytes,
  formatPlacement,
  formatUnload,
  indicatorState,
  indicatorSummary,
  type ModelRuntime,
} from "./modelRuntime";

const base: ModelRuntime = { ollama: true, reachable: true, version: "0.12.3", chat_model: "qwen3:8b", loaded: [] };
const chat = (gpu: number) => ({ name: "qwen3:8b", role: "chat" as const, size_bytes: 6e9, vram_bytes: 6e9 * gpu / 100, gpu_percent: gpu });

describe("modelRuntime", () => {
  it("says how the answer model stands", () => {
    expect(indicatorState({ ...base, reachable: false })).toBe("down");
    expect(indicatorState(base)).toBe("idle");
    // Something else loaded is not the answer model.
    expect(indicatorState({ ...base, loaded: [{ ...chat(100), role: undefined, name: "llama3.2" }] })).toBe("idle");
    expect(indicatorState({ ...base, loaded: [chat(100)] })).toBe("ready");
    expect(indicatorState({ ...base, loaded: [chat(48)] })).toBe("partial");
  });

  it("sums it up for the tooltip", () => {
    expect(indicatorSummary({ ...base, reachable: false })).toBe("Local model: Ollama isn't answering");
    expect(indicatorSummary(base)).toBe("Local model: qwen3:8b not loaded");
    const speed = { model: "qwen3:8b", tokens_per_second: 41.6, first_token_ms: 900, samples: 3, last_at: "" };
    expect(indicatorSummary({ ...base, loaded: [chat(100)], speed })).toBe("Local model: qwen3:8b · 100% GPU · 42 tok/s");
    expect(indicatorSummary({ ...base, loaded: [chat(48)], speed: { ...speed, tokens_per_second: 0 } }))
      .toBe("Local model: qwen3:8b · 48% GPU / 52% CPU");
  });

  it("formats sizes, placement and the unload time", () => {
    expect(formatBytes(5_600_000_000)).toBe("5.6 GB");
    expect(formatBytes(274_000_000)).toBe("274 MB");
    expect(formatPlacement(0)).toBe("100% CPU");
    expect(formatPlacement(100)).toBe("100% GPU");

    const now = Date.parse("2026-12-15T10:00:00Z");
    expect(formatUnload(undefined, now)).toBeNull();
    expect(formatUnload("2026-12-15T10:04:10Z", now)).toBe("in 4 min");
    expect(formatUnload("2026-12-15T10:00:20Z", now)).toBe("in under a minute");
    expect(formatUnload("2026-12-15T09:59:00Z", now)).toBe("unloading");
    // keep_alive -1: Ollama reports an expiry centuries out.
    expect(formatUnload("2318-03-01T00:00:00Z", now)).toBeNull();
  });
});
