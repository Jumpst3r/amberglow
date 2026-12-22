import type { SettingsUser } from "./SettingsPage";

/** The line under the account's name: its email, else its key when that is a
 *  readable login rather than an opaque u_… key. */
export function accountLabel(user: SettingsUser): string {
  if (user.account_email) return user.account_email;
  return user.email.startsWith("u_") ? "" : user.email;
}

/** What the delete confirmation asks for: how the Account tab names this
 *  account. The key itself only when there is nothing else to show. */
export function deleteConfirmation(user: SettingsUser): string {
  return accountLabel(user) || user.name.trim() || user.email;
}

/** Whether typed names the account: what was asked for, or the account's key
 *  (a GitHub login, say) for someone who types that out of habit. Case and
 *  spacing are ignored, as the server does. */
export function confirmsDelete(user: SettingsUser, typed: string): boolean {
  const fold = (s: string) => s.trim().replace(/\s+/g, " ").toLowerCase();
  const value = fold(typed);
  return value !== "" && (value === fold(deleteConfirmation(user)) || value === fold(user.email));
}
