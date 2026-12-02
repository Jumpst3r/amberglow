import { authFetch } from "./authFetch";
import type { Highlight } from "./highlights";

export interface ShareLink {
  id: string;
  token: string;
  permission: "read" | "write";
  url: string;
  revoked: boolean;
  created_at: string;
  note?: string;
  preview_doc_ids?: string[];
  /** When the link stops working. Absent/null means it never expires. */
  expires_at?: string | null;
}

export interface SharedCollection {
  id: string;
  name: string;
  parent_id?: string;
  owner_id: string;
  owner_name: string;
  owner_avatar: string;
  permission: "read" | "write";
  document_count: number;
  children?: SharedCollection[];
}

/** Shared roots stay as the API's top-level list, while descendants are
 * nested below them so consumers that fetch documents or leave a share keep
 * addressing the actual shared root. */
export function flattenSharedCollections(
  roots: SharedCollection[],
): Array<{ shared: SharedCollection; depth: number }> {
  const out: Array<{ shared: SharedCollection; depth: number }> = [];
  const visit = (shared: SharedCollection, depth: number) => {
    out.push({ shared, depth });
    for (const child of shared.children ?? []) visit(child, depth + 1);
  };
  for (const root of roots) visit(root, 0);
  return out;
}

export function findSharedCollection(
  roots: SharedCollection[],
  id: string,
): SharedCollection | undefined {
  return flattenSharedCollections(roots).find(({ shared }) => shared.id === id)?.shared;
}

/** The path used to label a nested shared collection outside the tree itself.
 * Children only carry their own names because that is what the database stores;
 * pickers, however, need enough context to distinguish two "Drafts" folders
 * and make clear that a child is included in the share. */
export function sharedCollectionPath(
  roots: SharedCollection[],
  id: string,
): string | undefined {
  const visit = (shared: SharedCollection, parentPath: string): string | undefined => {
    const path = parentPath ? `${parentPath}/${shared.name}` : shared.name;
    if (shared.id === id) return path;
    for (const child of shared.children ?? []) {
      const found = visit(child, path);
      if (found) return found;
    }
    return undefined;
  };
  for (const root of roots) {
    const found = visit(root, "");
    if (found) return found;
  }
  return undefined;
}

/** Returns the selected shared collection and every nested collection below
 * it, which lets the library filter already-fetched root documents locally. */
export function sharedCollectionSubtreeIDs(
  roots: SharedCollection[],
  id: string,
): Set<string> {
  const selected = findSharedCollection(roots, id);
  const ids = new Set<string>();
  if (!selected) return ids;
  const visit = (shared: SharedCollection) => {
    ids.add(shared.id);
    for (const child of shared.children ?? []) visit(child);
  };
  visit(selected);
  return ids;
}

export interface CollectionDetail {
  id: string;
  /** The full path ("Thesis/Related Work"), which is how the name-addressed
   *  routes identify this collection. A bare name is only unique among a
   *  collection's siblings. */
  name: string;
  /** The collection's own name, for a tree that already draws the nesting. */
  label?: string;
  /** The collection this one sits in; absent at the top level. */
  parent_id?: string;
  /** How many people this collection is shared with. Drives the warning
   *  shown before an action would remove their access. */
  member_count?: number;
  sort_order?: number;
  archived?: boolean;
  folder_id?: string;
}

export interface CollectionFolder {
  id: string;
  owner_id: string;
  name: string;
  sort_order?: number;
}

export interface Collaborator {
  user_id: string;
  name: string;
  avatar_url: string;
  permission: "read" | "write";
  joined_at: string;
}

export interface ActivityEntry {
  id: string;
  user_name: string;
  user_avatar: string;
  action: string;
  detail: Record<string, string>;
  created_at: string;
}

export async function createShareLink(
  collectionId: string,
  permission: "read" | "write",
  opts?: { note?: string; previewDocIds?: string[]; neverExpires?: boolean },
): Promise<ShareLink | null> {
  const res = await authFetch(`/api/user/collections/${collectionId}/share-links`, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      permission,
      note: opts?.note ?? "",
      preview_doc_ids: opts?.previewDocIds ?? [],
      never_expires: opts?.neverExpires ?? false,
    }),
  });
  if (!res.ok) return null;
  const link: ShareLink = await res.json();
  link.url = `${window.location.origin}/share/${link.token}`;
  return link;
}

export async function listShareLinks(collectionId: string): Promise<ShareLink[]> {
  const res = await authFetch(`/api/user/collections/${collectionId}/share-links`, {
    credentials: "include",
  });
  if (!res.ok) return [];
  return res.json();
}

export async function revokeShareLink(linkId: string): Promise<boolean> {
  const res = await authFetch(`/api/user/share-links/${linkId}`, {
    method: "DELETE",
    credentials: "include",
  });
  return res.ok;
}

export async function acceptShareLink(
  token: string,
): Promise<{ id: string; name: string; owner_name: string; permission: string } | null> {
  const res = await authFetch("/api/user/share/accept", {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token }),
  });
  if (!res.ok) return null;
  return res.json();
}

