import { authFetch } from "./authFetch";
import { watchesUrl } from "./watchlist";

/** One thing somebody else did in a collection you own or joined, or a
 *  notification addressed to you alone (an approval, new discovery picks). */
export interface Notification {
  id: string;
  collection_id: string;
  collection_name: string;
  user_id: string;
  user_name: string;
  user_avatar: string;
  action: string;
  detail: Record<string, string>;
  created_at: string;
  /** Arrived after the last time the inbox was opened. */
  unread: boolean;
}

export interface NotificationsResponse {
  notifications: Notification[];
  /** Counted server-side, so it stays right past the page fetched here. */
  unread_count: number;
}

const EMPTY: NotificationsResponse = { notifications: [], unread_count: 0 };

export async function fetchNotifications(limit = 40): Promise<NotificationsResponse> {
  const res = await authFetch(`/api/user/notifications?limit=${limit}`, {
    credentials: "include",
  });
  if (!res.ok) return EMPTY;
  const data = await res.json().catch(() => null);
  if (!data || !Array.isArray(data.notifications)) return EMPTY;
  // `detail` is read field by field when an entry is worded; one entry sent
  // without it used to take the whole app down with it.
  const notifications = (data.notifications as Notification[]).map((n) => ({ ...n, detail: n.detail ?? {} }));
  return { notifications, unread_count: data.unread_count ?? 0 };
}

/** Moves the read-marker to `seenAt` (default: now), clearing the badge. */
export async function markNotificationsSeen(seenAt?: string): Promise<boolean> {
  const res = await authFetch("/api/user/notifications/seen", {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(seenAt ? { seen_at: seenAt } : {}),
  });
  return res.ok;
}

/** Empties the inbox up to `clearedAt` (default: now). Collection activity
 *  itself stays — clearing only hides it for this reader. */
export async function clearNotifications(clearedAt?: string): Promise<boolean> {
  const res = await authFetch("/api/user/notifications/clear", {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(clearedAt ? { cleared_at: clearedAt } : {}),
  });
  return res.ok;
}

/** Prose for one entry, addressed to the person reading the inbox. */
export function notificationLabel(action: string, detail: Record<string, string>): string {
  const doc = detail.document_name;
  switch (action) {
    case "highlight_created": {
      const text = detail.selected_text ?? "";
      const preview = text.length > 60 ? `${text.slice(0, 57)}…` : text;
      return `highlighted "${preview}"${doc ? ` in ${doc}` : ""}`;
    }
    case "highlight_deleted":
      return `removed a highlight${doc ? ` from ${doc}` : ""}`;
    case "note_added":
      return `added a note${doc ? ` on ${doc}` : ""}`;
    case "member_joined":
      return "joined the collection";
    case "member_left":
      return "left the collection";
    case "document_added":
      return `added ${doc ? `"${doc}"` : "a paper"}`;
    case "document_removed":
      return `removed ${doc ? `"${doc}"` : "a paper"}`;
    case "discovery_picks": {
      const title = detail.title ?? "";
      const preview = title.length > 70 ? `${title.slice(0, 67)}…` : title;
      const more = Number(detail.count ?? "1") - 1;
      if (!preview) return "New top picks in Discovery";
      return `New top pick: "${preview}"${more > 0 ? ` and ${more} more` : ""}`;
    }
    case "discovery_authors": {
      const author = detail.author ?? "An author you follow";
      const title = detail.title ?? "";
      const preview = title.length > 60 ? `${title.slice(0, 57)}…` : title;
      const more = Number(detail.count ?? "1") - 1;
      if (!preview) return `${author} has a new paper`;
      return `${author}: "${preview}"${more > 0 ? ` and ${more} more` : ""}`;
    }
    case "discovery_watch": {
      const query = detail.query ?? "";
      const title = detail.title ?? "";
      const preview = title.length > 60 ? `${title.slice(0, 57)}…` : title;
      const more = Number(detail.count ?? "1") - 1;
      const watch = query ? `New for “${query}”` : "New for a topic you watch";
      if (!preview) return watch;
      return `${watch}: "${preview}"${more > 0 ? ` and ${more} more` : ""}`;
    }
    case "paper_retracted": {
      const title = detail.document_name ?? "";
      const preview = title.length > 60 ? `${title.slice(0, 57)}…` : title;
      const what = retractionInboxVerb(detail.status);
      return preview ? `"${preview}" ${what}` : `A paper in your library ${what}`;
    }
    case "share_link_created":
      return "created a share link";
    case "account_approved":
      return "Your account was approved. Welcome!";
    case "signup_waiting":
      return `${detail.user_id ?? "Someone"} is waiting for approval`;
    case "signup_overdue":
      return `${detail.user_id ?? "A signup"} has waited more than ${detail.minutes ?? "30"} minutes for approval`;
    case "token_budget_warning":
      return "You have used most of this month's AI budget";
    default:
      return action.replace(/_/g, " ");
  }
}

