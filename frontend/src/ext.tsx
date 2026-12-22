import type { ComponentType, ReactElement, ReactNode } from "react";
import type { AdminNavItem } from "./components/admin/adminNav";
import type { SignInProvider } from "./lib/signIn";

/**
 * How a deployment adds to the open-source app without editing it.
 *
 * A deployment's own code lives in src/hosted/, outside the core. When that
 * folder has an index.tsx, its default export is picked up here at build time;
 * without it every slot below is empty and the app runs as is.
 */

/** The signed-in account, as /api/auth/me returns it. Deployments may add
 *  their own fields, which arrive here untouched. */
export interface AccountInfo {
  name: string;
  /** The account key (user_id), under its historical name. */
  email: string;
  account_email?: string;
  role: string;
  status?: string;
  [field: string]: unknown;
}

export interface AccountGateContext {
  user: AccountInfo;
  pathname: string;
  /** Replace or patch the account the app holds. */
  setUser: (update: (prev: AccountInfo) => AccountInfo) => void;
  /** Adopt a freshly fetched /api/auth/me after the account was let in,
   *  playing the arrival animation. */
  admit: (me: AccountInfo) => void;
}

/** A page served at a fixed path, signed in or not. */
export interface ExtraPage {
  path: string;
  /** Page and tab title. */
  title: string;
  render: (props: { isLoggedIn: boolean; embedded?: boolean }) => ReactNode;
  /** Signed in on a desktop viewport, open it as a dialog over the app. */
  overlay?: boolean;
  /** Show it in the account menu, under this label. */
  menuLabel?: string;
  /** Its glyph in menus. */
  icon?: ReactNode;
}

/** A page of the admin console that a deployment adds. */
export interface AdminPage {
  /** Its path under /console/. */
  path: string;
  /** The navigation group it sits in: a core one ("Monitor", "Accounts",
   *  "Library") or a new one, placed after the group that holds `after`. */
  group: string;
  /** The `to` of the entry it follows; at the group's end without one. */
  after?: string;
  element: ReactNode;
  nav: AdminNavItem;
}

/** Where a deployment announces its changes to signed-in readers. */
export interface WhatsNew {
  /** The page listing them: a path of the app (a page from `pages`) or a
   *  full URL, which opens in a new tab. */
  href: string;
  /**
   * An opaque id of the newest entry, such as its date ("2026-12-18"). While
   * it differs from the one this browser last saw, the entry carries a dot.
   * A browser that has seen none takes the current one as seen.
   */
  latest: string;
  /** The entry's label; "What's new" without one. */
  label?: string;
}

export interface HostedApp {
  /**
   * A screen to show instead of the app for this account (a consent screen,
   * an approval wait), or null to let it in. Called on every render, so it
   * must not use hooks itself; the element it returns may.
   */
  accountGate?: (ctx: AccountGateContext) => ReactElement | null;
  /** The signed-out home page. Without one, / goes to the sign-in page. */
  Landing?: ComponentType<{ isLoggedIn: boolean }>;
  /** Extra public pages, such as legal documents. */
  pages?: ExtraPage[];
  /**
   * A "What's new" entry in the account menu and the phone's More screen,
   * with a dot while there is an entry this browser has not seen.
   */
  whatsNew?: WhatsNew;
  /** Extra admin console pages. */
  adminPages?: AdminPage[];
  /** Rendered once for a signed-in account, beside the app (a cookie notice). */
  Chrome?: ComponentType;
  /**
   * The public site's top bar and footer, around the pages a signed-out
   * visitor may read (licenses, MCP). Without them the core shows a signed-out
   * visitor nothing but the sign-in page and shared answers.
   */
  SiteBar?: ComponentType<{ dark: boolean }>;
  SiteFooter?: ComponentType;
  /** What a signed-out visitor sees for a collection invite link. Without
   *  one, the link goes to the sign-in page and then joins the collection. */
  ShareLanding?: ComponentType;
  /** What the sign-in page tells someone new about the approval queue. */
  loginApprovalNote?: string;
  /** A line the sign-in page adds for someone who came from a sign-up
   *  button (`?intent=signup`), after "Continue with … to create your
   *  account." (and the approval note, under approval signup). */
  signupNote?: string;
  /** What the approval wait screen says about the review. */
  pendingReview?: ReactNode;
  /**
   * The wait screen's wording, for a deployment whose waiting accounts are
   * not waiting on an admin (a waitlist). Each part replaces the core's
   * approval wording; `body` replaces pendingReview.
   */
  pending?: {
    title?: ReactNode;
    body?: ReactNode;
    stepTitle?: ReactNode;
    stepHint?: ReactNode;
    /** The line about leaving, given the address the account is told at. */
    closing?: (email?: string) => ReactNode;
    /** The answer to "Check now" while still waiting. */
    stillWaiting?: ReactNode;
  };
  /** Whether an approved account is told by email. */
  emailsOnApproval?: boolean;
  /**
   * Where "Report a bug" sends a signed-in reader. Without one, the core's own
   * issue form for self-hosted instances; null leaves the link out.
   */
  bugReportUrl?: (() => string) | null;
  /** The sign-up button's label on the public pages. */
  signUpLabel?: string;
  /** An extra badge for an account in the admin approval queue, given its
   *  user id and email, or null for none. */
  pendingUserBadge?: (userId: string, email: string | null | undefined) => ReactNode;
  /** Where Firefox installs the browser extension from (a signed .xpi the
   *  deployment serves). Without one only the Chrome Web Store link shows. */
  firefoxExtensionUrl?: string;
  /** Sign-in buttons to offer when the server cannot be asked which exist. */
  signInFallback?: SignInProvider[];
  /**
   * The hosts profile pictures are served through the avatar proxy from
   * (the backend's avatarproxy.Hosts), each with how to ask it for a picture
   * px wide. Pictures from any other host are not shown.
   */
  avatarHosts?: Record<string, (url: URL, px: number) => URL>;
}

const found = import.meta.glob<{ default: HostedApp }>("./hosted/index.tsx", { eager: true });

/** The deployment's additions; every slot is empty without src/hosted/. */
export const hosted: HostedApp = Object.values(found)[0]?.default ?? {};

/** Whether this account gets the admin console. */
export function hasAdminPages(role: string | undefined): boolean {
  return role === "admin";
}

/** Whether the deployment adds its own admin pages. */
export function hasAdminAnalytics(): boolean {
  return (hosted.adminPages ?? []).length > 0;
}