// Renames an owned collection. Returns the server error message on failure
// (e.g. a name collision) so the caller can surface it inline.
/** Renames a collection. `ref` is its id where the library has one, and its
 *  path otherwise: a nested collection's path contains "/", which cannot be
 *  put in a URL segment, so the id is what addresses it. `newName` replaces
 *  only the collection's own name — a rename never moves it. */
export async function renameCollection(
  ref: string,
  newName: string,
): Promise<{ ok: true } | { ok: false; error: string }> {
  const res = await authFetch(`/api/user/collections/${encodeURIComponent(ref)}`, {
    method: "PATCH",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ name: newName }),
  });
  if (res.ok) return { ok: true };
  const data = await res.json().catch(() => ({}));
  return { ok: false, error: data.error || "Couldn't rename collection." };
}

/** Moves a collection into another one, or back to the top level when
 *  parentId is null. Addressed by id, not by name: the name a collection is
 *  moving under may already exist elsewhere in the tree.
 *
 *  A move into the collection's own subtree, or one that would nest too
 *  deeply, comes back as a 400 with the reason, which is shown as-is. */
export async function moveCollection(
  collectionId: string,
  parentId: string | null,
): Promise<{ ok: true } | { ok: false; error: string }> {
  const res = await authFetch(`/api/user/collections/${encodeURIComponent(collectionId)}/parent`, {
    method: "PATCH",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ parent_id: parentId ?? "" }),
  });
  if (res.ok) return { ok: true };
  const data = await res.json().catch(() => ({}));
  return { ok: false, error: data.error || "Couldn't move collection." };
}

export async function reorderCollections(collectionIds: string[]): Promise<{ ok: true } | { ok: false; error: string }> {
  const res = await authFetch("/api/user/collections/order", {
    method: "PATCH",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ids: collectionIds }),
  });
  if (res.ok) return { ok: true };
  const data = await res.json().catch(() => ({}));
  return { ok: false, error: data.error || "Couldn't reorder collections." };
}

export async function setCollectionArchived(
  ref: string,
  archived: boolean,
): Promise<{ ok: true } | { ok: false; error: string }> {
  const res = await authFetch(`/api/user/collections/${encodeURIComponent(ref)}/archive`, {
    method: "PATCH",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ archived }),
  });
  if (res.ok) return { ok: true };
  const data = await res.json().catch(() => ({}));
  return { ok: false, error: data.error || "Couldn't update collection." };
}

// Deletes an owned collection and the documents filed directly in it. The
// collections nested inside it are kept, and move up to take its place.
// `ref` is the collection's id, or its path when there is no id — see
// renameCollection.
export async function deleteCollection(ref: string): Promise<boolean> {
  const res = await authFetch(`/api/user/collections/${encodeURIComponent(ref)}`, {
    method: "DELETE",
    credentials: "include",
  });
  return res.ok;
}

export async function leaveSharedCollection(collectionId: string): Promise<boolean> {
  const res = await authFetch(`/api/user/shared-collections/${encodeURIComponent(collectionId)}`, {
    method: "DELETE",
    credentials: "include",
  });
  return res.ok;
}

/** The collections the reader has folded up in the library's tree. Stored per
 *  user rather than per browser, so a library keeps its shape everywhere. */
export async function fetchCollapsedCollections(): Promise<string[]> {
  const res = await authFetch("/api/user/preferences/collapsed-collections", {
    credentials: "include",
  });
  if (!res.ok) return [];
  const data = await res.json().catch(() => ({}));
  return (data.collapsed as string[]) ?? [];
}

export async function saveCollapsedCollections(collapsed: string[]): Promise<void> {
  await authFetch("/api/user/preferences/collapsed-collections", {
    method: "PUT",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ collapsed }),
  }).catch(() => {});
}

/** How many papers the collections shared with the reader hold. The library's
 *  "All papers" lists them alongside the reader's own, so its count has to
 *  include them too. A root's count already covers its nested collections. */
export function sharedDocumentTotal(roots: SharedCollection[]): number {
  return roots.reduce((n, sc) => n + (sc.document_count ?? 0), 0);
}

export async function fetchSharedCollections(): Promise<SharedCollection[]> {
  const res = await authFetch("/api/user/shared-collections", {
    credentials: "include",
  });
  if (!res.ok) return [];
  return res.json();
}

export async function fetchMembers(collectionId: string): Promise<Collaborator[]> {
  const res = await authFetch(`/api/user/collections/${collectionId}/members`, {
    credentials: "include",
  });
  if (!res.ok) return [];
  return res.json();
}

export async function removeMember(
  collectionId: string,
  userId: string,
): Promise<boolean> {
  const res = await authFetch(
    `/api/user/collections/${collectionId}/members/${encodeURIComponent(userId)}`,
    { method: "DELETE", credentials: "include" },
  );
  return res.ok;
}