function retractionInboxVerb(status: string | undefined): string {
  switch (status) {
    case "retraction": return "has been retracted";
    case "partial_retraction": return "has been partly retracted";
    case "withdrawal": return "has been withdrawn";
    case "removal": return "has been removed by its publisher";
    case "expression_of_concern": return "has an expression of concern";
    default: return "has a publisher notice";
  }
}

/** The first paper a discovery entry names, so the page it opens can put that
 *  paper in its detail pane. `dois` arrives as a JSON array (index-aligned
 *  with `titles`, so the first is the one the headline shows); entries from
 *  before it existed carry none, and open the page without a paper. */
function firstDoi(detail: Notification["detail"] | undefined): string | null {
  const dois: unknown = (detail as Record<string, unknown> | undefined)?.dois;
  if (!Array.isArray(dois)) return null;
  const doi = dois.find((d): d is string => typeof d === "string" && d.trim() !== "");
  return doi ? doi.trim() : null;
}

/** Where clicking an entry should take you: the paper if there is one,
 *  otherwise the collection it happened in. */
export function notificationLink(n: Notification): string {
  if (n.action === "signup_waiting" || n.action === "signup_overdue") return "/console/users";
  if (n.action === "account_approved") return "/library";
  if (n.action === "token_budget_warning") return "/settings";
  // News from a followed author or a watched topic opens the watching page
  // on that author's or topic's papers: the entry names one or two of them,
  // and the page has all of them, newest first. An entry from before the page
  // existed carries no id, and opens on everything found by its kind.
  // Each also opens the first paper it names in the detail pane (`open`), so
  // the click lands on the paper the entry's headline shows.
  if (n.action === "discovery_authors") {
    return watchesUrl({ author: n.detail?.author_id || null }, firstDoi(n.detail));
  }
  if (n.action === "discovery_watch") {
    const id = Number(n.detail?.watch_id);
    return watchesUrl({ topic: Number.isInteger(id) && id > 0 ? id : null }, firstDoi(n.detail));
  }
  if (n.action === "discovery_picks") {
    // "" is the unfiled bucket, which the discovery page tells apart from no
    // collection at all by the parameter being present.
    const doi = firstDoi(n.detail);
    return `/library/citations?collection=${encodeURIComponent(n.detail?.collection ?? "")}${doi ? `&open=${encodeURIComponent(doi)}` : ""}`;
  }
  const docId = n.detail?.document_id;
  return docId ? `/library?doc=${docId}` : `/library?collection=shared:${n.collection_id}`;
}

/** The collection an entry belongs to, for the line under it. Direct
 *  notifications carry no collection of their own; discovery picks name the
 *  one they were found for in their detail. */
export function notificationCollection(n: Notification): string {
  if (n.collection_name) return n.collection_name;
  if (n.action === "discovery_picks") return n.detail?.collection || "Unfiled";
  if (n.action === "discovery_authors") return "Followed authors";
  if (n.action === "paper_retracted") return "Your library";
  if (n.action === "discovery_watch") return `Watched topic · ${n.detail?.collection || "Unfiled"}`;
  return "";
}

export function relativeTime(dateStr: string): string {
  const diff = Date.now() - new Date(dateStr).getTime();
  const mins = Math.floor(diff / 60000);
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins}m ago`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs}h ago`;
  const days = Math.floor(hrs / 24);
  if (days < 7) return `${days}d ago`;
  return new Date(dateStr).toLocaleDateString();
}

/** Today / Yesterday / Earlier, in that order, skipping empty buckets. */
export function groupByDay(
  entries: Notification[],
): { label: string; items: Notification[] }[] {
  const now = new Date();
  const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const yesterdayStart = todayStart - 86400000;

  const buckets: { label: string; items: Notification[] }[] = [
    { label: "Today", items: [] },
    { label: "Yesterday", items: [] },
    { label: "Earlier", items: [] },
  ];
  for (const e of entries) {
    const t = new Date(e.created_at).getTime();
    if (t >= todayStart) buckets[0].items.push(e);
    else if (t >= yesterdayStart) buckets[1].items.push(e);
    else buckets[2].items.push(e);
  }
  return buckets.filter((b) => b.items.length > 0);
}

/* ── Structured view of one entry ────────────────────────────────
   The inbox mixes four kinds of news, and each comes from a section that
   already has a colour of its own: Watching violet, Discovery teal, the
   library amber. An entry is shown as an eyebrow naming where it came from,
   a headline (usually the paper), and a line of detail — rather than a
   sentence with the paper title quoted inside it. */

export type NotificationSource = "watching" | "discovery" | "library" | "alert" | "account";

export const SOURCE_LABEL: Record<NotificationSource, string> = {
  watching: "Watching",
  discovery: "Discovery",
  library: "Library",
  alert: "Alert",
  account: "Account",
};

export type NotificationGlyph =
  | "topic"
  | "author"
  | "discovery"
  | "highlight"
  | "note"
  | "document"
  | "documentRemoved"
  | "member"
  | "share"
  | "alert"
  | "account";

