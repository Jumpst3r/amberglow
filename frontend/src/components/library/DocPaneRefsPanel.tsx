import { useEffect, useMemo, useState } from "react";
import type { Citation, CitedByPaper } from "../../types/library";
import AuthorLinks from "./AuthorLinks";
import { UnpaywallImportButton } from "./discoveryPrimitives";
import { IconX } from "./icons";

/** How many rows land before "Load more" is offered. */
const PAGE = 25;

export type RefsPanelMode = "references" | "citedby";

/** The two lists reduce to one row shape, so the panel sorts, filters and
 *  renders them through a single path rather than twice. */
interface RefEntry {
  key: string;
  /** Position in the citing paper's own reference list — the "as cited" order.
   *  Meaningless for cited-by, where nothing was cited in an order. */
  order: number;
  title: string;
  authors: string;
  year: string;
  venue: string;
  doi: string;
  dblp: string;
  /** The paper in this library that this reference resolves to, if any. */
  matchedDocId: string | null;
}

type SortMode = "cited" | "newest" | "oldest" | "title" | "library";
type LibFilter = "any" | "in" | "out";

interface Props {
  mode: RefsPanelMode;
  /** The paper these references belong to — the label on the way back. */
  paperTitle: string;
  /** The shelf the paper is on, so a reference imported from here lands beside
   *  it rather than unfiled. */
  collection?: string;
  citations: Citation[];
  citedBy: CitedByPaper[];
  loading: boolean;
  /** Every DOI in the reader's library, lower-cased, so a cited-by row can say
   *  whether the citing paper is already on a shelf. */
  libraryDois: Set<string>;
  onOpenDoc?: (docId: string) => void;
  onOpenAuthor?: (name: string, doi?: string) => void;
  /** Back to the paper this panel was opened from. */
  onBack: () => void;
  /** Dismiss the detail pane entirely. */
  onClose: () => void;
}

/**
 * References and cited-by, as a sub-panel of the document detail pane.
 *
 * They used to be two previewed lists stacked under the AI summary, each
 * showing three rows behind a "show all" that grew the pane to whatever length
 * the paper's bibliography happened to be. A bibliography is a list to search
 * and sort, not a footnote to a summary — so it gets the pane, the way the
 * author lookup does: one step deeper, with a way back to the paper it belongs
 * to and its own filter and sort.
 *
 * Rows are not numbered. A reference's number belongs to the paper that cites
 * it, and this list re-orders freely — a "1." that means the first row rather
 * than the first citation is worse than no number at all.
 */
