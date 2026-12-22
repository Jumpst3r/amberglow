import type { ReactNode } from "react";
import type { Attention } from "./types";
import { hosted } from "../../ext";

/**
 * The admin console's sections, in one place. The app sidebar renders them as
 * its Admin panel on a desktop; the console renders them as a tab strip on a
 * phone, where there is no sidebar. Both read this list so the two cannot
 * drift apart.
 *
 * Grouped by what an admin comes for: how the deployment is doing, who uses
 * it, and the state of everyone's papers. A deployment's own pages join these
 * groups or add their own.
 */

export interface AdminNavItem {
  to: string;
  label: string;
  /** Exact match only — the overview is the console's index route. */
  end?: boolean;
  icon: ReactNode;
  /** The attention count shown on the row, 0 for none. */
  badge?: (a: Attention) => number;
  /** Words for the badge, for screen readers and the tooltip. */
  badgeLabel?: (n: number) => string;
  /** Extra words the command palette matches. */
  keywords?: string;
}

interface AdminNavGroup {
  label: string;
  items: AdminNavItem[];
}

const svg = (children: ReactNode) => (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    {children}
  </svg>
);

const CORE_NAV: AdminNavGroup[] = [
  {
    label: "Monitor",
    items: [
      {
        to: "/console",
        label: "Overview",
        end: true,
        icon: svg(
          <>
            <rect x="3" y="3" width="7" height="9" rx="1" />
            <rect x="14" y="3" width="7" height="5" rx="1" />
            <rect x="14" y="12" width="7" height="9" rx="1" />
            <rect x="3" y="16" width="7" height="5" rx="1" />
          </>,
        ),
      },
      {
        to: "/console/ingest",
        label: "Ingest & failed jobs",
        keywords: "uploads pdf queue failures errors retry dismiss imports",
        badge: (a) => a.failed_jobs_24h,
        badgeLabel: (n) => `${n} failed jobs in the last 24 hours to review`,
        icon: svg(
          <>
            <path d="M14 3v4a1 1 0 0 0 1 1h4" />
            <path d="M17 21H7a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h7l5 5v11a2 2 0 0 1-2 2z" />
            <path d="M12 11v4" />
            <circle cx="12" cy="17.5" r="0.6" fill="currentColor" />
          </>,
        ),
      },
    ],
  },
  {
    label: "Accounts",
    items: [
      {
        to: "/console/users",
        label: "Users",
        badge: (a) => a.pending_users,
        badgeLabel: (n) => `${n} waiting for approval`,
        keywords: "accounts approve deny suspend invite people",
        icon: svg(
          <>
            <circle cx="9" cy="8" r="3.5" />
            <path d="M2.5 20a6.5 6.5 0 0 1 13 0" />
            <path d="M16 4.5a3.5 3.5 0 0 1 0 7" />
            <path d="M18 14.5a6.5 6.5 0 0 1 3.5 5.5" />
          </>,
        ),
      },
      {
        to: "/console/audit",
        label: "Action log",
        keywords: "audit history log",
        icon: svg(
          <>
            <circle cx="12" cy="12" r="9" />
            <polyline points="12 7 12 12 15 14" />
          </>,
        ),
      },
    ],
  },
  {
    label: "Library",
    items: [
      {
        to: "/console/library-health",
        label: "Library health",
        keywords: "metadata coverage doi references citations missing",
        icon: svg(<path d="M20.8 4.6a5.5 5.5 0 0 0-7.8 0L12 5.7l-1-1.1a5.5 5.5 0 0 0-7.8 7.8L12 21l8.8-8.6a5.5 5.5 0 0 0 0-7.8z" />),
      },
      {
        to: "/console/chunks",
        label: "Chunks & storage",
        keywords: "embedding limit too large not embedded file size pages per user diagnostics",
        icon: svg(
          <>
            <rect x="3" y="3" width="7" height="7" rx="1" />
            <rect x="14" y="3" width="7" height="7" rx="1" />
            <rect x="3" y="14" width="7" height="7" rx="1" />
            <rect x="14" y="14" width="7" height="7" rx="1" />
          </>,
        ),
      },
      {
        to: "/console/maintenance",
        label: "Maintenance",
        keywords: "backfill refresh citations jobs schedule re-embed reembed index tracing",
        icon: svg(<path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.8-3.8a6 6 0 0 1-7.9 7.9l-6.9 6.9a2.1 2.1 0 0 1-3-3l6.9-6.9a6 6 0 0 1 7.9-7.9z" />),
      },
      {
        to: "/console/taxonomy",
        label: "Taxonomy",
        keywords: "fields subcategories venues conferences journals",
        icon: svg(
          <>
            <path d="M3 6h18M3 12h18M3 18h18" />
            <circle cx="6" cy="6" r="1.5" fill="currentColor" />
            <circle cx="10" cy="12" r="1.5" fill="currentColor" />
            <circle cx="14" cy="18" r="1.5" fill="currentColor" />
          </>,
        ),
      },
    ],
  },
];

let merged: AdminNavGroup[] | null = null;

/** The console's sections: the core ones, plus any pages a deployment adds
 *  (ext.tsx: adminPages), each placed where it asks to be. */
export function adminNav(): AdminNavGroup[] {
  if (merged) return merged;
  merged = CORE_NAV.map((g) => ({ ...g, items: [...g.items] }));
  for (const page of hosted.adminPages ?? []) {
    let group = merged.find((g) => g.label === page.group);
    if (!group) {
      // A group of the deployment's own, after the one its first page follows.
      group = { label: page.group, items: [] };
      const prev = merged.findIndex((g) => g.items.some((it) => it.to === page.after));
      merged.splice(prev < 0 ? merged.length : prev + 1, 0, group);
    }
    const at = group.items.findIndex((it) => it.to === page.after);
    group.items.splice(at < 0 ? group.items.length : at + 1, 0, page.nav);
  }
  return merged;
}

/** The nav entry for a console path, for page titles and breadcrumbs. */
export function adminNavItemFor(pathname: string): { group: AdminNavGroup; item: AdminNavItem } | null {
  const path = pathname.replace(/\/+$/, "") || "/";
  for (const group of adminNav()) {
    for (const item of group.items) {
      if (item.end ? path === item.to : path === item.to || path.startsWith(`${item.to}/`)) return { group, item };
    }
  }
  return null;
}
