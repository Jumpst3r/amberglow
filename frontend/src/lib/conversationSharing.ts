import { authFetch } from "./authFetch";

export interface ConversationShareLink {
  id: string;
  token: string;
  url: string;
  created_at: string;
  /** Absent (or null) when the link lasts until it is revoked. */
  expires_at?: string | null;
}

/** The API builds `url` from its own Host header, which may be a separate API
 *  host rather than a page people can open. Build it from the frontend origin
 *  instead. */
function withPageUrl(link: ConversationShareLink): ConversationShareLink {
  return { ...link, url: `${window.location.origin}/share/conversation/${link.token}` };
}

/** A cited paper whose licence keeps the conversation off a public link. */
export interface RestrictedSource {
  doc_id: string;
  title: string;
  /** Canonical licence id ("arxiv-nonexclusive", "cc-by-nc", …); "" when unknown. */
  license: string;
  license_label: string;
  /** Its licence has not been looked up yet. */
  pending: boolean;
  /** The paper is gone, in the trash, or no longer readable by the sharer. */
  unavailable?: boolean;
  /** Pending, with nothing to look its licence up by (no DOI, no address it
   *  came from), as for a PDF uploaded from disk: it stays unchecked until
   *  the owner adds one. */
  needs_identifier?: boolean;
}

/** Why a paper keeps a conversation off a public link, and what the owner
 *  can do about it where they can. */
export function restrictedSourceReason(r: RestrictedSource): string {
  if (r.unavailable) return r.license_label || "No longer in your library";
  if (r.needs_identifier) {
    return "Licence unknown: it has no DOI to look the licence up by. Add the paper’s DOI in its Details and it is checked within a few minutes.";
  }
  if (r.pending) return "Licence not checked yet. It is looked up within a few minutes: try again shortly.";
  return r.license_label || "No open licence found";
}

/** The server refused a public link because of the cited papers' licences. */
export class ShareRestrictedError extends Error {
  readonly restricted: RestrictedSource[];
  constructor(message: string, restricted: RestrictedSource[]) {
    super(message);
    this.name = "ShareRestrictedError";
    this.restricted = restricted;
  }
}

async function failure(response: Response, fallback: string): Promise<Error> {
  const body = await response.json().catch(() => ({}));
  const message = typeof body.error === "string" ? body.error : fallback;
  if (body.code === "license_restricted") {
    return new ShareRestrictedError(message, Array.isArray(body.restricted_sources) ? body.restricted_sources : []);
  }
  return new Error(message);
}

export async function createConversationShareLink(
  conversationId: string,
  opts?: { neverExpires?: boolean },
): Promise<ConversationShareLink> {
  const response = await authFetch(`/api/user/conversations/${encodeURIComponent(conversationId)}/share-links`, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ never_expires: opts?.neverExpires ?? false }),
  });
  if (!response.ok) throw await failure(response, "Could not create share link.");
  return withPageUrl(await response.json());
}

interface ConversationShareStatus {
  /** The owner's live links, newest first. */
  links: ConversationShareLink[];
  /** False when a cited paper's licence does not allow a public link; the
   *  links above then no longer open for anyone. */
  shareable: boolean;
  restricted: RestrictedSource[];
}

/** The owner's live links to a conversation, and whether it may be shared. */
export async function getConversationShareStatus(conversationId: string): Promise<ConversationShareStatus> {
  const response = await authFetch(`/api/user/conversations/${encodeURIComponent(conversationId)}/share-links`, {
    credentials: "include",
  });
  if (!response.ok) throw await failure(response, "Could not load share links.");
  const body = (await response.json()) as {
    links?: ConversationShareLink[];
    shareable?: boolean;
    restricted_sources?: RestrictedSource[];
  };
  return {
    links: (body.links ?? []).map(withPageUrl),
    // An older server sends no verdict; creating a link still checks.
    shareable: body.shareable ?? true,
    restricted: body.restricted_sources ?? [],
  };
}

/** Make a live link permanent, or put it back on a 24-hour expiry from now. */
export async function setConversationShareLinkPermanent(linkId: string, permanent: boolean): Promise<ConversationShareLink> {
  const response = await authFetch(`/api/user/conversation-share-links/${encodeURIComponent(linkId)}`, {
    method: "PATCH",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ never_expires: permanent }),
  });
  if (!response.ok) throw await failure(response, "Could not update the link.");
  return withPageUrl(await response.json());
}

export async function revokeConversationShareLink(linkId: string): Promise<void> {
  const response = await authFetch(`/api/user/conversation-share-links/${encodeURIComponent(linkId)}`, {
    method: "DELETE",
    credentials: "include",
  });
  if (!response.ok) throw await failure(response, "Could not revoke the link.");
}
