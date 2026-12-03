import { useEffect } from "react";
import { useFocusTrap } from "../hooks/useFocusTrap";
import { useIsPhone } from "../hooks/useMediaQuery";
import { useSwipeDismiss } from "../hooks/useSwipeDismiss";

interface Props {
  onClose: () => void;
}

export default function ZoteroHelpModal({ onClose }: Props) {
  const dialogRef = useFocusTrap<HTMLDivElement>(true);
  const isPhone = useIsPhone();
  const panelRef = useSwipeDismiss<HTMLDivElement>({ onDismiss: onClose, enabled: isPhone });
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", handler);
    return () => window.removeEventListener("keydown", handler);
  }, [onClose]);

  return (
    <div
      ref={dialogRef}
      tabIndex={-1}
      className="zotero-help__backdrop"
      role="dialog"
      aria-modal="true"
      aria-labelledby="zotero-help-title"
      onClick={onClose}
    >
      <div ref={panelRef} className="zotero-help__panel" onClick={(e) => e.stopPropagation()}>
        {isPhone && <div className="sheet-grab" data-sheet-handle aria-hidden="true" />}
        <div className="zotero-help__header">
          <h2 id="zotero-help-title">Exporting a library from Zotero</h2>
          <button
            type="button"
            className="zotero-help__close"
            onClick={onClose}
            aria-label="Close"
          >
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <line x1="18" y1="6" x2="6" y2="18" />
              <line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        </div>

        <div className="zotero-help__body">
          <p className="zotero-help__intro">
            For Zotero 7 and later. Upload the <code>.zip</code> you make at
            the end; no need to unzip it. An <code>.rdf</code> on its own also
            works, but items come in as references, with open-access PDFs
            where available.
          </p>

          <ol className="zotero-help__steps">
            <li>
              <div className="zotero-help__step-text">
                <h3>1. Open the export dialog</h3>
                <p>
                  In Zotero, open <strong>File → Export Library…</strong> To
                  export one collection, select it in the sidebar first.
                </p>
              </div>
              <figure className="zotero-help__figure">
                <img src="/help/zotero/export-step-1.png" alt="Zotero File menu showing Export Library" />
              </figure>
            </li>

            <li>
              <div className="zotero-help__step-text">
                <h3>2. Choose “Zotero RDF” and tick “Export Files”</h3>
                <p>
                  Set <strong>Format</strong> to <strong>Zotero RDF</strong> and
                  enable <strong>Export Files</strong> so the PDF attachments
                  are written alongside the RDF metadata. Leave
                  <em> Export Notes</em> and <em>Include Annotations</em>{" "}
                  unchecked. Confirm with <strong>OK</strong> and pick a folder.
                </p>
              </div>
              <figure className="zotero-help__figure">
                <img src="/help/zotero/export-step-2.png" alt="Zotero export dialog with Zotero RDF and Export Files selected" />
              </figure>
            </li>

            <li>
              <div className="zotero-help__step-text">
                <h3>3. Compress the export folder into a .zip</h3>
                <p>
                  The export creates a folder containing
                  <code> My Library.rdf</code> and a <code>files/</code>{" "}
                  subdirectory. Right-click the folder and choose
                  <strong> Compress…</strong> to make a <code>.zip</code>.
                </p>
              </div>
              <figure className="zotero-help__figure">
                <img src="/help/zotero/compress.png" alt="File manager context menu with Compress option highlighted" />
              </figure>
            </li>

            <li>
              <div className="zotero-help__step-text">
                <h3>4. Upload the .zip here</h3>
                <p>
                  Upload the .zip. Papers you already have are skipped.
                </p>
              </div>
            </li>
          </ol>
        </div>
      </div>
    </div>
  );
}