export interface NotificationView {
  source: NotificationSource;
  glyph: NotificationGlyph;
  /** What within the source: the topic, the author, the collection. */
  context: string;
  /** The line to read first — a paper title where there is one. */
  headline: string;
  /** True when the headline is a paper title rather than prose. */
  isTitle: boolean;
  /** A secondary line: what happened, or how many more there are. */
  detail: string;
}

export function notificationSource(action: string): NotificationSource {
  if (action === "discovery_watch" || action === "discovery_authors") return "watching";
  if (action.startsWith("discovery")) return "discovery";
  if (action === "paper_retracted" || action === "token_budget_warning") return "alert";
  if (action.startsWith("signup") || action === "account_approved") return "account";
  return "library";
}

function capitalize(s: string): string {
  return s ? s[0].toUpperCase() + s.slice(1) : s;
}

function morePapers(count: string | undefined): string {
  const more = Number(count ?? "1") - 1;
  if (!Number.isFinite(more) || more <= 0) return "";
  return `+${more} more paper${more === 1 ? "" : "s"}`;
}

export function describeNotification(n: Notification): NotificationView {
  const d = n.detail ?? {};
  const source = notificationSource(n.action);
  const doc = d.document_name ?? "";
  const who = n.user_name || "Someone";
  const collection = n.collection_name || "";
  switch (n.action) {
    case "discovery_watch": {
      const query = d.query ?? "";
      return {
        source,
        glyph: "topic",
        context: query ? `Topic: ${query}` : "Watched topic",
        headline: d.title || "New papers for a topic you watch",
        isTitle: !!d.title,
        detail: morePapers(d.count),
      };
    }
    case "discovery_authors":
      return {
        source,
        glyph: "author",
        context: `Author: ${d.author || "someone you follow"}`,
        headline: d.title || `${d.author || "An author you follow"} has a new paper`,
        isTitle: !!d.title,
        detail: morePapers(d.count),
      };
    case "discovery_picks":
      return {
        source,
        glyph: "discovery",
        context: `Top pick for ${d.collection || "Unfiled"}`,
        headline: d.title || "New top picks for you",
        isTitle: !!d.title,
        detail: morePapers(d.count),
      };
    case "paper_retracted":
      return {
        source,
        glyph: "alert",
        context: "Publisher notice",
        headline: doc || "A paper in your library",
        isTitle: !!doc,
        detail: capitalize(retractionInboxVerb(d.status)),
      };
    case "token_budget_warning":
      return {
        source,
        glyph: "alert",
        context: "AI budget",
        headline: "Most of this month's AI budget is used",
        isTitle: false,
        detail: "",
      };
    case "account_approved":
      return { source, glyph: "account", context: "Account", headline: "Your account was approved. Welcome!", isTitle: false, detail: "" };
    case "signup_waiting":
      return { source, glyph: "account", context: "Approvals", headline: `${d.user_id ?? "Someone"} is waiting for approval`, isTitle: false, detail: "" };
    case "signup_overdue":
      return {
        source,
        glyph: "account",
        context: "Approvals",
        headline: `${d.user_id ?? "A signup"} is still waiting`,
        isTitle: false,
        detail: `Over ${d.minutes ?? "30"} minutes`,
      };
    case "highlight_created": {
      const text = d.selected_text ?? "";
      return {
        source,
        glyph: "highlight",
        context: collection,
        headline: `${who} highlighted${doc ? ` in ${doc}` : ""}`,
        isTitle: false,
        detail: text ? `“${text}”` : "",
      };
    }
    case "highlight_deleted":
      return { source, glyph: "highlight", context: collection, headline: `${who} removed a highlight`, isTitle: false, detail: doc };
    case "note_added":
      return { source, glyph: "note", context: collection, headline: `${who} added a note`, isTitle: false, detail: doc };
    case "document_added":
      return { source, glyph: "document", context: collection, headline: `${who} added a paper`, isTitle: false, detail: doc };
    case "document_removed":
      return { source, glyph: "documentRemoved", context: collection, headline: `${who} removed a paper`, isTitle: false, detail: doc };
    case "member_joined":
      return { source, glyph: "member", context: collection, headline: `${who} joined`, isTitle: false, detail: "" };
    case "member_left":
      return { source, glyph: "member", context: collection, headline: `${who} left`, isTitle: false, detail: "" };
    case "share_link_created":
      return { source, glyph: "share", context: collection, headline: `${who} created a share link`, isTitle: false, detail: "" };
    default:
      return {
        source,
        glyph: source === "alert" ? "alert" : source === "account" ? "account" : "document",
        context: collection,
        headline: (n.user_name ? `${n.user_name} ` : "") + notificationLabel(n.action, d),
        isTitle: false,
        detail: "",
      };
  }
}

/** The filters the inbox offers. "activity" folds the library, alerts and
 *  account news together: none of them is frequent enough to need its own. */
export type InboxFilter = "all" | "watching" | "discovery" | "activity";

export function matchesFilter(source: NotificationSource, filter: InboxFilter): boolean {
  if (filter === "all") return true;
  if (filter === "activity") return source !== "watching" && source !== "discovery";
  return source === filter;
}
