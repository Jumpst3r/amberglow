import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { FormEvent } from "react";
import { authFetch } from "../../lib/authFetch";
import { ReferenceRow, Paginator } from "./discoveryPrimitives";
import { RefRowSkeletonList } from "./Skeletons";
import DiscoverDetailPane from "./DiscoverDetailPane";
import { usePaperEnrichment } from "../../hooks/usePaperEnrichment";
import { useFollowedAuthors } from "../../hooks/useFollowedAuthors";
import { IconX } from "./icons";

interface CrossrefWork {
  doi: string;
  title: string;
  authors: string[];
  year: number;
  venue: string;
  type: string;
  // OpenAlex enrichment, fetched lazily when a paper is opened (see
  // fetchEnrichment) rather than for the whole list. Absent until then, and when
  // OpenAlex has no record for the DOI.
  abstract?: string;
  cited_by_count?: number;
  topics?: string[];
  oa_url?: string;
}

/** The one person a name on a paper turned out to be (an OpenAlex profile). */
interface AuthorIdentity {
  id: string;
  name: string;
  orcid?: string;
  affiliation?: string;
}

interface ApiResponse {
  author: string;
  /** Present when the list is one identified person's works; absent when it
   *  is everyone on Crossref who shares the name. */
  identity?: AuthorIdentity;
  total: number;
  offset: number;
  rows: number;
  items: CrossrefWork[];
}

interface Props {
  author: string;
  /**
   * The paper the name was clicked on. A name is shared by many people — a
   * common one by thousands — and the paper is what says which of them is
   * meant: the list is then that paper's author's works, not the name's.
   * Absent for a name typed into the lookup box, which is all there is to go on.
   */
  paperDoi?: string;
  documents: { doi: string }[];
  /** Look up a different author, keeping the panel in place. `doi` is the
   *  paper the new name was clicked on. */
  onChangeAuthor: (name: string, doi?: string) => void;
  /** Dismiss the panel (return to the library list / previous view). */
  onClose: () => void;
}

/**
 * The author-discovery experience as a self-contained panel. It carries its own
 * data fetching and toolbar state and is presentation-agnostic: the library
 * docks it into the master column beside an open paper, while the standalone
 * route wraps it for deep links. Navigation is delegated to callbacks so it has
 * no opinion on routing.
 */
