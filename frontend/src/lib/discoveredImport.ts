import { authFetch } from "./authFetch";

/* Shared wording for import states, so every surface says the same thing. */
export const QUEUED_HINT = "Being added to your library";
export const NO_PDF_HINT = "Added without a PDF. Attach one from the paper's PDF tab.";
export const ADD_WITHOUT_PDF_HINT = "Add the reference now and attach the PDF later";

/** Why the server won't fetch a PDF itself. */
export function licenseReason(label: string | undefined): string {
  return label
    ? `Its license (${label}) doesn't let Amberglow download it`
    : "It has no open license that lets Amberglow download it";
}

export type UnpaywallState =
  | { status: "idle" }
  | { status: "checking" }
  | { status: "importing" }
  | { status: "done" }
  /** Added as a reference with no PDF; one can be attached from its PDF tab. */
  | { status: "reference"; landingUrl?: string }
  /** Nothing was added: the library already holds the paper, as `docId`. */
  | { status: "duplicate"; docId?: string }
  | { status: "no_pdf"; landingUrl: string }
  | { status: "not_oa"; landingUrl: string }
  | { status: "manual"; landingUrl: string; licenseLabel: string }
  | { status: "error"; message: string };

interface DiscoveredImport {
  doi: string;
  title?: string;
  authors?: string;
  year?: string;
  collection?: string;
}

/**
 * Resolve a discovered paper's open-access copy and queue its import. Shared
 * by the pane's button and the library's pick rows, which import in one press
 * and only fall back to the pane when the paper needs the reader's hands.
 * Never throws: a failure is an "error" outcome.
 */
export async function importDiscoveredPaper({ doi, title, authors, year, collection }: DiscoveredImport): Promise<UnpaywallState> {
  try {
    // Resolve Unpaywall server-side so the API key stays out of the frontend.
    const res = await authFetch(`/api/user/resolve-unpaywall?doi=${encodeURIComponent(doi)}`, { credentials: "include" });
    if (!res.ok) throw new Error(`Resolve failed: ${res.status}`);
    const data = await res.json();
    // Already in the library: the server answers that before any lookup.
    if (data.is_duplicate) return duplicateOutcome(data);
    const pdfUrl: string | null = data.pdf_url ?? null;
    const landingUrl: string | null = data.landing_url ?? null;
    const isOa: boolean = data.is_oa ?? false;
    // An older server sends no verdict; the import itself still checks.
    const serverImport: boolean = data.server_import !== false;
    const licenseLabel: string = data.license_label ?? "";

    if (pdfUrl && !serverImport) {
      return { status: "manual", landingUrl: landingUrl ?? pdfUrl, licenseLabel };
    }
    if (pdfUrl) {
      const r = await authFetch("/api/user/import-from-url", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          url: pdfUrl,
          description: title ?? "",
          authors: authors ?? "",
          year: year ?? "",
          collection: collection ?? "",
        }),
      });
      const d = await r.json();
      if (d.code === "license_restricted") {
        return { status: "manual", landingUrl: d.landing_url || landingUrl || pdfUrl, licenseLabel: d.license_label ?? "" };
      }
      if (d.is_duplicate) return duplicateOutcome(d);
      if (d.job_id) return { status: "done" };
      return { status: "error", message: d.error ?? "Unknown error" };
    }
    if (isOa && landingUrl) return { status: "no_pdf", landingUrl };
    return { status: "not_oa", landingUrl: landingUrl ?? `https://doi.org/${doi}` };
  } catch (err) {
    return { status: "error", message: String(err) };
  }
}

/** The library already holds the paper: nothing was queued, so say where it
 *  is rather than that it is on its way. The import routes name the copy as
 *  `document_id` or `duplicate_of`. */
function duplicateOutcome(d: { document_id?: unknown; duplicate_of?: unknown }): UnpaywallState {
  const id = typeof d.document_id === "string" && d.document_id ? d.document_id
    : typeof d.duplicate_of === "string" && d.duplicate_of ? d.duplicate_of : "";
  return id ? { status: "duplicate", docId: id } : { status: "duplicate" };
}

/**
 * Add a discovered paper as a reference with no PDF, for when no copy can be
 * fetched for it (no open-access copy, or one whose licence keeps the server
 * from downloading it). It cites and exports straight away, and the reader
 * attaches the PDF from the paper's PDF tab once they have it. A paper the
 * library already holds is not added again: that comes back as "duplicate",
 * with the copy's id, so the reader is told where it is rather than that it
 * is on its way. Never throws.
 */
export async function addDiscoveredReference({ doi, collection }: Pick<DiscoveredImport, "doi" | "collection">): Promise<UnpaywallState> {
  try {
    const r = await authFetch("/api/user/add-reference", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ doi, collection: collection ?? "" }),
    });
    const d = await r.json().catch(() => ({}));
    if (d.is_duplicate) return duplicateOutcome(d);
    if (r.ok && d.doc_id) return { status: "reference" };
    return { status: "error", message: d.error ?? "Couldn't add that reference." };
  } catch (err) {
    return { status: "error", message: String(err) };
  }
}
