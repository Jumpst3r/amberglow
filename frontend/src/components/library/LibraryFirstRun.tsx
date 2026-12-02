import { useRef } from "react";
import { useNavigate, useLocation } from "react-router-dom";
import { useExtension } from "../../hooks/useExtension";
import { overlayLinkState } from "../../lib/overlayRoutes";
import { firstRunActions, type FirstRunAction } from "../../lib/firstRunActions";
import { EXAMPLE_PAPERS, EXAMPLE_COLLECTION_NAME } from "../../lib/exampleCollection";
import { EXAMPLE_FIRST_QUESTION } from "../../lib/firstQuestion";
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
 * It opens with the three things the product does, because a list of import
 * options alone never said what the papers were for. Then three ways to have a first paper inside a minute, in the order people
 * reach for them: a file they already have (dropped anywhere on the page —
 * which the library always accepted, but never said), a link they are
 * looking at, or the example shelf when they have neither. The routes that
 * need setting up elsewhere (Zotero, the extension, an agent) stay a line of
 * links underneath: alternatives, not steps.
 */
export default function LibraryFirstRun({ onUploadClick, onFilesPicked, onLinkImported, onImportZoteroClick }: Props) {
  const navigate = useNavigate();
  const location = useLocation();
  const { detected: extensionDetected } = useExtension();
  const { state: exampleImport, start: startExample } = useExampleImport();
  const isPhone = useIsPhone();
  const fileInputRef = useRef<HTMLInputElement>(null);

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
    if (action.id === "zotero") onImportZoteroClick?.();
    else pickFiles();
  };

  const exampleFailed = exampleImport.status === "done" && exampleImport.failed > 0;

  return (
    <div className="library-first-run">
      <h2 className="library-first-run__title">Start your library</h2>
      <ol className="library-first-run__steps" aria-label="How it works">
        {STEPS.map((step, i) => (
          <li key={step.title} className="library-first-run__step" aria-current={i === 0 ? "step" : undefined}>
            <span className="library-first-run__step-n" aria-hidden="true">{i + 1}</span>
            <span className="library-first-run__step-copy">
              <span className="library-first-run__step-title">{step.title}</span>
              <span className="library-first-run__step-hint">{step.hint}</span>
            </span>
          </li>
        ))}
      </ol>
      {exampleFailed && (
        <p className="library-first-run__notice" role="alert">
          {exampleImport.failed === EXAMPLE_PAPERS.length
            ? "Couldn't fetch the example papers from arXiv. Try again in a minute, or add a paper of your own."
            : `Couldn't fetch ${exampleImport.failed} of the example papers from arXiv.`}
        </p>
      )}

      {upload && (
        <div className="library-first-run__add">
          <button type="button" className="library-first-run__drop" onClick={pickFiles}>
            <svg className="library-first-run__drop-icon" width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
              <polyline points="17 8 12 3 7 8" />
              <line x1="12" y1="3" x2="12" y2="15" />
            </svg>
            <span className="library-first-run__drop-copy">
              <span className="library-first-run__drop-title">
                {isPhone ? "Choose PDFs" : <>Drop PDFs here, or <span className="library-first-run__drop-link">choose files</span></>}
              </span>
              <span className="library-first-run__drop-hint">{upload.hint}</span>
            </span>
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
          <ImportLinkField
            inputId="first-run-link"
            label="Or paste an arXiv link or DOI"
            collection=""
            onImported={() => onLinkImported?.()}
          />
        </div>
      )}

      {example && (
        <div className="library-first-run__example">
          <div className="library-first-run__example-copy">
            <p className="library-first-run__example-title">Or start with four example papers</p>
            <p className="library-first-run__example-hint">{example.hint}</p>
            <ul className="library-first-run__example-papers" aria-label={`In ${EXAMPLE_COLLECTION_NAME}`}>
              {EXAMPLE_PAPERS.slice(0, EXAMPLE_PREVIEW).map((p) => (
                <li key={p.arxivId} title={p.title}>{p.shortName ?? p.title} <span>{p.year}</span></li>
              ))}
              {EXAMPLE_PAPERS.length > EXAMPLE_PREVIEW && (
                <li className="library-first-run__example-more">+{EXAMPLE_PAPERS.length - EXAMPLE_PREVIEW} more</li>
              )}
            </ul>
            <p className="library-first-run__example-ask">
              <span>Then ask</span> {EXAMPLE_FIRST_QUESTION.split("?")[0]}?
            </p>
          </div>
          <button
            type="button"
            className="library-first-run__btn"
            onClick={() => run(example)}
            disabled={exampleRunning}
          >
            {exampleRunning ? "Loading…" : exampleFailed ? "Try again" : example.label}
          </button>
        </div>
      )}

      {more.length > 0 && (
        <p className="library-first-run__more">
          <span>Other ways in:</span>{" "}
          {more.map((action, i) => (
            <span key={action.id}>
              {i > 0 && <span aria-hidden="true"> · </span>}
              <button
                type="button"
                className="library-first-run__link"
                onClick={() => run(action)}
                title={action.hint}
              >
                {action.label}
              </button>
            </span>
          ))}
        </p>
      )}
    </div>
  );
}
