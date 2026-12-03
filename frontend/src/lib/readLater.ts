import { authFetch } from "./authFetch";

export async function setReadLater(docId: string, on: boolean): Promise<boolean> {
  const res = await authFetch(`/api/user/documents/${docId}/read-later`, {
    method: "PUT",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ read_later: on }),
  });
  return res.ok;
}
