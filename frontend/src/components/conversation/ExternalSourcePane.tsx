import { useState } from "react";
import type { Source } from "../../types/conversation";
import { externalDoi, externalLinkLabel, externalUrl } from "../../lib/externalSource";
import { shortAuthors } from "../../lib/authors";
import { displayTitle } from "../../lib/sourceDisplay";
import { UnpaywallImportButton } from "../library/discoveryPrimitives";

/**
 * A cited paper that research found outside the library, opened where a
 * library paper's PDF would be: the rail beside the answer, or the
 * full-screen source layer on a phone. There is no PDF to show, so it shows
 * what the answer drew on (the quoted passage of the abstract), with the
 * paper's own page one tap away and the reader's way to add it. Opening the
 * paper's site straight from the citation would throw a phone reader out of
 * the app, or out of the installed PWA.
 */
export default function ExternalSourcePane({
  docId,
  source,
  quote,
  url,
  readOnly = false,
  onClose,
}: {
  docId: string;
  /** The cited source, as the answer's sources know it. */
  source?: Source;
  /** The passage the citation quotes. */
  quote?: string;
  /** Where the paper can be read, when known from elsewhere (research steps). */
  url?: string;
  readOnly?: boolean;
  onClose: () => void;
}) {
  const title = displayTitle(source?.description || source?.file_name) || "A paper outside your library";
  const href = externalUrl({ doc_id: docId, url: source?.url || url, doi: source?.doi });
  const doi = source?.doi || externalDoi(docId);
  const abstract = source?.text?.trim() ?? "";
  const passage = quote?.trim() ?? "";
  const authors = shortAuthors(source?.authors ?? "");
  const year = source?.version;
  // Once added, or found already in the library, the button's own badge says
  // where the paper stands and "Not in your library" would contradict it.
  const [settled, setSettled] = useState(false);

  return (
    <div className="source-pane external-source">
      <div className="source-pane__head">
        <div className="source-pane__id">
          <div className="source-pane__title" title={title}>{title}</div>
          <div className="source-pane__sub">
            {authors && <span className="source-pane__authors">{authors}</span>}
            {year && <span>{year}</span>}
            {!settled && <span>{readOnly ? "Outside the library" : "Not in your library"}</span>}
          </div>
        </div>
        <button type="button" className="source-pane__close" onClick={onClose} aria-label="Close source" title="Close source">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" /></svg>
        </button>
      </div>

      <div className="external-source__body">
        {passage && (
          <figure className="external-source__quote">
            <figcaption className="external-source__label">Cited passage</figcaption>
            <blockquote>{passage}</blockquote>
          </figure>
        )}
        {abstract && abstract !== passage && (
          <section className="external-source__abstract" aria-label="Abstract">
            <h3 className="external-source__label">Abstract</h3>
            <p>{abstract}</p>
          </section>
        )}
        <p className="external-source__note">
          Found while researching this answer. Only its abstract was used, and there is no PDF here to open.
        </p>
        <div className="external-source__actions">
          <a className="external-source__view" href={href} target="_blank" rel="noopener noreferrer">
            {externalLinkLabel(href)}
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
              <polyline points="15 3 21 3 21 9" />
              <line x1="10" y1="14" x2="21" y2="3" />
            </svg>
          </a>
          {!readOnly && doi && (
            <UnpaywallImportButton
              doi={doi}
              title={source?.description || source?.file_name}
              authors={source?.authors}
              year={source?.version}
              prominent
              onImported={() => setSettled(true)}
            />
          )}
        </div>
      </div>
    </div>
  );
}
