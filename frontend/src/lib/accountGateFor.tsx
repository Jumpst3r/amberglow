import type { ReactElement } from "react";
import { hosted, type AccountGateContext } from "../ext";
import { AccountDenied, AccountSuspended } from "../components/AccountGate";
import { PendingScreen, TitledScreen, type HeldAccount } from "../components/AccountScreens";

/**
 * The screen a signed-in account is held at instead of the app, or null to
 * let it in: turned down, switched off, the deployment's own gate (the hosted
 * service's consent screen), or waiting for approval — in that order.
 */
export function accountGateFor(ctx: AccountGateContext): ReactElement | null {
  const user = ctx.user as HeldAccount;

  // An admin turned the signup request down. Every API call would answer
  // 403 account_inactive, so say so plainly instead of rendering an app that
  // cannot load anything.
  if (user.status === "rejected") {
    return <TitledScreen title="Access not approved"><AccountDenied reason={user.deny_reason} /></TitledScreen>;
  }

  // The admin switched this account off. Its library is kept; every request
  // is refused until the suspension is lifted.
  if (user.status === "suspended") {
    return <TitledScreen title="Account suspended"><AccountSuspended /></TitledScreen>;
  }

  const deployment = hosted.accountGate?.(ctx);
  if (deployment) return deployment;

  // Pending accounts may not access any authenticated functionality. The
  // background poll lets them in on a timer; the screen's button is for the
  // reader who would rather not wait out the interval.
  if (user.status === "pending") {
    return <PendingScreen user={user} setUser={ctx.setUser} admit={ctx.admit} />;
  }

  return null;
}