export default function AuthorDiscoverPanel({ author, paperDoi, documents, onChangeAuthor, onClose }: Props) {
  const [items, setItems] = useState<CrossrefWork[]>([]);
  // Who the name turned out to be, once the first page says. Later pages send
  // the id back, so they are pages of the same person.
  const [identity, setIdentity] = useState<AuthorIdentity | null>(null);
  const identityRef = useRef<AuthorIdentity | null>(null);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(0);
  const [perPage, setPerPage] = useState(20);
  // Start in the loading state so the first paint is the skeleton, never a
  // flash of "no papers" before the fetch kicks off.
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  // Client-side toolbar state. Crossref paginates server-side, so sort/hide
  // act on the current page of results — enough to triage what's loaded.
  // (No "most cited" sort: citation counts are part of the lazily-fetched
  // OpenAlex metadata, so they aren't available across the list.)
  const [sortMode, setSortMode] = useState<"relevance" | "year" | "title">("relevance");
  const [hideInLibrary, setHideInLibrary] = useState(false);
  const [lookupInput, setLookupInput] = useState("");

  // Master-detail: selecting a paper opens a second pane with its OpenAlex
  // metadata (abstract, citations, topics). Wide containers show the pane docked
  // beside the list (a true split); narrow ones fall back to a slide-over.
  const [selectedDoi, setSelectedDoi] = useState<string | null>(null);
  const [wide, setWide] = useState(false);

  // OpenAlex metadata is fetched lazily — only when a paper is opened — and
  // cached per DOI so re-opening it is instant and never re-hits OpenAlex.
  const { enrich, fetchEnrichment, loading: enrichLoading, error: enrichError } = usePaperEnrichment(selectedDoi);

  // The large title block folds to a slim pinned header once the results
  // scroll, matching the paper detail pane it replaces. Hysteresis (48/16)
  // keeps it from flickering at the threshold.
  const rootRef = useRef<HTMLDivElement>(null);
  const [headerCollapsed, setHeaderCollapsed] = useState(false);

  // Imports go through the server's Unpaywall lookup, as on the discovery
  // page. Track DOIs queued this session so the row reflects the import
  // without needing a library refetch.
  const [imported, setImported] = useState<Set<string>>(new Set());
  const handleImported = useCallback((doi: string) => {
    setImported((prev) => {
      const next = new Set(prev);
      next.add(doi.toLowerCase());
      return next;
    });
  }, []);

  const libraryDOIs = useMemo(() => {
    const s = new Set<string>();
    for (const d of documents) {
      if (d.doi) s.add(d.doi.toLowerCase());
    }
    return s;
  }, [documents]);

  const isInLibrary = useCallback(
    (w: CrossrefWork) => !!w.doi && libraryDOIs.has(w.doi.toLowerCase()),
    [libraryDOIs]
  );

  const inLibraryOnPage = useMemo(
    () => items.filter(isInLibrary).length,
    [items, isInLibrary]
  );

  // Apply hide-in-library + sort to the loaded page.
  const visibleItems = useMemo(() => {
    let list = hideInLibrary ? items.filter((w) => !isInLibrary(w)) : [...items];
    if (sortMode === "year") list = [...list].sort((a, b) => (b.year || 0) - (a.year || 0));
    else if (sortMode === "title") list = [...list].sort((a, b) => (a.title || "").localeCompare(b.title || ""));
    return list;
  }, [items, hideInLibrary, sortMode, isInLibrary]);

  // The selected paper drives the detail pane, merged with its lazily-fetched
  // OpenAlex enrichment when available. It clears automatically when
  // paging/searching swaps the list out from under it.
  const selectedWork = useMemo(() => {
    if (!selectedDoi) return undefined;
    const base = items.find((w) => w.doi === selectedDoi);
    if (!base) return undefined;
    const e = enrich[selectedDoi.toLowerCase()]?.data;
    return e ? { ...base, ...e } : base;
  }, [items, selectedDoi, enrich]);

  const submitLookup = useCallback(
    (e: FormEvent) => {
      e.preventDefault();
      const next = lookupInput.trim();
      if (next && next !== author) onChangeAuthor(next);
    },
    [lookupInput, author, onChangeAuthor]
  );

  const load = useCallback(async (nextPage: number) => {
    if (!author) return;
    setLoading(true);
    setError(null);
    // A new page swaps the whole result set, so any open detail no longer maps
    // to a visible row — close it.
    setSelectedDoi(null);
    // A fresh page starts with the header expanded so the new author/title is
    // never hidden behind a stale collapsed state.
    setHeaderCollapsed(false);
    try {
      let url = `/api/user/papers-by-author?author=${encodeURIComponent(author)}&offset=${nextPage * perPage}`;
      if (identityRef.current) url += `&author_id=${encodeURIComponent(identityRef.current.id)}`;
      else if (paperDoi) url += `&doi=${encodeURIComponent(paperDoi)}`;
      const r = await authFetch(url, { credentials: "include" });
      if (r.status === 429) throw new Error("You're querying too fast. Try again in a few seconds.");
      if (!r.ok) throw new Error(`Lookup failed (${r.status})`);
      const data = (await r.json()) as ApiResponse;
      // The first page names the person; a later page only echoes the id.
      if (!identityRef.current && data.identity) {
        identityRef.current = data.identity;
        setIdentity(data.identity);
      }
      setTotal(data.total);
      setPerPage(data.rows || perPage);
      setItems(data.items);
      setPage(nextPage);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Lookup failed");
    } finally {
      setLoading(false);
    }
  }, [author, paperDoi, perPage]);

  useEffect(() => {
    setItems([]);
    setTotal(0);
    setPage(0);
    setLookupInput("");
    identityRef.current = null;
    setIdentity(null);
    load(0);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [author, paperDoi]);

  // Collapse the header once the panel's scroll container moves. The panel
  // scrolls as one block, so the scroller is an ancestor (the docked column's
  // scroll wrapper, or the window on the standalone route) rather than an
  // element we own — walk up to find it, then drive the collapse off scrollTop.
  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    let scroller: HTMLElement | null = el.parentElement;
    while (scroller) {
      const oy = getComputedStyle(scroller).overflowY;
      if (oy === "auto" || oy === "scroll") break;
      scroller = scroller.parentElement;
    }
    const target: HTMLElement | Window = scroller ?? window;
    const getTop = () => (scroller ? scroller.scrollTop : window.scrollY);
    const onScroll = () => {
      const top = getTop();
      setHeaderCollapsed((c) => (c ? (top < 16 ? false : c) : (top > 48 ? true : c)));
    };
    target.addEventListener("scroll", onScroll, { passive: true });
    return () => target.removeEventListener("scroll", onScroll);
  }, [author]);

  // Decide between a docked side-by-side detail (wide containers like the
  // standalone discovery page) and a slide-over drawer (the narrow library
  // dock). Mirrors the library's own split threshold; measures the panel, not
  // the viewport, so the cramped docked column correctly stays a drawer.
  useEffect(() => {
    const el = rootRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([entry]) => setWide(entry.contentRect.width >= 760));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // Escape closes the panel, matching the paper detail pane it replaces. Ignore
  // it while typing in the lookup field so Esc there just clears focus intent.
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      const t = e.target;
      if (t instanceof HTMLInputElement || t instanceof HTMLTextAreaElement) return;
      if (selectedDoi) return; // the open detail pane handles Escape first
      onClose();
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [onClose, selectedDoi]);

  return (
    <>
    <div className={`author-discover-page${headerCollapsed ? " author-discover-page--head-collapsed" : ""}${selectedWork && wide ? " author-discover-page--split" : ""}`} ref={rootRef}>
      <div className="discover-split">
      <div className="discover-split__main">
      <nav className="author-discover-crumbs" aria-label="Breadcrumb">
        <button type="button" className="author-discover-crumb author-discover-crumb--link" onClick={onClose}>Library</button>
        <span className="author-discover-crumb__sep" aria-hidden="true">›</span>
        <span className="author-discover-crumb">Authors</span>
        <span className="author-discover-crumb__sep" aria-hidden="true">›</span>
        <span className="author-discover-crumb author-discover-crumb--current">{author}</span>
      </nav>
      <div className="author-discover-header">
        <div className="author-discover-title-block">
          <h1 className="author-discover-title">{author}</h1>
          {!loading && total > 0 && identity && (
            <div className="author-discover-meta" aria-live="polite">
              {total.toLocaleString()} paper{total === 1 ? "" : "s"} by this author
              {identity.affiliation && ` · ${identity.affiliation}`}
              {identity.orcid && (
                <> · <a className="author-discover-meta__link" href={`https://orcid.org/${identity.orcid}`} target="_blank" rel="noopener noreferrer">ORCID</a></>
              )}
              {inLibraryOnPage > 0 && ` · ${inLibraryOnPage} already in your library`}
            </div>
          )}
          {!loading && identity && (
            <FollowButton identity={identity} />
          )}
          {!loading && total > 0 && !identity && (
            <div className="author-discover-meta" aria-live="polite">
              {total.toLocaleString()} Crossref result{total === 1 ? "" : "s"} for this name
              {inLibraryOnPage > 0 && ` · ${inLibraryOnPage} already in your library`}
            </div>
          )}
          {/* A name search cannot tell people apart; say so, and say why it
              came to that when a paper was there to go on. */}
          {!loading && total > 0 && !identity && (
            <div className="author-discover-meta author-discover-meta--note">
              {paperDoi
                ? "Couldn't identify this paper's author; showing everyone with this name."
                : "Showing everyone with this name. Open an author from a paper to narrow it."}
            </div>
          )}
        </div>
        <button
          type="button"
          className="doc-pane-close-btn icon-btn author-discover-close"
          onClick={onClose}
          title="Close (Esc)"
          aria-label="Close author papers"
        >
          <IconX />
        </button>
      </div>

      {!loading && items.length > 0 && (
        <div className="lib-filterbar lib-filterbar--top author-discover-toolbar">
          <form className="lib-searchbar__input-wrap lib-searchbar__input-wrap--signature" onSubmit={submitLookup}>
            <span className="lib-searchbar__icon">
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="8" /><line x1="21" y1="21" x2="16.65" y2="16.65" /></svg>
            </span>
            <input
              className="lib-searchbar__input"
              type="search"
              placeholder="Look up another author…"
              value={lookupInput}
              onChange={(e) => setLookupInput(e.target.value)}
              aria-label="Look up papers by a different author"
            />
          </form>

          <div className="lib-actions">
            <label className="author-discover-sort">
              <span className="author-discover-sort__label">Sort</span>
              <select
                value={sortMode}
                onChange={(e) => setSortMode(e.target.value as "relevance" | "year" | "title")}
                aria-label="Sort papers"
              >
                <option value="relevance">{identity ? "Most cited" : "Relevance"}</option>
                <option value="year">Newest first</option>
                <option value="title">Title A–Z</option>
              </select>
            </label>

            <button
              type="button"
              role="switch"
              aria-checked={hideInLibrary}
              className={`lib-select-toggle${hideInLibrary ? " lib-select-toggle--on" : ""}`}
              onClick={() => setHideInLibrary((v) => !v)}
              disabled={inLibraryOnPage === 0}
              title={inLibraryOnPage === 0 ? "None of these are in your library yet" : "Hide papers already in your library"}
            >
              {hideInLibrary ? "Showing new only" : "Hide in library"}
            </button>
          </div>
        </div>
      )}

      {error && (
        <div className="author-discover-error" role="alert">
          <span>{error}</span>
          <button
            type="button"
            className="author-discover-error-retry"
            onClick={() => load(page)}
          >
            Try again
          </button>
        </div>
      )}

      {loading ? (
        <RefRowSkeletonList count={6} />
      ) : items.length === 0 && !error ? (
        <div className="discover-empty">
          <p>No papers found for "{author}".</p>
          <p className="discover-empty-hint">
            {identity
              ? "No other works with a DOI are recorded for this author."
              : "Crossref has no works with this exact name as an author. Try a different spelling or check the author's profile."}
          </p>
        </div>
      ) : hideInLibrary && visibleItems.length === 0 ? (
        <div className="discover-empty">
          <p>Every paper on this page is already in your library.</p>
          <p className="discover-empty-hint">Turn off “Showing new only” to see them, or page through for more.</p>
        </div>
      ) : (
        <>
          <div className="discover-ref-list">
            {visibleItems.map((w, i) => {
              const doiKey = w.doi ? w.doi.toLowerCase() : "";
              const inLibrary = !!doiKey && libraryDOIs.has(doiKey);
              const justImported = !!doiKey && imported.has(doiKey);
              const authorsStr = w.authors ? w.authors.join(", ") : "";
              return (
                <ReferenceRow
                  key={`${w.doi || i}-${i}`}
                  title={w.title}
                  authors={authorsStr}
                  doi={w.doi || undefined}
                  citedByCount={identity ? w.cited_by_count : undefined}
                  citedByTitle={w.cited_by_count != null ? `Cited ${w.cited_by_count.toLocaleString()} time${w.cited_by_count === 1 ? "" : "s"}` : undefined}
                  year={w.year ? String(w.year) : undefined}
                  venue={w.venue || undefined}
                  imported={justImported}
                  inLibrary={inLibrary}
                  onAuthorClick={onChangeAuthor}
                  onSelect={w.doi ? () => setSelectedDoi(w.doi) : undefined}
                  selected={!!w.doi && selectedDoi === w.doi}
                />
              );
            })}
          </div>
          <Paginator page={page} total={total} perPage={perPage} onPage={load} />
        </>
      )}
      </div>{/* .discover-split__main */}

      {selectedWork && wide && (
        <div className="discover-split__detail">
          <DiscoverDetailPane
            work={selectedWork}
            inLibrary={!!selectedWork.doi && libraryDOIs.has(selectedWork.doi.toLowerCase())}
            imported={!!selectedWork.doi && imported.has(selectedWork.doi.toLowerCase())}
            onImported={handleImported}
            onChangeAuthor={onChangeAuthor}
            onClose={() => setSelectedDoi(null)}
            enrichLoading={enrichLoading}
            enrichError={enrichError}
            onRetryEnrich={() => selectedDoi && fetchEnrichment(selectedDoi)}
            docked
          />
        </div>
      )}
      </div>{/* .discover-split */}

      {selectedWork && !wide && (
        <DiscoverDetailPane
          work={selectedWork}
          inLibrary={!!selectedWork.doi && libraryDOIs.has(selectedWork.doi.toLowerCase())}
          imported={!!selectedWork.doi && imported.has(selectedWork.doi.toLowerCase())}
          onImported={handleImported}
          onChangeAuthor={onChangeAuthor}
          onClose={() => setSelectedDoi(null)}
          enrichLoading={enrichLoading}
          enrichError={enrichError}
          onRetryEnrich={() => selectedDoi && fetchEnrichment(selectedDoi)}
          docked={false}
        />
      )}
    </div>
    </>
  );
}

