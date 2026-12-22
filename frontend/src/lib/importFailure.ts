/**
 * What an import's failure means to the reader: a short reason, and whether
 * sending the same file again could end any differently.
 */

/** Refusals that name something the reader can clear first (room in their
 *  library), after which the same file goes through. */
const CLEARABLE_CODES = new Set(["storage_limit_exceeded", "document_limit_exceeded"]);

/** Failures that are about the file itself, so it fails the same way again. */
const FILE_AT_FAULT = [
  /password|encrypted/,
  /scanned|image[- ]only|\bocr\b/,
  /no (readable |selectable )?text/,
  /(not|isn't|isn’t) a (real |valid )?pdf|only pdf/,
  /damaged|corrupt/,
  /too (large|big)|maximum allowed size/,
  /unsupported/,
  /already (in|has)|duplicate/,
];

/** Whether retrying an import that failed with this message can help. An
 *  unknown failure is given the benefit of the doubt. */
export function canRetryImport(error: string | undefined): boolean {
  const m = (error ?? "").toLowerCase();
  // "Your library is full" also talks about size, but making room fixes it.
  if (/storage|library is full/.test(m)) return true;
  return !FILE_AT_FAULT.some((re) => re.test(m));
}

/** Whether sending a refused upload again can help. A 4xx is a verdict on the
 *  file, except where it says "not now" or names something that expires. */
export function canRetryUpload(status: number, body: { error?: unknown; code?: unknown } = {}): boolean {
  if (typeof body.code === "string" && CLEARABLE_CODES.has(body.code)) return true;
  // 404: the staged copy is gone, and a retry stages it again.
  const transient = status === 404 || status === 408 || status === 429 || status >= 500;
  return transient && canRetryImport(typeof body.error === "string" ? body.error : undefined);
}

/** A job's error as a short reason to put after "Failed". */
export function failureReason(err?: string): string {
  if (!err) return "import failed";
  const m = err.toLowerCase();
  if (m.includes("password") || m.includes("encrypted")) return "PDF is password-protected";
  if (m.includes("duplicate") || m.includes("already")) return "already in your library";
  if (m.includes("too large") || m.includes("size")) return "file too large";
  if (m.includes("network") || m.includes("timeout") || m.includes("fetch")) return "network error";
  if (m.includes("unsupported") || m.includes("format") || m.includes("not a pdf")) return "unsupported format";
  if (m.includes("extract") || m.includes("parse")) return "couldn't extract text";
  // Truncate raw error for unknown shapes; keep it readable.
  const trimmed = err.trim().replace(/\s+/g, " ");
  return trimmed.length > 80 ? trimmed.slice(0, 77) + "…" : trimmed;
}
