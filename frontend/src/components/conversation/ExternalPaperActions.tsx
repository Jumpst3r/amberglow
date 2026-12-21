import type { Source } from "../../types/conversation";
import { externalDoi, externalUrl } from "../../lib/externalSource";
import { UnpaywallImportButton } from "../library/discoveryPrimitives";

/**
 * What goes beside a paper research found outside the library: a link to its
 * page and the reader's own way to add it. Nothing is added unless they
 * press the button.
 *
 * "Add to library" already says the paper is not in it, and once pressed the
 * button says where it stands, so a badge saying so only appears where there
 * is no button: a shared, read-only answer, or a paper without a DOI.
 */
export default function ExternalPaperActions({ source, readOnly = false, addAll, addAllDelayMs, addRestWithoutPdf, onNeedsChoice }: {
  source: Source;
  readOnly?: boolean;
  /** Raised by the reference list's "Add all": adds this paper too. */
  addAll?: number;
  addAllDelayMs?: number;
  /** Raised by "Add the rest without PDF": adds it without its PDF if it
   *  has none the server can fetch. */
  addRestWithoutPdf?: number;
  /** Told whether this paper waits on "Add without PDF". */
  onNeedsChoice?: (doi: string, waiting: boolean) => void;
}) {
  const doi = source.doi || externalDoi(source.doc_id);
  const canAdd = !readOnly && !!doi;
  return (
    <span className="external-paper" onClick={(e) => e.stopPropagation()}>
      {!canAdd && (
        <span
          className="external-paper__badge"
          title="Found on OpenAlex while researching this answer. Only its abstract was used."
        >
          {readOnly ? "Outside the library" : "Not in your library"}
        </span>
      )}
      <a className="external-paper__link" href={externalUrl(source)} target="_blank" rel="noopener noreferrer">
        View ↗
      </a>
      {canAdd && (
        <UnpaywallImportButton
          doi={doi}
          title={source.description || source.file_name}
          authors={source.authors}
          year={source.version}
          start={addAll}
          startDelayMs={addAllDelayMs}
          startWithoutPdf={addRestWithoutPdf}
          onNeedsChoice={onNeedsChoice}
        />
      )}
    </span>
  );
}
