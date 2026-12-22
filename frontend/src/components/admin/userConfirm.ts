import type { UserAction } from "./userActions";

/** Account actions that interrupt someone's work, so they ask first. */
export type ConfirmableAction = Extract<UserAction, "suspend" | "revoke-sessions">;

export function needsConfirm(a: UserAction): a is ConfirmableAction {
  return a === "suspend" || a === "revoke-sessions";
}