export default function DocPaneRefsPanel({
  mode, paperTitle, collection, citations, citedBy, loading, libraryDois,
  onOpenDoc, onOpenAuthor, onBack, onClose,
}: Props) {
  const isRefs = mode === "references";
  const [query, setQuery] = useState("");
  const [sort, setSort] = useState<SortMode>(isRefs ? "cited" : "newest");
  const [libFilter, setLibFilter] = useState<LibFilter>("any");
  const [shown, setShown] = useState(PAGE);
  // DOIs queued for import in this session, so a row reflects the click
  // without waiting for the library to refetch.
  const [imported, setImported] = useState<Set<string>>(new Set());

  // Swapping lists resets everything the reader set up for the other one.
  useEffect(() => {
    setQuery("");
    setSort(isRefs ? "cited" : "newest");
    setLibFilter("any");
    setShown(PAGE);
  }, [mode, isRefs]);

  // Escape steps back to the paper rather than closing the pane. The library
  // page listens for Escape on `document` too and would close the whole sheet,
  // so this runs in the capture phase and stops the event before it gets there.
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      const t = e.target;
      if (t instanceof HTMLInputElement || t instanceof HTMLTextAreaElement) return;
      e.stopPropagation();
      onBack();
    };
    document.addEventListener("keydown", handler, true);
    return () => document.removeEventListener("keydown", handler, true);
  }, [onBack]);

  const entries = useMemo<RefEntry[]>(() => {
    if (isRefs) {
      return citations.map((c, i) => ({
        key: String(c.id),
        order: i,
        title: c.parsed_title || c.raw_reference || "Untitled reference",
        authors: c.parsed_authors || "",
        year: c.parsed_year || "",
        venue: "",
        doi: c.reference_doi || "",
        dblp: c.dblp_rec || "",
        matchedDocId: c.matched_doc_id,
      }));
    }
    return citedBy.map((p, i) => ({
      key: p.citing_doi || `${p.id}-${i}`,
      order: i,
      title: p.title || p.citing_doi || "Untitled paper",
      authors: p.authors || "",
      year: p.pub_year || "",
      venue: p.venue || "",
      doi: p.citing_doi || "",
      dblp: "",
      // Cited-by rows are not matched against the library server-side; the DOI
      // is all there is to match on, and the reader's own DOIs answer it.
      matchedDocId: null,
    }));
  }, [isRefs, citations, citedBy]);

  /** A row counts as in the library when the reference matched a document, or
   *  when its DOI is one the library already holds. */
  const inLibrary = useMemo(() => {
    const f = (e: RefEntry) => !!e.matchedDocId || (!!e.doi && libraryDois.has(e.doi.toLowerCase()));
    return f;
  }, [libraryDois]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    let list = entries;
    if (q) list = list.filter((e) => e.title.toLowerCase().includes(q) || e.authors.toLowerCase().includes(q));
    if (libFilter === "in") list = list.filter(inLibrary);
    else if (libFilter === "out") list = list.filter((e) => !inLibrary(e));

    const yr = (e: RefEntry) => parseInt(e.year || "0", 10) || 0;
    const sorted = [...list];
    switch (sort) {
      case "cited": sorted.sort((a, b) => a.order - b.order); break;
      case "newest": sorted.sort((a, b) => yr(b) - yr(a)); break;
      case "oldest": sorted.sort((a, b) => yr(a) - yr(b)); break;
      case "title": sorted.sort((a, b) => a.title.localeCompare(b.title)); break;
      case "library": sorted.sort((a, b) => (inLibrary(b) ? 1 : 0) - (inLibrary(a) ? 1 : 0) || yr(b) - yr(a)); break;
    }
    return sorted;
  }, [entries, query, libFilter, sort, inLibrary]);

  // A narrowed list starts at the top again: paging past rows that are no
  // longer there is how "showing 40 of 6" happens.
  useEffect(() => { setShown(PAGE); }, [query, libFilter, sort]);

  const page = filtered.slice(0, shown);
  const heading = isRefs ? "References" : "Cited by";
  const inLibraryCount = useMemo(() => entries.filter(inLibrary).length, [entries, inLibrary]);

  return (
    <>
    <div className="doc-refs-panel" aria-label={heading}>
      <div className="doc-refs-panel__crumbs">
        <button type="button" className="doc-refs-panel__back" onClick={onBack} title="Back to the paper">
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="19" y1="12" x2="5" y2="12" /><polyline points="12 19 5 12 12 5" /></svg>
          <span className="doc-refs-panel__back-label">{paperTitle}</span>
        </button>
        <button type="button" className="doc-pane-close-btn icon-btn" onClick={onClose} title="Close panel" aria-label="Close panel">
          <IconX />
        </button>
      </div>

      <div className="doc-refs-panel__head">
        <h2 className="doc-refs-panel__title">{heading}</h2>
        <span className="doc-refs-panel__count">{loading ? "…" : entries.length}</span>
      </div>

      <div className="doc-refs-panel__toolbar">
        <div className="doc-refs-panel__search">
          <span className="doc-refs-panel__search-icon" aria-hidden="true">
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><circle cx="11" cy="11" r="8" /><line x1="21" y1="21" x2="16.65" y2="16.65" /></svg>
          </span>
          <input
            className="doc-refs-panel__search-input"
            type="search"
            value={query}
            placeholder="Filter by title or author"
            aria-label={`Filter ${heading.toLowerCase()} by title or author`}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => e.stopPropagation()}
          />
        </div>

        <label className="doc-refs-panel__select">
          <span className="doc-refs-panel__select-label">Sort</span>
          <select value={sort} onChange={(e) => setSort(e.target.value as SortMode)} aria-label={`Sort ${heading.toLowerCase()}`}>
            {isRefs && <option value="cited">As cited</option>}
            <option value="newest">Newest first</option>
            <option value="oldest">Oldest first</option>
            <option value="title">Title A–Z</option>
            <option value="library">In library first</option>
          </select>
        </label>

        <label className="doc-refs-panel__select">
          <span className="doc-refs-panel__select-label">In library</span>
          <select
            value={libFilter}
            onChange={(e) => setLibFilter(e.target.value as LibFilter)}
            aria-label="Filter by whether the paper is in your library"
            disabled={inLibraryCount === 0}
            title={inLibraryCount === 0 ? "None of these are in your library yet" : undefined}
          >
            <option value="any">Any</option>
            <option value="in">Yes</option>
            <option value="out">No</option>
          </select>
        </label>
      </div>

      {loading ? (
        <div className="doc-refs-panel__list">
          {[0, 1, 2, 3, 4].map((i) => (
            <div className="doc-refs-row doc-refs-row--skeleton" key={i}>
              <div className="skeleton-line skeleton-line--90" />
              <div className="skeleton-line skeleton-line--60" />
            </div>
          ))}
        </div>
      ) : entries.length === 0 ? (
        <p className="doc-refs-panel__empty">
          {isRefs
            ? "No references were extracted from this paper."
            : "Nothing in OpenCitations or OpenAlex cites this paper yet."}
        </p>
      ) : filtered.length === 0 ? (
        <p className="doc-refs-panel__empty">Nothing matches those filters.</p>
      ) : (
        <>
          <ul className="doc-refs-panel__list">
            {page.map((e) => {
              const doiKey = e.doi.toLowerCase();
              const isIn = inLibrary(e);
              const justImported = !!doiKey && imported.has(doiKey);
              return (
                <li key={e.key} className="doc-refs-row">
                  <span className="doc-refs-row__title">{e.title}</span>
                  {e.authors && (
                    <span className="doc-refs-row__authors">
                      <AuthorLinks authors={e.authors} doi={e.doi} onAuthorClick={onOpenAuthor} />
                    </span>
                  )}
                  <span className="doc-refs-row__meta">
                    {e.year && <span className="doc-refs-row__fact">{e.year}</span>}
                    {e.year && e.venue && <span className="doc-refs-row__sep" aria-hidden="true">·</span>}
                    {e.venue && <span className="doc-refs-row__fact doc-refs-row__fact--venue" title={e.venue}>{e.venue}</span>}
                    {isIn ? (
                      e.matchedDocId && onOpenDoc ? (
                        <button
                          type="button"
                          className="doc-citation-badge doc-citation-badge--lib"
                          onClick={() => onOpenDoc(e.matchedDocId!)}
                          title="Open this paper in your library"
                        >
                          In library ↗
                        </button>
                      ) : (
                        <span className="doc-citation-badge doc-citation-badge--lib">In library</span>
                      )
                    ) : justImported ? (
                      <span className="doc-citation-badge doc-citation-badge--lib">Queued for import</span>
                    ) : e.doi ? (
                      <UnpaywallImportButton
                        doi={e.doi}
                        title={e.title}
                        authors={e.authors}
                        year={e.year}
                        collection={collection}
                        onImported={(d) => setImported((prev) => new Set(prev).add(d.toLowerCase()))}
                      />
                    ) : null}
                    {e.dblp && (
                      <a className="doc-citation-badge doc-citation-badge--dblp" href={`https://dblp.uni-trier.de/rec/${e.dblp}`} target="_blank" rel="noopener noreferrer">dblp ↗</a>
                    )}
                    {e.doi ? (
                      <a className="doc-citation-badge doc-citation-badge--doi" href={`https://doi.org/${e.doi}`} target="_blank" rel="noopener noreferrer">DOI ↗</a>
                    ) : (
                      <span className="doc-refs-row__nodoi">no DOI</span>
                    )}
                  </span>
                </li>
              );
            })}
          </ul>

          <div className="doc-refs-panel__foot">
            <span className="doc-refs-panel__showing">
              showing {page.length} of {filtered.length}
              {filtered.length !== entries.length && ` (of ${entries.length})`}
            </span>
            {shown < filtered.length && (
              <button type="button" className="doc-refs-panel__more" onClick={() => setShown((n) => n + PAGE)}>
                Load more
              </button>
            )}
          </div>
        </>
      )}
    </div>
    </>
  );
}
