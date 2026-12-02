import type { ComponentType, ReactElement, ReactNode } from "react";
import type { AdminNavItem } from "./components/admin/adminNav";

/**
 * How a deployment adds to the open-source app without editing it.
 *
 * Code that only one deployment runs (the hosted service's admin console, its
 * legal pages, its signup approval screens) lives in src/hosted/ and is not
 * part of the open-source core. When that folder has an index.tsx, its default
 * export is picked up here at build time; when it has none, every slot below
 * is empty and the app runs without it.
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
  /** The navigation group it sits in ("Monitor", "Manage"). */
  group: string;
  /** The `to` of the entry it follows; at the group's end without one. */
  after?: string;
  element: ReactNode;
  nav: AdminNavItem;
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
  /** Extra public pages: legal documents, pages not written yet. */
  pages?: ExtraPage[];
  /** Extra admin console pages (the hosted service's analytics). */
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
  /** The approval wait's promise ("reviewed within 30 minutes"). */
  pendingReview?: ReactNode;
  /** Whether an approved account is told by email. */
  emailsOnApproval?: boolean;
  /** The sign-up button's label on the public pages (default "Sign up"). */
  signUpLabel?: string;
}

const found = import.meta.glob<{ default: HostedApp }>("./hosted/index.tsx", { eager: true });

/** The deployment's additions; every slot is empty without src/hosted/. */
export const hosted: HostedApp = Object.values(found)[0]?.default ?? {};

/** Whether this account gets the admin console. */
export function hasAdminPages(role: string | undefined): boolean {
  return role === "admin";
}

/** Whether the deployment adds its own admin pages (analytics). */
export function hasAdminAnalytics(): boolean {
  return (hosted.adminPages ?? []).length > 0;
}
