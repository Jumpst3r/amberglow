import { useEffect, useRef, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { isPaperHostUrl, parsePaperLink } from "../../lib/paperLink";
import { NO_PDF_HINT, licenseReason } from "../../lib/discoveredImport";

/**
 * "Paste a link or DOI" — the way most papers arrive on a phone.
 *
 * A phone rarely has the PDF as a file; it has the page the reader found it
 * on. This takes an arXiv/bioRxiv/medRxiv link, a doi.org link, a bare DOI or
 * an arXiv id. A DOI is resolved to its open-access PDF first (the same
 * Unpaywall lookup Discover uses); everything else goes straight to the
 * importer, which says so plainly when a source is not one it can fetch.
 *
 * A DOI with no open-access copy — most ACM and IEEE papers — is still added,
 * as a reference without a PDF: it cites and exports straight away, and the
 * file can be attached from the paper's PDF tab once the reader has it.
 *
 * Any other web address is kept as a web page: cited by its URL and the day
 * it was added, never fetched. The reader names it from its detail pane.
 *
 * The server downloads a PDF only when its licence lets anyone redistribute it
 * (CC BY, CC BY-SA, CC0, public domain). For any other copy a DOI is added
 * as a reference and a link is not imported, and the reader is pointed at the
 * paper's page, to save the PDF with the browser extension or download it.
 */

interface Props {
  /** Collection the paper is filed in on arrival; "" leaves it unfiled. */
  collection: string;
  /** With no collection, ask the import worker to choose one (autofile). A
   *  confident pick into one of the reader's own collections is filed; anything
   *  else is offered in the paper's detail pane. */
  autoCollection?: boolean;
  /** Pre-filled from a share-sheet hand-off. */
  initialValue?: string;
  onImported: () => void;
  /** The input's id. The library's empty state shows this field while the
   *  importer (which has its own) can be open over it, so each needs one. */
  inputId?: string;
  /** Visible label above the input. */
  label?: string;
  /** Opens the file picker, offered when the server cannot fetch the PDF
   *  itself but the reader may have it. */
  onUploadPdf?: () => void;
}

/** Where the reader can get the PDF themselves. */
interface ManualLink { href: string; label: string }

type State =
  | { status: "idle" }
  | { status: "working" }
  | { status: "done"; message: string; link?: ManualLink }
  /** `doi`: the paper can still be added without its PDF, by this DOI. */
  | { status: "error"; message: string; link?: ManualLink; doi?: string; offerUpload?: boolean };


export default function ImportLinkField({ collection, autoCollection = false, initialValue = "", onImported, inputId = "import-link-input", label = "Paste a link or DOI", onUploadPdf }: Props) {
  const [value, setValue] = useState(initialValue);
  const [state, setState] = useState<State>({ status: "idle" });
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (initialValue) setValue(initialValue);
  }, [initialValue]);

  const parsed = parsePaperLink(value);
  // An address on none of the paper hosts is a web page to keep as one.
  const webPage = parsed?.kind === "url" && !isPaperHostUrl(parsed.url) ? parsed.url : null;

  const addWebPage = async (url: string) => {
    const res = await authFetch("/api/user/add-web-page", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ url, collection, ...(autoCollection && !collection ? { collection_mode: "auto" } : {}) }),
    });
    const data = await res.json().catch(() => ({}));
    if (data.is_duplicate) {
      setState({ status: "done", message: "That page is already in your library." });
    } else if (res.ok && data.doc_id) {
      setState({ status: "done", message: "Added as a web page, accessed today. Open it to give it a title, site and date." });
      setValue("");
      onImported();
    } else {
      setState({ status: "error", message: data.error ?? "Couldn't add that page." });
    }
  };

  const addReference = async (doi: string, manual?: { reason: string; link: ManualLink }) => {
    const res = await authFetch("/api/user/add-reference", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ doi, collection }),
    });
    const data = await res.json().catch(() => ({}));
    if (data.is_duplicate) {
      setState({ status: "done", message: "Already in your library." });
    } else if (res.ok && data.doc_id) {
      setState(manual
        ? { status: "done", message: `Added without a PDF. ${manual.reason}: download it and attach it from the paper's PDF tab.`, link: manual.link }
        : { status: "done", message: NO_PDF_HINT });
      setValue("");
      onImported();
    } else {
      setState({ status: "error", message: data.error ?? "Couldn't add that DOI." });
    }
  };

  const submit = async () => {
    if (!parsed || state.status === "working") return;
    setState({ status: "working" });
    try {
      if (webPage) {
        await addWebPage(webPage);
        return;
      }
      let pdfUrl: string | null = null;
      if (parsed.kind === "doi") {
        const res = await authFetch(`/api/user/resolve-unpaywall?doi=${encodeURIComponent(parsed.doi)}`, { credentials: "include" });
        if (!res.ok) throw new Error("Couldn't look that DOI up.");
        const data = await res.json();
        if (data.is_duplicate) {
          setState({ status: "done", message: "Already in your library." });
          return;
        }
        pdfUrl = data.pdf_url ?? null;
        if (!pdfUrl) {
          await addReference(parsed.doi);
          return;
        }
        if (data.server_import === false) {
          await addReference(parsed.doi, {
            reason: data.license_unchecked ? "Its licence couldn't be checked right now, so Amberglow can't download it yet" : licenseReason(data.license_label),
            link: { href: data.landing_url ?? pdfUrl, label: "Open the paper's page" },
          });
          return;
        }
      } else {
        pdfUrl = parsed.url;
      }
      const res = await authFetch("/api/user/import-from-url", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ url: pdfUrl, collection, ...(autoCollection && !collection ? { collection_mode: "auto" } : {}) }),
      });
      const data = await res.json().catch(() => ({}));
      if (data.code === "license_restricted") {
        setState({
          status: "error",
          message: `${licenseReason(data.license_label)}. Open it and save it with the browser extension, or download the PDF and upload it.`,
          link: { href: data.landing_url || pdfUrl, label: "Open the paper's page" },
        });
      } else if (data.is_duplicate) {
        setState({ status: "done", message: "Already in your library." });
      } else if (data.code === "license_unchecked") {
        // The source is down or busy: say what still works rather than only
        // "try again".
        const doi: string | undefined = data.doi || (parsed.kind === "doi" ? parsed.doi : undefined);
        setState({
          status: "error",
          message: doi || onUploadPdf
            ? "Couldn't check this paper's licence right now, so its PDF can't be fetched yet. You can add it now and attach the PDF later, or try again shortly."
            : data.error ?? "Couldn't check this paper's licence right now. Try again shortly.",
          doi,
          offerUpload: !!onUploadPdf,
        });
      } else if (res.ok && data.job_id) {
        setState({ status: "done", message: "Importing…" });
        setValue("");
        onImported();
      } else {
        setState({ status: "error", message: data.error ?? "Couldn't import that link." });
      }
    } catch (err) {
      setState({ status: "error", message: err instanceof Error ? err.message : "Couldn't import that link." });
    }
  };

  const addWithoutPdf = async (doi: string) => {
    if (state.status === "working") return;
    setState({ status: "working" });
    try {
      await addReference(doi);
    } catch {
      setState({ status: "error", message: "Couldn't add that paper." });
    }
  };

  return (
    <form
      className="import-link"
      onSubmit={(e) => { e.preventDefault(); void submit(); }}
    >
      <label className="import-link__label" htmlFor={inputId}>{label}</label>
      <div className="import-link__row">
        <input
          ref={inputRef}
          id={inputId}
          className="import-link__input"
          type="text"
          inputMode="url"
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          enterKeyHint="go"
          placeholder="arxiv.org/abs/…, 10.xxxx/…, or a web page's address"
          value={value}
          onChange={(e) => { setValue(e.target.value); if (state.status !== "working") setState({ status: "idle" }); }}
        />
        <button type="submit" className="import-link__btn" disabled={!parsed || state.status === "working"}>
          {state.status === "working" ? "Adding…" : webPage ? "Add page" : "Add"}
        </button>
      </div>
      {value.trim() && !parsed && state.status === "idle" && (
        <p className="import-link__msg">Paste an arXiv, bioRxiv or medRxiv link, a DOI, or a web page's address (https://…).</p>
      )}
      {(state.status === "done" || state.status === "error") && (
        <p className={`import-link__msg import-link__msg--${state.status}`} role="status">
          {state.message}
          {state.link && (
            <>
              {" "}
              <a href={state.link.href} target="_blank" rel="noopener noreferrer">{state.link.label} ↗</a>
            </>
          )}
        </p>
      )}
      {state.status === "error" && (state.doi || state.offerUpload) && (
        <div className="import-link__actions">
          {state.doi && (
            <button type="button" className="import-link__action" onClick={() => void addWithoutPdf(state.doi!)}>
              Add without PDF
            </button>
          )}
          {state.offerUpload && onUploadPdf && (
            <button type="button" className="import-link__action" onClick={onUploadPdf}>
              Upload the PDF
            </button>
          )}
        </div>
      )}
    </form>
  );
}
