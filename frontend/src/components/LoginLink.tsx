import type { MouseEvent, ReactNode } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { navigateToLogin, preloadLogin } from "../lib/loginTransition";
import { readSyncedPref, writeSyncedPref } from "../lib/uiPrefs";

const LOGIN_URL = "/api/auth/login";

/** A sign-in link that moves to the sign-in page in place (lib/loginTransition)
 *  on a plain click, and is an ordinary link to the server for anything else:
 *  a new tab, a copied address, no JavaScript. A sign-up button passes
 *  intent="signup", and the page then greets a new account. */
export function LoginLink({ className, children, intent }: {
  className: string;
  children: ReactNode;
  intent?: "signup";
}) {
  const navigate = useNavigate();
  // An invite link lands on this page with ?invite=…; keep it for sign-in.
  const invite = new URLSearchParams(useLocation().search).get("invite");
  const query = new URLSearchParams();
  if (invite) query.set("invite", invite);
  if (intent) query.set("intent", intent);
  const qs = query.toString();
  const suffix = qs ? `?${qs}` : "";
  const onClick = (e: MouseEvent<HTMLAnchorElement>) => {
    // The public pages follow the device's theme and the app starts dark, so
    // a new account used to go from a light site to a dark app. Someone
    // signing up keeps what they are looking at.
    if (intent === "signup" && readSyncedPref("theme") === null) writeSyncedPref("theme", "system");
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    navigateToLogin(navigate, `/login${suffix}`);
  };
  return (
    <a href={LOGIN_URL + suffix} className={className} onClick={onClick} onPointerEnter={preloadLogin} onFocus={preloadLogin}>
      {children}
    </a>
  );
}
