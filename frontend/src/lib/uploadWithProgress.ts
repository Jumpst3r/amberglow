import { noteServerError } from "./errorReporting";

export interface UploadResult {
  ok: boolean;
  status: number;
  /** Parsed JSON body, or {} when the body was not JSON. */
  data: Record<string, unknown>;
}

/**
 * POST a form with upload progress, which fetch cannot report. Used for
 * archive imports, which can run to hundreds of megabytes: without a
 * percentage the dialog looks stuck for minutes. Mirrors authFetch's handling
 * of 401 (session-expired event) and 5xx (request id noted for error reports).
 * Rejects only on a network failure.
 */
export function uploadWithProgress(
  url: string,
  body: FormData,
  onProgress: (fraction: number) => void,
): Promise<UploadResult> {
  return sendWithProgress("POST", url, body, (loaded, total) => onProgress(loaded / total));
}

/**
 * Send any body with upload progress, reported as bytes sent of the request
 * body's total. Same handling as uploadWithProgress.
 */
export function sendWithProgress(
  method: string,
  url: string,
  body: XMLHttpRequestBodyInit,
  onProgress: (loaded: number, total: number) => void,
): Promise<UploadResult> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open(method, url);
    xhr.withCredentials = true;
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && e.total > 0) onProgress(e.loaded, e.total);
    };
    xhr.onload = () => {
      if (xhr.status === 401) window.dispatchEvent(new CustomEvent("session-expired"));
      if (xhr.status >= 500) noteServerError(xhr.getResponseHeader("X-Request-ID"), xhr.status);
      let data: Record<string, unknown> = {};
      try { data = JSON.parse(xhr.responseText) as Record<string, unknown>; } catch { /* not JSON */ }
      resolve({ ok: xhr.status >= 200 && xhr.status < 300, status: xhr.status, data });
    };
    xhr.onerror = () => reject(new Error("network error"));
    xhr.onabort = () => reject(new Error("aborted"));
    xhr.send(body);
  });
}
