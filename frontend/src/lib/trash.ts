import { authFetch } from "./authFetch";

// One paper in the trash. Narrower than a UserDocument: a trashed paper is a
// row to recognise and act on, not one to filter, sort or read metadata off.
export interface TrashedDocument {
  id: string;
  file_name: string;
  description: string;
  authors: string;
  collection: string;
  venue: string;
  pub_year: string;
  page_count: number;
  deleted_at: string;
  deleted_by: string;
  /** How many whole days are left before the reaper purges it. */
  days_remaining: number;
  purges_at: string;
  created_at: string;
}

export interface TrashState {
  documents: TrashedDocument[];
  retentionDays: number;
}

export const EMPTY_TRASH: TrashState = { documents: [], retentionDays: 30 };

export async function fetchTrash(): Promise<TrashState> {
  const res = await authFetch("/api/user/documents/trash", { credentials: "include" });
  if (!res.ok) throw new Error("failed to load trash");
  const data = await res.json();
  return {
    documents: Array.isArray(data?.documents) ? data.documents : [],
    retentionDays: typeof data?.retention_days === "number" ? data.retention_days : 30,
  };
}

export async function restoreDocument(id: string): Promise<boolean> {
  const res = await authFetch(`/api/user/documents/${id}/restore`, {
    method: "POST",
    credentials: "include",
  }).catch(() => null);
  return !!res?.ok;
}

export async function purgeDocument(id: string): Promise<boolean> {
  const res = await authFetch(`/api/user/documents/${id}/purge`, {
    method: "DELETE",
    credentials: "include",
  }).catch(() => null);
  return !!res?.ok;
}

export async function emptyTrash(): Promise<number> {
  const res = await authFetch("/api/user/documents/trash/empty", {
    method: "POST",
    credentials: "include",
  }).catch(() => null);
  if (!res?.ok) return 0;
  const data = await res.json().catch(() => null);
  return typeof data?.purged === "number" ? data.purged : 0;
}

/** How long is left, in the words a shelf full of dated rows reads best in. */
export function remainingLabel(days: number): string {
  if (days <= 0) return "Purged soon";
  if (days === 1) return "1 day left";
  return `${days} days left`;
}
