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
  /** The most one answer can cost. With less than this left the allowance
   *  reads as exhausted: no question could be answered. */
  reserve_credits?: number;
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

/** Anything refused with ai_credits_exhausted fires this, so the app shows
 *  the allowance as used up at once. */
const AI_CREDITS_REFUSED_EVENT = "account:ai-credits-refused";

export function emitAICreditsRefused(): void {
  if (typeof window === "undefined") return;
  window.dispatchEvent(new Event(AI_CREDITS_REFUSED_EVENT));
}

export function onAICreditsRefused(handler: () => void): () => void {
  if (typeof window === "undefined") return () => {};
  window.addEventListener(AI_CREDITS_REFUSED_EVENT, handler);
  return () => window.removeEventListener(AI_CREDITS_REFUSED_EVENT, handler);
}

/** Whether a response body is a refusal for want of AI credits. */
export function isCreditsRefusal(body: unknown): boolean {
  if (!body || typeof body !== "object") return false;
  const b = body as { code?: unknown; error?: unknown };
  return b.code === AI_CREDITS_EXHAUSTED || b.error === AI_CREDITS_EXHAUSTED;
}

/**
 * Reads a failed response and, when it is a refusal for want of AI credits,
 * tells the app (emitAICreditsRefused) and returns the sentence to show;
 * otherwise null. The body is read from a clone, so the caller can still
 * read the response itself.
 */
export async function creditsRefusalMessage(res: Response): Promise<string | null> {
  if (res.status !== 429) return null;
  const body = await res.clone().json().catch(() => null);
  if (!isCreditsRefusal(body)) return null;
  emitAICreditsRefused();
  return creditsExhaustedMessage(body);
}

export function creditsLeft(c: AICredits): number {
  return Math.max(0, c.limit_credits - c.used_credits);
}

/** Whether the reader can't start an answer: a limit, and too little left
 *  of it for one. */
export function creditsBlockAnswers(c: AICredits | null | undefined): boolean {
  return !!c && c.limit_credits > 0 && c.exhausted;
}

/** The line under a closed composer: why, and until when. */
export function creditsBlockedNote(c: AICredits | null | undefined): string {
  const day = renewalDay(c?.resets_at);
  const left = c ? creditsLeft(c) : 0;
  const why = left > 0
    ? `Too few AI credits are left for an answer (${left.toLocaleString()} left).`
    : "You have used this month's AI credits.";
  return `${why} Questions resume${day ? ` on ${day}` : " when they renew"}. Your library, reading and notes keep working.`;
}

/** What the Add dialog says about uploads while creditsBlockAnswers: used up
 *  means nothing is left, the same line Settings draws. A remainder too small
 *  for an answer may still index a paper. */
export function creditsUploadNote(c: AICredits): { lead: string; which: string } {
  const left = creditsLeft(c);
  return left > 0
    ? { lead: `You have ${left.toLocaleString()} AI ${left === 1 ? "credit" : "credits"} left.`, which: "any your credits can't cover are" }
    : { lead: "Your AI credits are used up.", which: "they are" };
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

/** "1 Jan": renewalDay for a tight space. */
export function renewalDayShort(resetsAt: string | undefined): string | null {
  if (!resetsAt) return null;
  const d = new Date(resetsAt);
  if (Number.isNaN(d.getTime())) return null;
  return d.toLocaleDateString(undefined, { day: "numeric", month: "short", timeZone: "UTC" });
}

/**
 * When the allowance renews, in the reader's own clock: "Friday 1 January at
 * 01:00", and how many days away that is. Allowances renew at midnight UTC on
 * the 1st, which is not midnight, or even the 1st, everywhere.
 */
export function renewalMoment(resetsAt: string | undefined, now: Date = new Date()): { when: string; inDays: number } | null {
  if (!resetsAt) return null;
  const d = new Date(resetsAt);
  if (Number.isNaN(d.getTime())) return null;
  const date = d.toLocaleDateString(undefined, { weekday: "long", day: "numeric", month: "long" });
  const time = d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  const inDays = Math.max(0, Math.ceil((d.getTime() - now.getTime()) / 86_400_000));
  return { when: `${date} at ${time}`, inDays };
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
