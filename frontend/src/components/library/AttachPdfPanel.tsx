import { useRef, useState } from "react";
import { authFetch } from "../../lib/authFetch";

/**
 * The PDF tab of a paper that is in the library without its file — added from
 * a DOI with no open-access copy, or a .bib entry imported with nothing
 * attached. It says so, points at where the file can be got, and takes it.
 *
 * Attaching ingests the file into this same paper rather than adding a new
 * one, so its cite key, edited metadata, tags, notes and collections carry
 * over. Progress shows in the importing tray like any other ingest.
 */

interface Props {
  docId: string;
  doi?: string;
  /** The owner can attach; someone the collection is shared with cannot. */
  canAttach: boolean;
  /** "Web page", "Software", … for a kind of work that never had a PDF. */
  kind?: string;
  /** Where the work lives online, linked when it is not a paper. */
  sourceUrl?: string;
  /** A web page: what is missing is a copy of the page, not "its PDF". */
  web?: boolean;
  /** What the entry is called ("paper", "report", "book"). */
  noun?: string;
  /** The PDF came with an import and is being processed: say it is on its
   *  way rather than offering to attach one. */
  processing?: boolean;
  onAttached: () => void;
}

type State =
  | { status: "idle" }
  | { status: "uploading" }
  | { status: "queued" }
  | { status: "error"; message: string };

export default function AttachPdfPanel({ docId, doi, canAttach, kind, sourceUrl, web = false, noun = "paper", processing = false, onAttached }: Props) {
  const [state, setState] = useState<State>({ status: "idle" });
  const [dragOver, setDragOver] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  const upload = async (file: File) => {
    if (!file.name.toLowerCase().endsWith(".pdf")) {
      setState({ status: "error", message: "That isn't a PDF." });
      return;
    }
    setState({ status: "uploading" });
    const body = new FormData();
    body.append("file", file);
    try {
      const res = await authFetch(`/api/user/documents/${encodeURIComponent(docId)}/attach-pdf`, {
        method: "POST", credentials: "include", body,
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        setState({ status: "error", message: data.error ?? "Couldn't attach that PDF." });
        return;
      }
      setState({ status: "queued" });
      onAttached();
    } catch (err) {
      setState({ status: "error", message: err instanceof Error ? err.message : "Couldn't attach that PDF." });
    }
  };

  const doiUrl = doi ? `https://doi.org/${doi}` : "";

  if (processing) {
    return (
      <div className="attach-pdf attach-pdf--processing" role="status">
        <svg className="attach-pdf__icon attach-pdf__icon--spin" width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M21 12a9 9 0 1 1-6.2-8.55" />
        </svg>
        <h3 className="attach-pdf__title">Processing the PDF</h3>
        <p className="attach-pdf__text">
          This {noun}'s PDF came with the import and is being processed. It opens here when it's ready, usually within a few minutes.
        </p>
      </div>
    );
  }
  // Only a web link is offered: the URL came from an imported file.
  const pageUrl = kind && sourceUrl && /^https?:\/\//i.test(sourceUrl) ? sourceUrl : "";

  return (
    <div
      className={`attach-pdf${dragOver ? " attach-pdf--over" : ""}`}
      onDragOver={canAttach ? (e) => { e.preventDefault(); setDragOver(true); } : undefined}
      onDragLeave={canAttach ? () => setDragOver(false) : undefined}
      onDrop={canAttach ? (e) => {
        e.preventDefault();
        setDragOver(false);
        const file = e.dataTransfer.files?.[0];
        if (file) void upload(file);
      } : undefined}
    >
      <svg className="attach-pdf__icon" width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" /><polyline points="14 2 14 8 20 8" /><line x1="12" y1="18" x2="12" y2="12" /><line x1="9" y1="15" x2="15" y2="15" />
      </svg>
      <h3 className="attach-pdf__title">{web ? "No copy of this page" : kind ? `${kind}, no PDF` : `No PDF for this ${noun} yet`}</h3>
      <p className="attach-pdf__text">
        {web
          ? "It cites and exports by its address. To read, highlight and chat with it here, save the page as a PDF from your browser (Print, then Save as PDF) and attach it."
          : kind ? "It cites and exports like any other entry. If you have a PDF of it, attach it to read, annotate and chat." : "Attach the PDF to read, annotate and chat."}
        {pageUrl && <> <a href={pageUrl} target="_blank" rel="noopener noreferrer">Open it online</a>.</>}
        {!pageUrl && doiUrl && <> Get it from the <a href={doiUrl} target="_blank" rel="noopener noreferrer">publisher</a>.</>}
      </p>
      {canAttach ? (
        <>
          <input
            ref={inputRef}
            type="file"
            accept="application/pdf,.pdf"
            hidden
            onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ""; if (f) void upload(f); }}
          />
          <button
            type="button"
            className="attach-pdf__btn"
            onClick={() => inputRef.current?.click()}
            disabled={state.status === "uploading" || state.status === "queued"}
          >
            {state.status === "uploading" ? "Uploading…" : state.status === "queued" ? "Processing…" : "Attach PDF"}
          </button>
          <p className="attach-pdf__hint">or drop it here</p>
        </>
      ) : (
        <p className="attach-pdf__hint">{web ? "Only the page's owner can attach a copy." : `Only the ${noun}'s owner can attach its PDF.`}</p>
      )}
      {state.status === "queued" && (
        <p className="attach-pdf__msg" role="status">Attached. It will be readable once processing finishes.</p>
      )}
      {state.status === "error" && (
        <p className="attach-pdf__msg attach-pdf__msg--error" role="alert">{state.message}</p>
      )}
    </div>
  );
}
