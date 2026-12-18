import { useState } from "react";
import type { Source } from "../../types/conversation";
import { externalDoi, externalUrl } from "../../lib/externalSource";
import { UnpaywallImportButton } from "../library/discoveryPrimitives";

/**
 * What goes beside a paper research found outside the library: a badge
 * saying so, a link to its page, and the reader's own way to add it. Nothing
 * is added unless they press the button.
 *
 * Once the reader has added it, or the add found it already in the library,
 * the button's own badge says where it stands, and "Not in your library" is
 * no longer true: it goes, rather than contradicting the badge beside it.
 */
export default function ExternalPaperActions({ source, readOnly = false }: { source: Source; readOnly?: boolean }) {
  const doi = source.doi || externalDoi(source.doc_id);
  const [settled, setSettled] = useState(false);
  return (
    <span className="external-paper" onClick={(e) => e.stopPropagation()}>
      {!settled && (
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
      {!readOnly && doi && (
        <UnpaywallImportButton
          doi={doi}
          title={source.description || source.file_name}
          authors={source.authors}
          year={source.version}
          onImported={() => setSettled(true)}
        />
      )}
    </span>
  );
}
