/* What GET /api/admin/model-runtime says about a local Ollama, and how the
 * model indicator words it. */

/** One model Ollama has loaded (GET /api/admin/model-runtime). */
export interface RuntimeModel {
  name: string;
  /** What the app uses it for; absent for a model something else loaded. */
  role?: "chat" | "light" | "embedding";
  family?: string;
  parameter_size?: string;
  quantization?: string;
  context_length?: number;
  size_bytes: number;
  vram_bytes: number;
  gpu_percent: number;
  expires_at?: string;
}

/** How fast the answer model has generated lately. */
export interface RuntimeSpeed {
  model: string;
  /** Mean over `samples` timed answers; 0 when none was long enough. */
  tokens_per_second: number;
  first_token_ms: number;
  samples: number;
  last_at: string;
}

/** GET /api/admin/model-runtime: a local Ollama's state. */
export interface ModelRuntime {
  /** False for any chat API other than Ollama: the indicator stays hidden. */
  ollama: boolean;
  reachable: boolean;
  version?: string;
  chat_model?: string;
  loaded: RuntimeModel[];
  speed?: RuntimeSpeed;
}

/** An expiry this far out is keep_alive -1: the model stays loaded. */
const FOREVER_MS = 365 * 24 * 3600 * 1000;

export function isRuntime(v: unknown): v is ModelRuntime {
  return !!v && typeof v === "object" && typeof (v as ModelRuntime).ollama === "boolean" && Array.isArray((v as ModelRuntime).loaded);
}

export function formatBytes(n: number): string {
  if (n >= 1e9) return `${(n / 1e9).toFixed(1)} GB`;
  if (n >= 1e6) return `${Math.round(n / 1e6)} MB`;
  return `${Math.max(0, Math.round(n / 1e3))} kB`;
}

export function formatPlacement(gpuPercent: number): string {
  if (gpuPercent >= 100) return "100% GPU";
  if (gpuPercent <= 0) return "100% CPU";
  return `${gpuPercent}% GPU / ${100 - gpuPercent}% CPU`;
}

/** When Ollama unloads a model, as "in 4 min", or null when it never will. */
export function formatUnload(expiresAt: string | undefined, now: number): string | null {
  if (!expiresAt) return null;
  const ms = Date.parse(expiresAt) - now;
  if (!Number.isFinite(ms) || ms > FOREVER_MS) return null;
  if (ms <= 0) return "unloading";
  const min = Math.round(ms / 60_000);
  return min < 1 ? "in under a minute" : min < 60 ? `in ${min} min` : `in ${Math.round(min / 60)} h`;
}

export function formatSeconds(ms: number): string {
  return ms < 10_000 ? `${(ms / 1000).toFixed(1)} s` : `${Math.round(ms / 1000)} s`;
}

export const ROLE_LABEL: Record<NonNullable<RuntimeModel["role"]>, string> = {
  chat: "Answers",
  light: "Light tasks",
  embedding: "Embeddings",
};

export type IndicatorState = "ready" | "partial" | "idle" | "down";

/** The dot's state: the answer model loaded on the GPU, partly on the CPU,
 *  not loaded, or Ollama not answering. */
export function indicatorState(rt: ModelRuntime): IndicatorState {
  if (!rt.reachable) return "down";
  const chat = rt.loaded.find((m) => m.role === "chat");
  if (!chat) return "idle";
  return chat.gpu_percent >= 100 ? "ready" : "partial";
}

/** The rail button's tooltip: the gist without opening the panel. */
export function indicatorSummary(rt: ModelRuntime): string {
  if (!rt.reachable) return "Local model: Ollama isn't answering";
  const chat = rt.loaded.find((m) => m.role === "chat");
  if (!chat) return `Local model: ${rt.chat_model ?? "answer model"} not loaded`;
  const parts = [chat.name, formatPlacement(chat.gpu_percent)];
  if (rt.speed && rt.speed.tokens_per_second > 0) parts.push(`${Math.round(rt.speed.tokens_per_second)} tok/s`);
  return `Local model: ${parts.join(" · ")}`;
}
