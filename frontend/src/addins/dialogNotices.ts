// The messages a ribbon command can show in the connect dialog. The command
// has no pane of its own, so it opens the dialog with `?message=<code>`; the
// dialog shows only the text a known code stands for, never text from the URL.

export const DIALOG_NOTICES = {
  "sign-in-first": "Open Amberglow from the ribbon and sign in first.",
  expired: "Your connection to Amberglow expired or was revoked. Open Amberglow from the ribbon and sign in again.",
  offline: "Can't reach Amberglow. Check your connection and try again.",
  "rate-limited": "Too many requests. Wait a moment and try again.",
  "too-large": "That's more than one request can carry. Try fewer papers at once.",
  "server-error": "Amberglow had a problem answering. Try again in a minute.",
  "papers-unavailable": "None of those papers could be loaded.",
  "unlink-unsupported": "This editor cannot unlink citations.",
  failed: "Something went wrong.",
} as const;

export type DialogNoticeCode = keyof typeof DIALOG_NOTICES;

export function isDialogNoticeCode(code: unknown): code is DialogNoticeCode {
  return typeof code === "string" && Object.prototype.hasOwnProperty.call(DIALOG_NOTICES, code);
}

/** The code for an error's message when it is one of the known notices, else the generic one. */
export function dialogNoticeCodeFor(err: unknown): DialogNoticeCode {
  const text = err instanceof Error ? err.message : "";
  for (const [code, notice] of Object.entries(DIALOG_NOTICES)) {
    if (notice === text) return code as DialogNoticeCode;
  }
  return "failed";
}
