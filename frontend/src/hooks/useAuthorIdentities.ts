import { useEffect, useState } from "react";
import { authFetch } from "../lib/authFetch";

/** The person a byline name on a paper turned out to be (an OpenAlex profile). */
export interface AuthorIdentity {
  id: string;
  name: string;
  orcid?: string;
  affiliation?: string;
}

export interface IdentityQuery {
  name: string;
  doi?: string;
}

/** What is known about one name: still asking, nobody, or someone. */
export type IdentityState = "pending" | null | AuthorIdentity;

/** The server takes this many names per request. */
const BATCH = 10;
const DEBOUNCE_MS = 350;

// Answers outlive the component: the same names come back on every search
// that reaches them, and who they are does not change between searches.
const cache = new Map<string, AuthorIdentity | null>();
const keyOf = (q: IdentityQuery) => `${(q.doi ?? "").toLowerCase()}|${q.name.toLowerCase()}`;

/**
 * Who each of `queries` is, looked up in batches once the list has been
 * still for a moment, so typing does not send a request per keystroke.
 * A name with no DOI cannot be placed and is null at once.
 */
export function useAuthorIdentities(queries: readonly IdentityQuery[]): Map<string, IdentityState> {
  const [, setVersion] = useState(0);
  const signature = queries.map(keyOf).join("\n");

  useEffect(() => {
    const todo = queries.filter((q) => q.doi && !cache.has(keyOf(q))).slice(0, BATCH);
    if (todo.length === 0) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      authFetch("/api/user/author-identities", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ authors: todo.map((q) => ({ name: q.name, doi: q.doi })) }),
        signal: controller.signal,
      })
        .then((r) => (r.ok ? r.json() : Promise.reject(new Error(String(r.status)))))
        .then((data: { identities?: { name: string; doi: string; identity: AuthorIdentity | null }[] }) => {
          // Index the answers by position: the server returns them in order.
          (data.identities ?? []).forEach((res, i) => {
            if (todo[i]) cache.set(keyOf(todo[i]), res.identity ?? null);
          });
          setVersion((v) => v + 1);
        })
        .catch(() => {
          // Unknown for a minute, then forgotten: a failed lookup says
          // nothing about the name, so a later search asks again. The rows
          // show what the library knows in the meantime.
          if (controller.signal.aborted) return;
          for (const q of todo) cache.set(keyOf(q), null);
          setVersion((v) => v + 1);
          window.setTimeout(() => { for (const q of todo) cache.delete(keyOf(q)); }, 60_000);
        });
    }, DEBOUNCE_MS);
    return () => { window.clearTimeout(timer); controller.abort(); };
    // `signature` stands for `queries`, whose identity changes every render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [signature]);

  const out = new Map<string, IdentityState>();
  for (const q of queries) {
    const k = keyOf(q);
    out.set(k, !q.doi ? null : cache.has(k) ? cache.get(k)! : "pending");
  }
  return out;
}

export { keyOf as identityKey };
