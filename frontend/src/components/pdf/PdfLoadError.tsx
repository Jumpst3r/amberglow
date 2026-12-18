/**
 * What the PDF area shows when the file can't be opened. A paper whose stored
 * file is gone (the server answers 404) says so plainly and points at where
 * another copy can be got; anything else is a failed load worth retrying.
 */
export type PdfLoadFailure = "missing" | "failed";

interface Props {
  failure: PdfLoadFailure;
  /** The paper's DOI, for a link to the publisher's copy. */
  doi?: string;
  onRetry: () => void;
}

export default function PdfLoadError({ failure, doi, onRetry }: Props) {
  const missing = failure === "missing";
  return (
    <div className="pdf-load-error" role="alert">
      <svg className="pdf-load-error__icon" width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" /><polyline points="14 2 14 8 20 8" />
        {missing
          ? <><line x1="9.5" y1="12.5" x2="14.5" y2="17.5" /><line x1="14.5" y1="12.5" x2="9.5" y2="17.5" /></>
          : <><line x1="12" y1="11" x2="12" y2="15" /><line x1="12" y1="18" x2="12.01" y2="18" /></>}
      </svg>
      <h3 className="attach-pdf__title">{missing ? "This paper's PDF is missing" : "Couldn't open this PDF"}</h3>
      <p className="attach-pdf__text">
        {missing
          ? "Its file can't be found. The paper's details, notes and highlights are still here."
          : "Check your connection and try again."}
        {missing && doi && <> Get a copy from the <a href={`https://doi.org/${doi}`} target="_blank" rel="noopener noreferrer">publisher</a>.</>}
      </p>
      <button type="button" className="attach-pdf__btn pdf-load-error__retry" onClick={onRetry}>Try again</button>
    </div>
  );
}
