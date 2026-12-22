import { useEffect, useRef, useState } from "react";
import { useNavigate, useLocation } from "react-router-dom";
import { useExtension } from "../../hooks/useExtension";
import { overlayLinkState } from "../../lib/overlayRoutes";
import { firstRunActions, type FirstRunAction } from "../../lib/firstRunActions";
import { EXAMPLE_PAPERS, EXAMPLE_COLLECTION_NAME } from "../../lib/exampleCollection";
import { useExampleImport } from "../../hooks/useExampleImport";
import { useIsPhone } from "../../hooks/useMediaQuery";
import ImportLinkField from "./ImportLinkField";

interface Props {
  /** Opens the importer on its PDF tab. Used when no file hand-off is wired. */
  onUploadClick: () => void;
  /** Hands chosen files to the importer, as a drop onto the library does. */
  onFilesPicked?: (files: File[]) => void;
  /** A paper was queued from the inline link field. */
  onLinkImported?: () => void;
  /** Opens the importer on its Zotero tab. Absent where the importer has no
   *  Zotero entry to offer — the option is then left out rather than dead. */
  onImportZoteroClick?: () => void;
}

/** How many of the example shelf's papers to name, so the offer is concrete. */
const EXAMPLE_PREVIEW = 5;

/** What the product is, in the order it is used. The page is step one. */
const STEPS: { title: string; hint: string }[] = [
  { title: "Add papers", hint: "PDFs, a link or DOI, or your Zotero library." },
  { title: "Ask a question", hint: "About one paper or all of them." },
  { title: "Check the source", hint: "Each claim links to the passage it came from." },
];

/**
 * The library, for an account that has nothing in it yet.
 *
 * It opens with the three things the product does, then one main way to a
 * first paper, a file (dropped anywhere on the page), and one for a reader
 * with none to hand, the example shelf. Everything else (a link, Zotero, the
 * extension, an agent) is a line of links underneath; the link field unfolds
 * in place.
 */
