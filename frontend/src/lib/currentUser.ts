import { authFetch } from "./authFetch";

let cachedEmail: string | null = null;

export async function getCurrentUserEmail(): Promise<string> {
  if (cachedEmail) return cachedEmail;
  try {
    const res = await authFetch("/api/auth/me", { credentials: "include" });
    if (res.ok) {
      const data = await res.json();
      cachedEmail = data.email ?? "";
      return cachedEmail as string;
    }
  } catch { /* ignore */ }
  return "";
}

export function getCachedUserEmail(): string {
  return cachedEmail ?? "";
}

export function setCachedUserEmail(email: string) {
  cachedEmail = email;
}

let singleUser = false;

/** Whether this install has one account (password sign-in): there is no one
 *  to share with, so sharing is hidden. Set from /api/auth/me. */
export function isSingleUser(): boolean {
  return singleUser;
}

export function setSingleUser(value: boolean) {
  singleUser = value;
}
