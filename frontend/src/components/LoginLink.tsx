import type { MouseEvent, ReactNode } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { navigateToLogin, preloadLogin } from "../lib/loginTransition";

const LOGIN_URL = "/api/auth/login";

/** A sign-in link that moves to the sign-in page in place (lib/loginTransition)
 *  on a plain click, and is an ordinary link to the server for anything else:
 *  a new tab, a copied address, no JavaScript. */
export function LoginLink({ className, children }: { className: string; children: ReactNode }) {
  const navigate = useNavigate();
  // An invite link lands on this page with ?invite=…; keep it for sign-in.
  const invite = new URLSearchParams(useLocation().search).get("invite");
  const suffix = invite ? `?invite=${encodeURIComponent(invite)}` : "";
  const onClick = (e: MouseEvent<HTMLAnchorElement>) => {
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