export async function fetchActivity(
  collectionId: string,
  limit = 20,
): Promise<ActivityEntry[]> {
  const res = await authFetch(
    `/api/user/collections/${collectionId}/activity?limit=${limit}`,
    { credentials: "include" },
  );
  if (!res.ok) return [];
  return res.json();
}

export async function fetchSharedDocuments(collectionId: string) {
  const res = await authFetch(
    `/api/user/shared/documents?collection_id=${encodeURIComponent(collectionId)}`,
    { credentials: "include" },
  );
  if (!res.ok) return [];
  return res.json();
}

export async function fetchSharedHighlights(documentId: string): Promise<Highlight[]> {
  const res = await authFetch(
    `/api/user/shared/highlights?document_id=${encodeURIComponent(documentId)}`,
    { credentials: "include" },
  );
  if (!res.ok) return [];
  return res.json();
}

/** Creates a collection. `parentId` nests it inside an existing one; pass null
 *  for a top-level collection. `name` is a single level — a "/" in it is
 *  rejected, since nesting is what the parent is for. */
export async function createCollection(
  name: string,
  parentId: string | null,
): Promise<{ ok: true } | { ok: false; error: string }> {
  const res = await authFetch("/api/user/collections", {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ name, parent_id: parentId ?? "" }),
  });
  if (res.ok) return { ok: true };
  const data = await res.json().catch(() => ({}));
  return { ok: false, error: data.error || "Couldn't create collection." };
}

export async function createCollectionFolder(name: string): Promise<{ ok: true; folder: CollectionFolder } | { ok: false; error: string }> {
  const res = await authFetch("/api/user/collection-folders", {
    method: "POST", credentials: "include",
    headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name }),
  });
  const data = await res.json().catch(() => ({}));
  return res.ok ? { ok: true, folder: data as CollectionFolder } : { ok: false, error: data.error || "Couldn't create folder." };
}

export async function renameCollectionFolder(id: string, name: string): Promise<{ ok: true } | { ok: false; error: string }> {
  const res = await authFetch(`/api/user/collection-folders/${encodeURIComponent(id)}`, {
    method: "PATCH", credentials: "include",
    headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name }),
  });
  const data = await res.json().catch(() => ({}));
  return res.ok ? { ok: true } : { ok: false, error: data.error || "Couldn't rename folder." };
}

export async function deleteCollectionFolder(id: string): Promise<{ ok: true } | { ok: false; error: string }> {
  const res = await authFetch(`/api/user/collection-folders/${encodeURIComponent(id)}`, { method: "DELETE", credentials: "include" });
  const data = await res.json().catch(() => ({}));
  return res.ok ? { ok: true } : { ok: false, error: data.error || "Couldn't delete folder." };
}

export async function setCollectionFolder(collectionRef: string, folderId: string | null): Promise<{ ok: true } | { ok: false; error: string }> {
  const res = await authFetch(`/api/user/collections/${encodeURIComponent(collectionRef)}/folder`, {
    method: "PATCH", credentials: "include",
    headers: { "Content-Type": "application/json" }, body: JSON.stringify({ folder_id: folderId ?? "" }),
  });
  const data = await res.json().catch(() => ({}));
  return res.ok ? { ok: true } : { ok: false, error: data.error || "Couldn't update folder." };
}

/** Files papers into a collection, addressed by path — "" empties them out of
 *  whatever they were in. The path may name levels that do not exist yet; the
 *  server creates them, exactly as an upload into a nested collection does. */
export async function fileDocuments(
  docIds: string[],
  collectionPath: string,
): Promise<{ ok: true; moved: number } | { ok: false; error: string }> {
  if (docIds.length === 0) return { ok: true, moved: 0 };
  const res = await authFetch("/api/user/documents/collection", {
    method: "PATCH",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ doc_ids: docIds, collection: collectionPath }),
  });
  if (res.ok) {
    const data = await res.json().catch(() => ({}));
    return { ok: true, moved: (data.updated as number) ?? docIds.length };
  }
  const data = await res.json().catch(() => ({}));
  return { ok: false, error: data.error || "Couldn't move those papers." };
}

/** Replaces the complete set of collection memberships for one or more papers. */
export async function setDocumentCollections(
  docIds: string[], collectionPaths: string[],
): Promise<{ ok: true; updated: number } | { ok: false; error: string }> {
  if (docIds.length === 0) return { ok: true, updated: 0 };
  const url = docIds.length === 1
    ? `/api/user/documents/${encodeURIComponent(docIds[0])}/collections`
    : "/api/user/documents/collections";
  const body = docIds.length === 1
    ? { collections: collectionPaths }
    : { doc_ids: docIds, collections: collectionPaths };
  const res = await authFetch(url, {
    method: "PATCH", credentials: "include",
    headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
  const data = await res.json().catch(() => ({}));
  return res.ok ? { ok: true, updated: (data.updated as number) ?? docIds.length } : { ok: false, error: data.error || "Couldn't update collections." };
}
