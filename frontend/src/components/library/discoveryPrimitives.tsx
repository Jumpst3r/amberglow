/**
 * Shared components for the discovery surfaces.
 *
 * The citation feed, author lookup and the detail pane all need the same few
 * pieces: the open-access import button, a paginator and a plain reference
 * row. Kept out of `UserLibrary` so discovery components do not import their
 * own parent (an import cycle).
 */
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, useInRouterContext } from "react-router-dom";
import { ADD_WITHOUT_PDF_HINT, NO_PDF_HINT, QUEUED_HINT, addDiscoveredReference, importDiscoveredPaper, licenseReason, type UnpaywallState } from "../../lib/discoveredImport";
import { pageList } from "../../lib/pagination";
import AuthorLinks from "./AuthorLinks";
import { IconDownload } from "./icons";

// ── Unpaywall import button ───────────────────────────────────────
// Resolves OA availability for a known DOI via Unpaywall, then imports
// the PDF automatically. Falls back as below when it is not open access.
//
// The server fetches the PDF itself only when its licence lets anyone
// redistribute it (CC BY, CC BY-SA, CC0, public domain). For any other copy
// the reader is sent to the paper's page, to save it with the browser
// extension or download it and upload it themselves. The web app never asks
// the extension to fetch anything.
//
// Whenever no PDF can be fetched, the paper can still be added as a reference
// without one: it cites and exports straight away, and the PDF is attached
// from its PDF tab once the reader has it.