/**
 * Follow an identified author: their new papers then reach the discovery feed
 * of each collection holding their work, and the inbox when they appear. Only
 * offered for an OpenAlex profile, since a bare name can be several people.
 */
function FollowButton({ identity }: { identity: AuthorIdentity }) {
  const { authors, loading, follow, unfollow } = useFollowedAuthors();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const following = authors.some((a) => a.author_id === identity.id);

  const toggle = async () => {
    setBusy(true);
    setError(null);
    try {
      if (following) await unfollow(identity.id);
      else await follow({ author_id: identity.id, name: identity.name, affiliation: identity.affiliation });
    } catch (e) {
      setError(e instanceof Error ? e.message : following ? "Couldn't unfollow. Try again." : "Couldn't follow. Try again.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="author-follow">
      <button
        type="button"
        role="switch"
        aria-checked={following}
        className={`lib-facet__trigger author-follow__btn${following ? " lib-facet__trigger--active" : ""}`}
        disabled={loading || busy}
        onClick={() => void toggle()}
        title={following
          ? "Stop following: their new papers will no longer reach your discovery feeds"
          : "Follow: their new papers reach the discovery feed of each collection holding their work"}
      >
        <span className="lib-facet__label">{following ? "Following" : "Follow"}</span>
      </button>
      {error && <span className="author-follow__error" role="alert">{error}</span>}
    </div>
  );
}
