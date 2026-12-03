// Renders a reference list off the main thread. A whole library can be
// hundreds of entries, and citeproc-js works through them synchronously; in
// the page that would freeze the UI for seconds.

import type { CslItem, DocumentStyleId } from "./index";
import { renderText } from "./engine";

export interface ExportRequest {
  items: CslItem[];
  style: DocumentStyleId;
}

export type ExportResponse = { ok: true; entries: string[] } | { ok: false; error: string };

// The app's TypeScript config types `self` as a Window; this is the part of a
// worker's global scope used here.
const scope = self as unknown as {
  onmessage: ((e: MessageEvent<ExportRequest>) => void) | null;
  postMessage(message: ExportResponse): void;
};

scope.onmessage = (e) => {
  renderText(e.data.items, e.data.style)
    .then((entries) => scope.postMessage({ ok: true, entries }))
    .catch((err: unknown) => scope.postMessage({ ok: false, error: String(err) }));
};
