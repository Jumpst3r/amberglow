import { sendWithProgress, type UploadResult } from "./uploadWithProgress";

/**
 * Send a Zotero export in pieces, then start its import.
 *
 * One request may not carry a large export: a reverse proxy in front of the
 * API can cap request bodies (commonly at 100 MB). So the export goes up as a
 * series of pieces (the server picks their size), each retried on its own if the
 * connection drops or the server hiccups, and a last request starts the same
 * import /api/user/import-zotero would. See backend/user/zotero_upload.go.
 *
 * Resolves with the final response (202 and a job_id on success), or with a
 * failed result whose data.error says what went wrong. Rejects only when a
 * request could not be sent at all after its retries.
 */

const BASE = "/api/user/import-zotero/uploads";

/** The server's cap on one export (maxZoteroImportBytes in the backend). */
export const ZOTERO_MAX_BYTES = 768 * 1024 * 1024;

/** Attempts per piece before giving up. */
const PIECE_ATTEMPTS = 4;

export type Send = (
  method: string,
  url: string,
  body: XMLHttpRequestBodyInit,
  onProgress: (loaded: number, total: number) => void,
) => Promise<UploadResult>;

interface ChunkedUploadDeps {
  send: Send;
  sleep: (ms: number) => Promise<void>;
}

const defaultDeps: ChunkedUploadDeps = {
  send: sendWithProgress,
  sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
};

function retryable(res: UploadResult): boolean {
  // Out of AI credits is a 429 too, but waiting a few seconds won't help.
  if (res.status === 429 && res.data?.code === "ai_credits_exhausted") return false;
  return res.status >= 500 || res.status === 408 || res.status === 429 || res.status === 0;
}

export async function uploadZoteroInChunks(
  file: File,
  fields: Record<string, string>,
  onProgress: (fraction: number) => void,
  deps: ChunkedUploadDeps = defaultDeps,
): Promise<UploadResult> {
  const { send, sleep } = deps;
  const noProgress = () => {};

  const start = await send(
    "POST",
    BASE,
    new Blob([JSON.stringify({ file_name: file.name, size: file.size })], { type: "application/json" }),
    noProgress,
  );
  if (!start.ok) return start;
  const uploadId = start.data.upload_id;
  const chunkSize = start.data.chunk_size;
  if (typeof uploadId !== "string" || typeof chunkSize !== "number" || chunkSize <= 0) {
    return { ok: false, status: start.status, data: { error: "The upload didn't start. Try again." } };
  }
  const base = `${BASE}/${encodeURIComponent(uploadId)}`;

  const chunks = Math.ceil(file.size / chunkSize);
  let sent = 0;
  onProgress(0);
  for (let i = 0; i < chunks; i++) {
    const piece = file.slice(i * chunkSize, Math.min(file.size, (i + 1) * chunkSize));
    let res: UploadResult | undefined;
    for (let attempt = 1; ; attempt++) {
      try {
        res = await send("PUT", `${base}/chunks/${i}`, piece, (loaded) =>
          onProgress((sent + Math.min(loaded, piece.size)) / file.size));
      } catch (err) {
        if (attempt >= PIECE_ATTEMPTS) throw err;
        res = undefined;
      }
      if (res && !retryable(res)) break;
      if (attempt >= PIECE_ATTEMPTS) break;
      onProgress(sent / file.size);
      await sleep(1000 * 2 ** (attempt - 1));
    }
    if (!res || !res.ok) {
      return res ?? { ok: false, status: 0, data: { error: "The upload kept failing. Check your connection and try again." } };
    }
    sent += piece.size;
    onProgress(sent / file.size);
  }

  // Starting the import is not retried: a second attempt would start a
  // second import, or be refused because the first is running.
  const form = new FormData();
  form.append("file_name", file.name);
  for (const [k, v] of Object.entries(fields)) form.append(k, v);
  return send("POST", `${base}/complete`, form, noProgress);
}