export function UnpaywallImportButton({ doi, title, authors, year, collection, onImported, prominent, label, start, startDelayMs = 0, onNeedsChoice, startWithoutPdf }: {
  doi: string;
  title?: string;
  authors?: string;
  year?: string;
  /** The collection to file the paper on as it arrives: the one whose feed
   *  surfaced it. Omitted (or "", the unfiled bucket) on surfaces with no
   *  collection scope, such as author lookup. */
  collection?: string;
  /** `withoutPdf` is set when the paper was added as a reference with no PDF
   *  (it is in the library now, not queued); `existingDocId` when nothing was
   *  added because the library already holds it. */
  onImported?: (doi: string, opts?: { withoutPdf?: boolean; existingDocId?: string }) => void;
  /** The pane's primary action: a filled control at the primary control
   *  height, rather than the tinted outline used inline in a list. */
  prominent?: boolean;
  /** The idle button's text; "Add to library" when omitted. */
  label?: string;
  /** Raised (to a new positive number) by an "Add all" beside the list:
   *  this button starts its add as if pressed, after startDelayMs, so a list
   *  of them does not all call the server in the same instant. */
  start?: number;
  startDelayMs?: number;
  /** Told whether the paper now waits on the reader: no PDF the server can
   *  fetch, so only "Add without PDF" (or getting the file) is left. */
  onNeedsChoice?: (doi: string, waiting: boolean) => void;
  /** Raised by "Add the rest without PDF": a paper waiting on that choice
   *  is added without its PDF, after startDelayMs. */
  startWithoutPdf?: number;
}) {
  const [state, setState] = useState<UnpaywallState>({ status: "idle" });
  // The fallback's own progress, kept apart so a failed add leaves the
  // "Get PDF" link (and the reason there is no PDF) on screen.
  const [refAdd, setRefAdd] = useState<{ status: "idle" | "adding" } | { status: "error"; message: string }>({ status: "idle" });

  const handleClick = async () => {
    if (state.status !== "idle" && state.status !== "error" && state.status !== "not_oa") return;
    setState({ status: "checking" });
    setRefAdd({ status: "idle" });
    // The resolve and the import are one call, so "Importing…" shows from
    // the start.
    const next = await importDiscoveredPaper({ doi, title, authors, year, collection });
    setState(next);
    if (next.status === "done") onImported?.(doi);
    else if (next.status === "duplicate") onImported?.(doi, { existingDocId: next.docId });
  };

  const clickRef = useRef(handleClick);
  useEffect(() => { clickRef.current = handleClick; });
  useEffect(() => {
    if (!start) return;
    const t = window.setTimeout(() => { void clickRef.current(); }, startDelayMs);
    return () => window.clearTimeout(t);
  }, [start, startDelayMs]);

  const waiting = state.status === "no_pdf" || state.status === "manual" || state.status === "not_oa";
  const needsChoiceRef = useRef(onNeedsChoice);
  useEffect(() => { needsChoiceRef.current = onNeedsChoice; });
  useEffect(() => { needsChoiceRef.current?.(doi, waiting); }, [doi, waiting]);
  useEffect(() => () => needsChoiceRef.current?.(doi, false), [doi]);

  const addWithoutPdf = async () => {
    if (refAdd.status === "adding") return;
    setRefAdd({ status: "adding" });
    const next = await addDiscoveredReference({ doi, collection });
    if (next.status === "error") { setRefAdd({ status: "error", message: next.message }); return; }
    setRefAdd({ status: "idle" });
    setState(next);
    onImported?.(doi, next.status === "reference" ? { withoutPdf: true }
      : next.status === "duplicate" ? { existingDocId: next.docId } : undefined);
  };

  const withoutPdfRef = useRef(addWithoutPdf);
  useEffect(() => { withoutPdfRef.current = addWithoutPdf; });
  const waitingRef = useRef(waiting);
  useEffect(() => { waitingRef.current = waiting; });
  useEffect(() => {
    if (!startWithoutPdf) return;
    const t = window.setTimeout(() => { if (waitingRef.current) void withoutPdfRef.current(); }, startDelayMs);
    return () => window.clearTimeout(t);
  }, [startWithoutPdf, startDelayMs]);

  if (state.status === "duplicate") {
    // Nothing was added, so "being added" would be wrong: say where it is.
    return (
      <span className="discover-import-dup" role="status">
        <span className="discover-import-badge discover-import-badge--dup">Already in your library</span>
        {state.docId && <OpenInLibraryLink docId={state.docId} />}
      </span>
    );
  }

  if (state.status === "done") {
    // Naming the shelf is the confirmation that the filing happened at all:
    // "queued" alone leaves the reader to go and check where it landed.
    return (
      <span className="discover-import-badge discover-import-badge--done">
        {collection ? `Being added to ${collection}` : "Being added to your library"}
      </span>
    );
  }
  if (state.status === "reference") {
    return (
      <span className="discover-import-badge discover-import-badge--done"
        title={NO_PDF_HINT}>
        {collection ? `Added to ${collection}, no PDF` : "Added without PDF"}
      </span>
    );
  }
  if (state.status === "error") {
    return (
      <div className="discover-import-err">
        <span className="discover-import-badge discover-import-badge--err" title={state.message}>Failed</span>
        <button className="discover-import-retry" onClick={() => setState({ status: "idle" })}>Retry</button>
        <button className="discover-import-retry" onClick={() => void addWithoutPdf()} disabled={refAdd.status === "adding"}
          title={ADD_WITHOUT_PDF_HINT}>
          {refAdd.status === "adding" ? "Adding…" : "Add without PDF"}
        </button>
      </div>
    );
  }
  if (state.status === "no_pdf" || state.status === "manual" || state.status === "not_oa") {
    // No PDF the server can fetch. Where to get it, and the option to add the
    // reference now and attach the file later.
    let link: ReactNode;
    let why: string;
    if (state.status === "no_pdf") {
      why = "There is an open-access page, but no PDF Amberglow can download.";
      link = (
        <a className="discover-link-btn" href={state.landingUrl} target="_blank" rel="noopener noreferrer"
          title="No downloadable PDF. Opens the open-access landing page.">
          View OA ↗
        </a>
      );
    } else if (state.status === "manual") {
      why = `${licenseReason(state.licenseLabel)}. Save it with the browser extension, or download it yourself.`;
      link = (
        <a className="discover-link-btn" href={state.landingUrl} target="_blank" rel="noopener noreferrer" title={why}>
          Get PDF ↗
        </a>
      );
    } else {
      why = "No open-access PDF was found.";
      link = (
        <a className="discover-import-badge discover-import-badge--err" href={state.landingUrl} target="_blank" rel="noopener noreferrer"
          title="No open-access PDF found. Opens the publisher page.">
          No PDF ↗
        </a>
      );
    }
    const hint = `${why} ${ADD_WITHOUT_PDF_HINT}.`;
    const adding = refAdd.status === "adding";
    const fallback = (
      <button
        type="button"
        className={prominent ? `discover-import-btn${adding ? " discover-import-btn--loading" : ""}` : "discover-import-retry"}
        onClick={() => void addWithoutPdf()}
        disabled={adding}
        title={ADD_WITHOUT_PDF_HINT}
      >
        {adding
          ? <>{prominent && <span className="spinner" style={{ width: 10, height: 10, borderWidth: 2 }} />}Adding…</>
          : "Add without PDF"}
      </button>
    );
    const err = refAdd.status === "error"
      ? <p className="discover-import-manual__hint discover-import-manual__hint--err" role="status">{refAdd.message}</p>
      : null;
    // In a list the tooltip is enough; the pane has room to say it, and on a
    // phone there is no tooltip to hover.
    return prominent
      ? (
        <div className="discover-import-manual">
          <div className="discover-import-manual__row">{fallback}{link}</div>
          <p className="discover-import-manual__hint">{hint}</p>
          {err}
        </div>
      )
      : (
        <div className="discover-import-err" title={hint}>
          {link}{fallback}
          {refAdd.status === "error" && (
            <span className="discover-import-badge discover-import-badge--err" role="alert">{refAdd.message}</span>
          )}
        </div>
      );
  }

  const isWorking = state.status === "checking" || state.status === "importing";
  return (
    <button
      className={`discover-import-btn${prominent ? " discover-import-btn--primary" : ""}${isWorking ? " discover-import-btn--loading" : ""}`}
      onClick={handleClick}
      disabled={isWorking}
      title="Check open-access availability and import"
    >
      {isWorking
        ? <><span className="spinner" style={{ width: 10, height: 10, borderWidth: 2 }} />{state.status === "checking" ? "Checking…" : "Importing…"}</>
        : <><IconDownload />{label ?? "Add to library"}</>
      }
    </button>
  );
}

