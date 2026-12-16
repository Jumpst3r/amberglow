import { authFetch } from "./authFetch";

/**
 * This month's AI credits against the account's allowance. Mirrors
 * db.AICredits on the server.
 *
 * Credits are deliberately abstract: they stand for what answers, paper chats
 * and imports cost to run, but the reader is never shown a price.
 */
export interface AICredits {
  used_credits: number;
  /** 0 means the account has no monthly limit. */
  limit_credits: number;
  fraction: number;
  warn: boolean;
  exhausted: boolean;
  /** When the allowance renews (RFC 3339): the 1st of next month, UTC. */
  resets_at: string;
}

/** The code a request refused for want of credits carries. */
export const AI_CREDITS_EXHAUSTED = "ai_credits_exhausted";

export async function fetchAICredits(): Promise<AICredits> {
  const res = await authFetch("/api/user/ai-credits", { credentials: "include" });
  if (!res.ok) throw new Error("failed to load AI credits");
  return (await res.json()) as AICredits;
}

/** Anything that spends credits (an answer, a paper chat) fires this, so the
 *  meters read again. */
const AI_CREDITS_CHANGED_EVENT = "account:ai-credits-changed";

export function emitAICreditsChanged(): void {
  window.dispatchEvent(new Event(AI_CREDITS_CHANGED_EVENT));
}

export function onAICreditsChanged(handler: () => void): () => void {
  window.addEventListener(AI_CREDITS_CHANGED_EVENT, handler);
  return () => window.removeEventListener(AI_CREDITS_CHANGED_EVENT, handler);
}

export function creditsLeft(c: AICredits): number {
  return Math.max(0, c.limit_credits - c.used_credits);
}

/** How full the bar is drawn, clamped to the track. */
export function creditsPercent(c: AICredits): number {
  if (!c.limit_credits) return 0;
  return Math.max(0, Math.min(100, c.fraction * 100));
}

type CreditsLevel = "ok" | "warning" | "full";

export function creditsLevel(c: AICredits): CreditsLevel {
  if (!c.limit_credits) return "ok";
  if (c.exhausted) return "full";
  if (c.warn) return "warning";
  return "ok";
}

/** "1 January": the day the allowance renews, in the reader's calendar. */
export function renewalDay(resetsAt: string | undefined): string | null {
  if (!resetsAt) return null;
  const d = new Date(resetsAt);
  if (Number.isNaN(d.getTime())) return null;
  return d.toLocaleDateString(undefined, { day: "numeric", month: "long", timeZone: "UTC" });
}

/** What a refusal says, from its response body: the server's sentence when it
 *  wrote one, else one made from the renewal date. */
export function creditsExhaustedMessage(body: { error?: unknown; message?: unknown; resets_at?: unknown } | null | undefined): string {
  for (const text of [body?.message, body?.error]) {
    if (typeof text === "string" && text.includes("AI credits")) return text;
  }
  const day = renewalDay(typeof body?.resets_at === "string" ? body.resets_at : undefined);
  return `You have used this month's AI credits.${day ? ` They renew on ${day}.` : ""}`;
}
