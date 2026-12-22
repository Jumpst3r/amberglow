import { useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { usePaperEnrichment } from "../../hooks/usePaperEnrichment";
import { ensureDocumentsLoaded, useDocuments } from "../../lib/documentsStore";
import { useFloatingGeometry } from "./useFloatingAnchor";
import type { AnchorRect } from "./types";
import { UnpaywallImportButton } from "../library/discoveryPrimitives";
import { CheckIcon, CloseIcon, CopyIcon, ExternalIcon, LocateIcon } from "./annotationIcons";
import RichText from "../RichText";

export interface ReferencePreview {
  title: string;
  authors: string;
  year: string;
  venue: string;
  doi: string;
  matchedDocId: string | null;
  /** Already fetched while resolving a raw PDF bibliography entry. */
  abstract?: string;
  citedByCount?: number;
  openAlexChecked?: boolean;
}

/** One reference card's life: it opens at once on the click and fills in. */
export type ReferenceCardState =
  | { status: "loading"; anchor: AnchorRect; marker: number | null; rawReference?: string }
  | { status: "ready"; anchor: AnchorRect; marker: number | null; rawReference: string; reference: ReferencePreview }
  | { status: "unavailable"; anchor: AnchorRect; marker: number | null; message: string };

interface Props {
  state: ReferenceCardState;
  collection?: string;
  alreadyImported: boolean;
  onImported: (doi: string) => void;
  onOpenDoc?: (docId: string) => void;
  /** Scroll the paper to the bibliography entry the link points at. */
  onShowInPaper?: () => void;
  onClose: () => void;
}

/** "A, B, C, D, E" → "A, B, C +2": a glance, not the author list. */
function shortAuthors(authors: string): string {
  const parts = authors.split(/\s*(?:,|;|\band\b)\s*/).filter(Boolean);
  if (parts.length <= 3) return authors;
  return `${parts.slice(0, 3).join(", ")} +${parts.length - 3}`;
}

/**
 * The card a citation link opens in the reader: what the cited work is, and
 * the one thing a reader wants to do with it (add it to the library). It is
 * anchored to the link with the same geometry as an annotation card, and it
 * never blocks the page: clicking back into the paper dismisses it.
 */
export default function ReferenceCard({ state, collection, alreadyImported, onImported, onOpenDoc, onShowInPaper, onClose }: Props) {
  const reference = state.status === "ready" ? state.reference : null;
  const { data, loading: enriching, error, fetchEnrichment } = usePaperEnrichment(
    reference && !reference.openAlexChecked ? reference.doi || null : null,
  );
  const [expanded, setExpanded] = useState(false);
  // The citation table and the server's lookup only sometimes know the paper
  // is already on a shelf; the reader's own document list always does.
  const library = useDocuments();
  useEffect(() => { ensureDocumentsLoaded(); }, []);
  const libraryDocId = useMemo(() => {
    const doi = reference?.doi?.toLowerCase();
    if (!doi) return null;
    return library.documents.find((d) => d.doi?.toLowerCase() === doi)?.id ?? null;
  }, [library.documents, reference?.doi]);
  const matchedDocId = reference?.matchedDocId ?? libraryDocId;
  const [copied, setCopied] = useState(false);
  const cardRef = useRef<HTMLElement | null>(null);

  const title = data?.title?.trim() || reference?.title || "";
  const authors = data?.oa_authors?.trim() || reference?.authors || "";
  const year = data?.oa_year?.trim() || reference?.year || "";
  const venue = data?.oa_venue?.trim() || reference?.venue || "";
  const abstract = data?.abstract?.trim() || reference?.abstract?.trim() || "";
  const citedBy = data?.cited_by_count ?? reference?.citedByCount;
  const rawReference = state.status === "unavailable" ? "" : state.rawReference ?? "";
  // A title that is just the bibliography text again adds nothing under it.
  const showRaw = !!rawReference && state.status === "ready" && !reference?.doi && rawReference !== title;

  const geometry = useFloatingGeometry(
    cardRef,
    state.anchor,
    true,
    `${state.status}|${title}|${abstract.length}|${expanded}|${enriching}|${citedBy ?? ""}`,
  );

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      onClose();
    };
    document.addEventListener("keydown", onKeyDown, true);
    return () => document.removeEventListener("keydown", onKeyDown, true);
  }, [onClose]);

  useEffect(() => {
    const onPointerDown = (e: PointerEvent) => {
      if (!cardRef.current?.contains(e.target as Node)) onClose();
    };
    document.addEventListener("pointerdown", onPointerDown, true);
    return () => document.removeEventListener("pointerdown", onPointerDown, true);
  }, [onClose]);

  function copyReference() {
    const text = rawReference || [authors, title, venue, year].filter(Boolean).join(". ");
    if (!text) return;
    void navigator.clipboard?.writeText(text).then(() => {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    }, () => {});
  }

  const style: CSSProperties = {
    left: geometry?.left ?? state.anchor.left,
    top: geometry?.top ?? state.anchor.top,
    visibility: geometry ? "visible" : "hidden",
    pointerEvents: geometry ? "auto" : "none",
    ["--anno-arrow-x" as string]: `${geometry?.arrowX ?? 20}px`,
  };

  const facts = [year, venue].filter(Boolean);
  // The marker the reader clicked, as the paper prints it.
  const marker = state.marker ? `[${state.marker}]` : null;

  let body: ReactNode;
  if (state.status === "loading") {
    body = (
      <div className="ref-card__body" aria-busy="true">
        {state.rawReference
          ? <p className="ref-card__raw ref-card__raw--pending">{state.rawReference}</p>
          : (
            <div className="ref-card__skeleton" aria-hidden="true">
              <span className="skeleton-line skeleton-line--long" />
              <span className="skeleton-line skeleton-line--medium" />
            </div>
          )}
      </div>
    );
  } else if (state.status === "unavailable") {
    body = (
      <div className="ref-card__body">
        <p className="ref-card__empty">{state.message}</p>
      </div>
    );
  } else {
    body = (
      <div className="ref-card__body">
        <h2 className="ref-card__title">{title || "Untitled reference"}</h2>
        {authors && <p className="ref-card__authors" title={authors}>{shortAuthors(authors)}</p>}
        {showRaw && <p className="ref-card__raw">{rawReference}</p>}
        {reference?.doi && enriching && !abstract && (
          <div className="ref-card__skeleton" aria-label="Loading abstract">
            <span className="skeleton-line skeleton-line--full" />
            <span className="skeleton-line skeleton-line--medium" />
          </div>
        )}
        {abstract && (
          <div className={`ref-card__abstract${expanded ? " ref-card__abstract--open" : ""}`}>
            <p><RichText text={abstract} mode="math" /></p>
            {abstract.length > 260 && (
              <button type="button" className="ref-card__more" onClick={() => setExpanded((v) => !v)}>
                {expanded ? "Show less" : "Show more"}
              </button>
            )}
          </div>
        )}
        {error && reference?.doi && (
          <button type="button" className="ref-card__more" onClick={() => fetchEnrichment(reference.doi)}>
            Couldn't load details. Retry
          </button>
        )}
      </div>
    );
  }

  let primary: ReactNode = null;
  if (state.status === "ready" && reference) {
    if (matchedDocId) {
      primary = onOpenDoc
        ? <button type="button" className="ref-card__primary" onClick={() => { onOpenDoc(matchedDocId); onClose(); }}>Open</button>
        : <span className="ref-card__status ref-card__status--ok"><CheckIcon size={12} />In your library</span>;
    } else if (alreadyImported) {
      primary = <span className="ref-card__status ref-card__status--ok"><CheckIcon size={12} />{collection ? `Being added to ${collection}` : "Being added to your library"}</span>;
    } else if (reference.doi && !library.settled) {
      // Never offer an import before knowing whether the paper is already here.
      primary = <span className="ref-card__status"><span className="anno-spinner" aria-hidden="true" />Checking library…</span>;
    } else if (reference.doi) {
      primary = <UnpaywallImportButton doi={reference.doi} title={title} authors={authors} year={year} collection={collection} onImported={onImported} />;
    } else {
      primary = <span className="ref-card__status" title="Without a DOI the paper can't be fetched automatically.">No DOI found</span>;
    }
  }

  return createPortal(
    <section
      ref={cardRef}
      className={["ref-card", geometry?.flipped ? "ref-card--flipped" : ""].filter(Boolean).join(" ")}
      style={style}
      role="dialog"
      aria-label={title ? `Reference: ${title}` : "Reference"}
      // Portaled to body, but React still bubbles its events up through the
      // viewer to whatever hosts it. Keep a click on the card on the card.
      onClick={(e) => e.stopPropagation()}
      onMouseDown={(e) => e.stopPropagation()}
      onPointerDown={(e) => e.stopPropagation()}
    >
      <header className="ref-card__head">
        {marker && <span className="ref-card__kicker">{marker}</span>}
        {facts.length > 0 && <span className="ref-card__facts">{facts.join(" · ")}</span>}
        {state.status === "loading" && <span className="anno-spinner ref-card__spinner" aria-label="Looking up reference" />}
        <button type="button" className="ref-card__icon-btn ref-card__close" onClick={onClose} title="Close (Esc)" aria-label="Close reference">
          <CloseIcon size={12} />
        </button>
      </header>

      {body}

      {state.status !== "loading" && (
        <footer className="ref-card__foot">
          {primary}
          {citedBy !== undefined && state.status === "ready" && (
            <span className="ref-card__cited" title="Citations counted by OpenAlex">{citedBy.toLocaleString()} citation{citedBy === 1 ? "" : "s"}</span>
          )}
          <span className="ref-card__tools">
            {onShowInPaper && (
              <button type="button" className="ref-card__icon-btn" onClick={() => { onShowInPaper(); onClose(); }} title="Show in paper" aria-label="Show the entry in the paper">
                <LocateIcon size={14} />
              </button>
            )}
            {state.status === "ready" && (
              <button type="button" className="ref-card__icon-btn" onClick={copyReference} title={copied ? "Copied" : "Copy reference"} aria-label="Copy reference">
                {copied ? <CheckIcon size={14} /> : <CopyIcon size={14} />}
              </button>
            )}
            {reference?.doi && (
              <a className="ref-card__icon-btn" href={`https://doi.org/${reference.doi}`} target="_blank" rel="noopener noreferrer" title={`Open doi.org/${reference.doi}`} aria-label="Open DOI">
                <ExternalIcon size={14} />
              </a>
            )}
          </span>
        </footer>
      )}
    </section>,
    document.body,
  );
}
