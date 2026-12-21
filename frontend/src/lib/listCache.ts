/**
 * The last copy of the lists the app opens on (the library and the chat
 * history), kept in IndexedDB between visits, so a returning reader sees their
 * shelf the moment the session is confirmed instead of after the whole library
 * has downloaded again. The network copy is always fetched as well and
 * replaces this one when it lands: this is a first paint, never the truth.
 *
 * Every record is stamped with the account it belongs to and read back only
 * for that account. Signing out clears the store (see clearListCache), and a
 * visit that finds nobody signed in clears it too.
 *
 * Best effort throughout: a browser without IndexedDB, a private window that
 * refuses it, or a corrupt record all fall through to the network as before.
 */

// Legacy name: renaming it would orphan every browser's existing cache.
const DB_NAME = "techno-rag-cache";
const STORE = "lists";
/** Older than this is not worth painting: it would mostly be corrected. */
const MAX_AGE_MS = 14 * 24 * 60 * 60 * 1000;

type ListKey = "documents" | "conversations" | "library-picks";

interface Rec<T> { owner: string; at: number; data: T }

let dbPromise: Promise<IDBDatabase | null> | null = null;

function openDb(): Promise<IDBDatabase | null> {
  dbPromise ??= new Promise<IDBDatabase | null>((resolve) => {
    try {
      if (typeof indexedDB === "undefined") return resolve(null);
      const req = indexedDB.open(DB_NAME, 1);
      req.onupgradeneeded = () => {
        if (!req.result.objectStoreNames.contains(STORE)) req.result.createObjectStore(STORE);
      };
      req.onsuccess = () => resolve(req.result);
      req.onerror = () => resolve(null);
      req.onblocked = () => resolve(null);
    } catch {
      resolve(null);
    }
  });
  return dbPromise;
}

function run<T>(mode: IDBTransactionMode, fn: (s: IDBObjectStore) => IDBRequest<T> | void): Promise<T | undefined> {
  return openDb().then((db) => new Promise<T | undefined>((resolve) => {
    if (!db) return resolve(undefined);
    try {
      const tx = db.transaction(STORE, mode);
      const req = fn(tx.objectStore(STORE));
      tx.oncomplete = () => resolve(req ? req.result : undefined);
      tx.onerror = () => resolve(undefined);
      tx.onabort = () => resolve(undefined);
    } catch {
      resolve(undefined);
    }
  }));
}

/** The cached list for this account, or null if there is none worth showing. */
export async function readList<T>(key: ListKey, owner: string): Promise<T | null> {
  if (!owner) return null;
  const rec = await run<Rec<T> | undefined>("readonly", (s) => s.get(key));
  if (!rec || rec.owner !== owner || Date.now() - rec.at > MAX_AGE_MS) return null;
  return rec.data;
}

const pendingWrites = new Map<ListKey, { owner: string; data: unknown }>();
let flushScheduled = false;

function flush() {
  flushScheduled = false;
  const batch = [...pendingWrites];
  pendingWrites.clear();
  void run("readwrite", (s) => {
    for (const [key, { owner, data }] of batch) s.put({ owner, at: Date.now(), data } satisfies Rec<unknown>, key);
  });
}

/** Remember a list for next time. Written when the browser is idle: cloning a
 *  large library is a few milliseconds that should not land on an interaction. */
export function writeList<T>(key: ListKey, owner: string, data: T): void {
  if (!owner) return;
  pendingWrites.set(key, { owner, data });
  if (flushScheduled) return;
  flushScheduled = true;
  const idle = (window as Window & { requestIdleCallback?: (cb: () => void, o?: { timeout: number }) => number }).requestIdleCallback;
  if (idle) idle(flush, { timeout: 2000 });
  else window.setTimeout(flush, 200);
}

/** Forget everything. Resolves once the store is empty, or after `waitMs`. */
export function clearListCache(waitMs = 400): Promise<void> {
  pendingWrites.clear();
  const cleared = run("readwrite", (s) => { s.clear(); }).then(() => undefined);
  return Promise.race([cleared, new Promise<void>((r) => window.setTimeout(r, waitMs))]);
}
