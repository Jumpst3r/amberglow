let cachedEmail: string | null = null;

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