export default function LibraryFirstRun({ onUploadClick, onFilesPicked, onLinkImported, onImportZoteroClick }: Props) {
  const navigate = useNavigate();
  const location = useLocation();
  const { detected: extensionDetected } = useExtension();
  const { state: exampleImport, start: startExample } = useExampleImport();
  const isPhone = useIsPhone();
  const fileInputRef = useRef<HTMLInputElement>(null);
  const failureRef = useRef<HTMLParagraphElement>(null);
  const [linkOpen, setLinkOpen] = useState(false);

  const actions = firstRunActions({
    canImportZotero: !!onImportZoteroClick,
    extensionDetected,
    isPhone,
  });
  const upload = actions.find((a) => a.id === "upload");
  const example = actions.find((a) => a.id === "example");
  const more = actions.filter((a) => a.secondary);
  const exampleRunning = exampleImport.status === "running";

  const pickFiles = () => {
    if (onFilesPicked && fileInputRef.current) fileInputRef.current.click();
    else onUploadClick();
  };

  const run = (action: FirstRunAction) => {
    if (action.kind === "route" && action.to) {
      // Settings is an overlay on a desktop viewport: carry the background so
      // the library stays behind it and closing returns here.
      navigate(action.to, { state: overlayLinkState(location) });
      return;
    }
    if (action.id === "example") {
      // Placeholder cards go up at once, which swaps this page for the
      // import's progress; the outcome is kept outside it for that reason.
      startExample();
      return;
    }
    if (action.id === "link") {
      setLinkOpen((open) => !open);
      return;
    }
    if (action.id === "zotero") onImportZoteroClick?.();
    else pickFiles();
  };

  const exampleFailed = exampleImport.status === "done" && exampleImport.failed > 0;

  // The page was swapped for the import's progress and has just come back, so
  // the button that failed may be off a phone's screen.
  useEffect(() => {
    if (exampleFailed) failureRef.current?.scrollIntoView?.({ block: "nearest" });
  }, [exampleFailed]);

  return (
    <div className="library-first-run">
      <h2 className="library-first-run__title">Start your library</h2>
      <ol className="library-first-run__steps" aria-label="How it works">
        {STEPS.map((step, i) => (
          <li key={step.title} className="library-first-run__step">
            <span className="library-first-run__step-n" aria-hidden="true">{i + 1}</span>
            <span className="library-first-run__step-copy">
              <span className="library-first-run__step-title">{step.title}</span>
              <span className="library-first-run__step-hint">{step.hint}</span>
            </span>
          </li>
        ))}
      </ol>

      {upload && (
        <>
          <button type="button" className="library-first-run__drop" onClick={pickFiles}>
            <svg className="library-first-run__drop-icon" width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
              <polyline points="17 8 12 3 7 8" />
              <line x1="12" y1="3" x2="12" y2="15" />
            </svg>
            <span className="library-first-run__drop-copy">
              <span className="library-first-run__drop-title">{isPhone ? "Add your papers" : "Drop PDFs here"}</span>
              <span className="library-first-run__drop-hint">{upload.hint}</span>
            </span>
            <span className="library-first-run__drop-btn">{upload.label}</span>
          </button>
          {onFilesPicked && (
            <input
              ref={fileInputRef}
              type="file"
              accept="application/pdf,.pdf"
              multiple
              hidden
              onChange={(e) => {
                const files = Array.from(e.target.files ?? []);
                e.target.value = "";
                if (files.length > 0) onFilesPicked(files);
              }}
            />
          )}
        </>
      )}

      {example && (
        <div className="library-first-run__example">
          <div className="library-first-run__example-copy">
            <p className="library-first-run__example-title">No papers to hand? Start with four examples</p>
            <p className="library-first-run__example-hint">{example.hint}</p>
            <ul className="library-first-run__example-papers" aria-label={`In ${EXAMPLE_COLLECTION_NAME}`}>
              {EXAMPLE_PAPERS.slice(0, EXAMPLE_PREVIEW).map((p) => (
                <li key={p.arxivId} title={p.title}>{p.shortName ?? p.title} <span>{p.year}</span></li>
              ))}
              {EXAMPLE_PAPERS.length > EXAMPLE_PREVIEW && (
                <li className="library-first-run__example-more">+{EXAMPLE_PAPERS.length - EXAMPLE_PREVIEW} more</li>
              )}
            </ul>
          </div>
          <div className="library-first-run__example-go">
            {exampleFailed && (
              <p ref={failureRef} className="library-first-run__notice" role="alert">
                {exampleImport.failed === EXAMPLE_PAPERS.length
                  ? "Couldn't fetch the example papers from arXiv. Try again in a minute, or add a paper of your own."
                  : `Couldn't fetch ${exampleImport.failed} of the example papers from arXiv.`}
              </p>
            )}
            <button
              type="button"
              className="library-first-run__btn"
              onClick={() => run(example)}
              disabled={exampleRunning}
            >
              {exampleRunning ? "Loading…" : exampleFailed ? "Try again" : example.label}
            </button>
          </div>
        </div>
      )}

      {more.length > 0 && (
        <div className="library-first-run__more">
          <p className="library-first-run__more-label" id="first-run-more">More ways to start</p>
          <ul className="library-first-run__more-list" aria-labelledby="first-run-more">
            {more.map((action) => (
              <li key={action.id}>
                <button
                  type="button"
                  className="library-first-run__link"
                  onClick={() => run(action)}
                  title={action.hint}
                  aria-expanded={action.kind === "reveal" ? linkOpen : undefined}
                >
                  {action.label}
                </button>
              </li>
            ))}
          </ul>
          {linkOpen && (
            <ImportLinkField
              inputId="first-run-link"
              autoFocus
              collection=""
              onImported={() => onLinkImported?.()}
            />
          )}
        </div>
      )}
    </div>
  );
}
