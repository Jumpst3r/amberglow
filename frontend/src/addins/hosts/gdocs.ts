import type { CitationMark, DocHost, StoredData } from "../host";

// The Google Docs add-on is an Apps Script sidebar that frames this page. The
// document can only be reached from Apps Script, so every host call is a
// message to the sidebar, which runs the function of the same name in
// integrations/gdocs/Code.gs and posts the answer back.

const SIDEBAR_ORIGIN = /^https:\/\/[a-z0-9-]+\.googleusercontent\.com$/;

/** The sidebar's origin: the only window this page will talk to. */
export function sidebarOrigin(referrer: string, ancestorOrigins?: ArrayLike<string>): string | null {
  const candidates = [ancestorOrigins?.[0], referrer ? safeOrigin(referrer) : undefined];
  return candidates.find((o): o is string => !!o && SIDEBAR_ORIGIN.test(o)) ?? null;
}

function safeOrigin(url: string): string | undefined {
  try {
    return new URL(url).origin;
  } catch {
    return undefined;
  }
}

// Apps Script calls are slow (a second or more) but never this slow.
const CALL_TIMEOUT_MS = 60_000;

interface Reply {
  technorag: 1;
  id: number;
  result?: unknown;
  error?: string;
}

export function createGdocsHost(win: Window = window): DocHost {
  const origin = sidebarOrigin(win.document.referrer, win.location.ancestorOrigins);
  let seq = 0;
  const pending = new Map<number, { resolve: (v: unknown) => void; reject: (e: Error) => void }>();

  win.addEventListener("message", (e: MessageEvent) => {
    if (e.source !== win.parent || e.origin !== origin) return;
    const msg = e.data as Reply;
    if (!msg || msg.technorag !== 1) return;
    const p = pending.get(msg.id);
    if (!p) return;
    pending.delete(msg.id);
    if (msg.error !== undefined) p.reject(new Error(msg.error));
    else p.resolve(msg.result);
  });

  const call = <T>(fn: string, ...args: unknown[]): Promise<T> => {
    if (!origin) return Promise.reject(new Error("Open this from the Amberglow add-on in Google Docs."));
    const id = ++seq;
    return new Promise<T>((resolve, reject) => {
      // A sidebar from an older add-on version ignores functions it does
      // not relay; give up rather than wait for ever.
      const timer = win.setTimeout(() => {
        pending.delete(id);
        reject(new Error("Google Docs did not answer. Close and reopen the add-on, or update it."));
      }, CALL_TIMEOUT_MS);
      pending.set(id, {
        resolve: (v) => { win.clearTimeout(timer); (resolve as (v: unknown) => void)(v); },
        reject: (e) => { win.clearTimeout(timer); reject(e); },
      });
      win.parent.postMessage({ technorag: 1, id, fn, args }, origin);
    });
  };

  return {
    name: "gdocs",
    loadData: () => call<StoredData | null>("loadData"),
    saveData: (data) => call("saveData", data),
    // Apps Script reads the document afresh on every call.
    listCitations: async () => (await call<string[]>("listCitations")).map((id): CitationMark => ({ id })),
    insertCitation: (clusterId, text) => call("insertCitation", clusterId, text.text),
    setCitationTexts: (texts) =>
      call("setCitationTexts", Object.fromEntries(Object.entries(texts).map(([id, t]) => [id, t.text]))),
    hasBibliography: () => call<boolean>("hasBibliography"),
    writeBibliography: (bibliography, create, opts) => call("writeBibliography", bibliography, create, opts ?? {}),
    selectCitation: (clusterId) => call("selectCitation", clusterId),
    unlinkCitations: () => call("unlinkCitations"),
    openUrl: (url) => { win.open(url, "_blank", "noopener"); },
    // Kept in the user's Apps Script properties: this page is framed by
    // Google, where its own storage is partitioned and may be cleared.
    getToken: () => call<string | null>("getToken"),
    setToken: (token) => call("setToken", token),
  };
}