/** A link to a paper in the library: a router link inside the app, a plain
 *  link where there is no router (an add-in pane). */
function OpenInLibraryLink({ docId }: { docId: string }) {
  const routed = useInRouterContext();
  const to = `/library/doc/${encodeURIComponent(docId)}`;
  const label = "Open";
  return routed
    ? <Link className="discover-link-btn" to={to} title="Open it in your library">{label}</Link>
    : <a className="discover-link-btn" href={to} title="Open it in your library">{label}</a>;
}

// ── Pagination control ─────────────────────────────────────────────

export function Paginator({ page, total, perPage, onPage }: { page: number; total: number; perPage: number; onPage: (n: number) => void }) {
  const totalPages = Math.ceil(total / perPage);
  if (totalPages <= 1) return null;
  const start = page * perPage + 1;
  const end = Math.min((page + 1) * perPage, total);
  return (
    <div className="discover-paginator" role="navigation" aria-label="Pagination">
      <span className="discover-paginator__count">{start}–{end} of {total}</span>
      <div className="discover-paginator__pages">
        <button className="discover-paginator__btn" onClick={() => onPage(page - 1)} disabled={page === 0} aria-label="Previous page">←</button>
        {pageList(page, totalPages).map((p, i) =>
          p === "…" ? (
            <span key={`gap-${i}`} className="discover-paginator__ellipsis" aria-hidden="true">…</span>
          ) : (
            <button
              key={p}
              className={`discover-paginator__page${p === page ? " discover-paginator__page--active" : ""}`}
              aria-current={p === page ? "page" : undefined}
              onClick={() => onPage(p)}
            >
              {p + 1}
            </button>
          )
        )}
        <button className="discover-paginator__btn" onClick={() => onPage(page + 1)} disabled={page >= totalPages - 1} aria-label="Next page">→</button>
      </div>
    </div>
  );
}

// ── Reference list row ─────────────────────────────────────────────

export function ReferenceRow({ rank, title, authors, doi, year, venue, citedByCount, citedByTitle, imported, inLibrary, onAuthorClick, onSelect, selected }: {
  rank?: number; title: string; authors?: string; year?: string; venue?: string; citedByCount?: number; citedByTitle?: string;
  imported?: boolean; inLibrary?: boolean;
  /** The paper's DOI, sent along with a click on one of its authors. */
  doi?: string;
  onAuthorClick?: (name: string, doi?: string) => void;
  /** When provided, the row becomes a selectable master-detail control. */
  onSelect?: () => void; selected?: boolean;
}) {
  const safeTitle = title?.trim() || "Untitled paper";
  const settled = imported || inLibrary;
  // Slim scan row mirroring the library list (.lib-card). Import happens on the
  // detail pane the row opens, never inline — the row stays a quiet record.
  return (
    <article
      className={`discover-ref-row${rank == null ? " discover-ref-row--norank" : ""}${settled ? " discover-ref-row--imported" : ""}${onSelect ? " discover-ref-row--selectable" : ""}${selected ? " discover-ref-row--selected" : ""}`}
      onClick={onSelect}
      onKeyDown={onSelect ? (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onSelect(); } } : undefined}
      tabIndex={onSelect ? 0 : undefined}
      role={onSelect ? "button" : undefined}
      aria-pressed={onSelect ? !!selected : undefined}
    >
      {rank != null && <span className="discover-ref-row__rank" aria-hidden="true">{rank}</span>}
      <div className="discover-ref-row__body">
        <h3 className="discover-ref-row__title" title={safeTitle}>{safeTitle}</h3>
        {authors && <p className="discover-ref-row__authors"><AuthorLinks authors={authors} doi={doi} max={4} onAuthorClick={onAuthorClick} /></p>}
        {(year || venue) && (
          <p className="discover-ref-row__bib" title={venue || undefined}>{year}{year && venue ? " · " : ""}{venue}</p>
        )}
      </div>
      <div className="discover-ref-row__rail">
        <div className="discover-ref-row__rail-top">
          {citedByCount != null && (
            <span className="discover-ref-row__count" title={citedByTitle ?? `Cited by ${citedByCount} library paper${citedByCount === 1 ? "" : "s"}`}>{citedByCount.toLocaleString()} cites</span>
          )}
        </div>
        {inLibrary
          ? <span className="discover-import-badge discover-import-badge--dup">In library</span>
          : imported
          ? <span className="discover-import-badge discover-import-badge--done" title={QUEUED_HINT}>Queued</span>
          : null}
      </div>
    </article>
  );
}

/**
 * Discovery's mark: the compass from the sidebar rail. It leads the section's
 * heading and the crumb back to it, so the workspace says which section it is
 * without the reader having to look at the rail.
 */
export function DiscoverMark() {
  return (
    <svg className="dsc-mark" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="12" cy="12" r="10" />
      <polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" />
    </svg>
  );
}
