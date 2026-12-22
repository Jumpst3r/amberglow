import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { ReferenceRow, Paginator } from "./discoveryPrimitives";
import { RefRowSkeletonList } from "./Skeletons";
import DiscoverDetailPane from "./DiscoverDetailPane";
import { usePaperEnrichment } from "../../hooks/usePaperEnrichment";
import { useFollowedAuthors } from "../../hooks/useFollowedAuthors";
import { IconCheck, IconPlus, IconX } from "./icons";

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
   * Absent for a deep link that names no paper, where the name is all there
   * is to go on.
   */
  paperDoi?: string;
  documents: { doi: string }[];
  /** Look up a different author, keeping the panel in place. `doi` is the
   *  paper the new name was clicked on. */
  onChangeAuthor: (name: string, doi?: string) => void;
  /** Dismiss the panel (return to the library list / previous view). */
  onClose: () => void;
  /** Rendered as a page of its own (the `/library/author/:name` route) rather
   *  than in the library's detail column: it then sits on the page's canvas
   *  instead of the pane's surface. */
  standalone?: boolean;
}

type SortMode = "relevance" | "year" | "title";

/**
 * Author discovery as a self-contained panel, with its own data fetching and
 * toolbar state. The library docks it into the master column beside an open
 * paper, and the standalone route wraps it for deep links. Navigation is
 * delegated to callbacks so it has no opinion on routing.
 */
export default function AuthorDiscoverPanel({ author, paperDoi, documents, onChangeAuthor, onClose, standalone = false }: Props) {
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
  const [sortMode, setSortMode] = useState<SortMode>("relevance");
  const [hideInLibrary, setHideInLibrary] = useState(false);
  // A follow or unfollow the server refused, said under the name.
  const [followError, setFollowError] = useState<string | null>(null);

  // Master-detail: selecting a paper opens a second pane with its OpenAlex
  // metadata (abstract, citations, topics). Wide containers show the pane docked
  // beside the list (a true split); narrow ones fall back to a slide-over.
  const [selectedDoi, setSelectedDoi] = useState<string | null>(null);
  const [wide, setWide] = useState(false);

  // OpenAlex metadata is fetched only when a paper is opened, and cached per
  // DOI so reopening it is instant and doesn't ask OpenAlex again.
  const { enrich, fetchEnrichment, loading: enrichLoading, error: enrichError } = usePaperEnrichment(selectedDoi);

  // Once the results scroll, the name moves up into the pinned top strip so
  // the reader still knows whose papers these are. Hysteresis (48/16) keeps
  // it from flickering at the threshold.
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
      if (!r.ok) throw new Error("");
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
      // A dropped connection throws the browser's own words ("Failed to fetch").
      const said = e instanceof Error && !(e instanceof TypeError) ? e.message : "";
      setError(said || "Couldn't look up this author's papers.");
    } finally {
      setLoading(false);
    }
  }, [author, paperDoi, perPage]);

  useEffect(() => {
    setItems([]);
    setTotal(0);
    setPage(0);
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
  // it while a text field has focus, where Esc belongs to the field.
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

  const Heading = standalone ? "h1" : "h2";

  // What the list is: one person's papers, or every Crossref author who shares
  // the name. Said once the first page lands.
  const facts: string[] = [];
  if (!loading && total > 0) {
    facts.push(identity
      ? `${total.toLocaleString()} paper${total === 1 ? "" : "s"}`
      : `${total.toLocaleString()} Crossref result${total === 1 ? "" : "s"} for this name`);
  }
  if (!loading && inLibraryOnPage > 0) facts.push(`${inLibraryOnPage} already in your library`);

  const renderDetail = (work: CrossrefWork, docked: boolean) => (
    <DiscoverDetailPane
      work={work}
      inLibrary={!!work.doi && libraryDOIs.has(work.doi.toLowerCase())}
      imported={!!work.doi && imported.has(work.doi.toLowerCase())}
      onImported={handleImported}
      onChangeAuthor={onChangeAuthor}
      onClose={() => setSelectedDoi(null)}
      enrichLoading={enrichLoading}
      enrichError={enrichError}
      onRetryEnrich={() => selectedDoi && fetchEnrichment(selectedDoi)}
      docked={docked}
    />
  );

  return (
    <div
      className={`author-view${standalone ? " author-view--page" : ""}${headerCollapsed ? " author-view--scrolled" : ""}${selectedWork && wide ? " author-view--split" : ""}`}
      ref={rootRef}
    >
      <div className="discover-split">
      <div className="discover-split__main">
      {/* The paper pane's top strip: what the pane is on the left (the name,
          once the head has scrolled away), its verbs and close on the right. */}
      <div className="doc-pane-navbar author-view__bar">
        <div className="doc-pane-navbar__nav author-view__bar-lead">
          <span className={`author-view__bar-title${headerCollapsed ? " author-view__bar-title--name" : ""}`}>
            {headerCollapsed ? author : "Author"}
          </span>
        </div>
        <div className="doc-pane-navbar__actions">
          {!loading && identity && (
            <div className="doc-pane-toolbar author-view__verbs">
              <FollowButton identity={identity} onError={setFollowError} />
            </div>
          )}
          <button
            type="button"
            className="doc-pane-close-btn icon-btn"
            onClick={onClose}
            title="Close (Esc)"
            aria-label="Close author papers"
          >
            <IconX />
          </button>
        </div>
      </div>

      {/* Who: name, affiliation, then a facts line set like the paper pane's
          (counts on the left, the profiles it links to on the right). */}
      <header className="author-view__head">
        <Heading className="discover-detail-title author-view__name">{author}</Heading>
        {identity?.affiliation && (
          <p className="author-view__affiliation">{identity.affiliation}</p>
        )}
        {(facts.length > 0 || identity) && (
          <div className="doc-pane-facts author-view__facts" aria-live="polite">
            {facts.map((f, i) => (
              <span className="doc-pane-facts__item" key={f}>
                {i > 0 && <span className="doc-pane-facts__sep" aria-hidden="true">·</span>}
                {f}
              </span>
            ))}
            {identity && (
              <div className="doc-pane-meta-links doc-pane-facts__links">
                {identity.orcid && (
                  <a className="doc-pane-meta-badge doc-pane-meta-badge--link" href={`https://orcid.org/${identity.orcid}`} target="_blank" rel="noopener noreferrer" title={identity.orcid}>ORCID</a>
                )}
                <a className="doc-pane-meta-badge doc-pane-meta-badge--link" href={`https://openalex.org/${encodeURIComponent(identity.id)}`} target="_blank" rel="noopener noreferrer" title="This author's OpenAlex profile">OpenAlex</a>
              </div>
            )}
          </div>
        )}
        {/* A name search cannot tell people apart; say so, and say why it
            came to that when a paper was there to go on. */}
        {!loading && total > 0 && !identity && (
          <p className="author-view__note">
            {paperDoi
              ? "Couldn't identify this paper's author, so this lists everyone with this name."
              : "This lists everyone with this name. Open an author from a paper to narrow it to one person."}
          </p>
        )}
        {followError && <p className="author-view__error" role="alert">{followError}</p>}
      </header>

      <section className="author-view__body" aria-label={`Papers by ${author}`}>
        {!loading && items.length > 0 && (
          <div className="author-view__toolbar">
            <h3 className="discover-detail-label author-view__label">Papers</h3>
            <div className="author-view__controls">
              <label className="doc-refs-panel__select">
                <span className="doc-refs-panel__select-label">Sort</span>
                <select
                  value={sortMode}
                  onChange={(e) => setSortMode(e.target.value as SortMode)}
                  aria-label="Sort papers"
                >
                  <option value="relevance">{identity ? "Most cited" : "Relevance"}</option>
                  <option value="year">Newest first</option>
                  <option value="title">Title A–Z</option>
                </select>
              </label>
              <label className="doc-refs-panel__select">
                <span className="doc-refs-panel__select-label">In library</span>
                <select
                  value={hideInLibrary ? "hide" : "show"}
                  onChange={(e) => setHideInLibrary(e.target.value === "hide")}
                  aria-label="Show or hide papers already in your library"
                  disabled={inLibraryOnPage === 0}
                  title={inLibraryOnPage === 0 ? "None of these are in your library yet" : undefined}
                >
                  <option value="show">Shown</option>
                  <option value="hide">Hidden</option>
                </select>
              </label>
            </div>
          </div>
        )}

        {error && (
          <div className="author-view__failed" role="alert">
            <span>{error}</span>
            <button type="button" className="author-view__retry" onClick={() => load(page)}>
              Try again
            </button>
          </div>
        )}

        {loading ? (
          <RefRowSkeletonList count={6} />
        ) : items.length === 0 && !error ? (
          <div className="discover-empty author-view__empty">
            <p>No papers found for “{author}”.</p>
            <p className="discover-empty-hint">
              {identity
                ? "No other works with a DOI are recorded for this author."
                : "Crossref has no works with this exact name as an author. Try a different spelling or check the author's profile."}
            </p>
          </div>
        ) : hideInLibrary && visibleItems.length === 0 ? (
          <div className="discover-empty author-view__empty">
            <p>Every paper on this page is already in your library.</p>
            <p className="discover-empty-hint">Set “In library” to Shown to see them, or page through for more.</p>
          </div>
        ) : (
          <>
            <div className="discover-ref-list">
              {visibleItems.map((w, i) => {
                const doiKey = w.doi ? w.doi.toLowerCase() : "";
                return (
                  <ReferenceRow
                    key={`${w.doi || i}-${i}`}
                    title={w.title}
                    authors={w.authors ? w.authors.join(", ") : ""}
                    doi={w.doi || undefined}
                    citedByCount={identity ? w.cited_by_count : undefined}
                    citedByTitle={w.cited_by_count != null ? `Cited ${w.cited_by_count.toLocaleString()} time${w.cited_by_count === 1 ? "" : "s"}` : undefined}
                    year={w.year ? String(w.year) : undefined}
                    venue={w.venue || undefined}
                    imported={!!doiKey && imported.has(doiKey)}
                    inLibrary={!!doiKey && libraryDOIs.has(doiKey)}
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
      </section>
      </div>{/* .discover-split__main */}

      {selectedWork && wide && (
        <div className="discover-split__detail">{renderDetail(selectedWork, true)}</div>
      )}
      </div>{/* .discover-split */}

      {selectedWork && !wide && renderDetail(selectedWork, false)}
    </div>
  );
}

/**
 * Follow an identified author: their new papers then reach the discovery feed
 * of each collection holding their work, and the inbox when they appear. Only
 * offered for an OpenAlex profile, since a bare name can be several people.
 */
function FollowButton({ identity, onError }: { identity: AuthorIdentity; onError: (message: string | null) => void }) {
  const { authors, loading, follow, unfollow } = useFollowedAuthors();
  const [busy, setBusy] = useState(false);
  const following = authors.some((a) => a.author_id === identity.id);

  const toggle = async () => {
    setBusy(true);
    onError(null);
    try {
      if (following) await unfollow(identity.id);
      else await follow({ author_id: identity.id, name: identity.name, affiliation: identity.affiliation });
    } catch (e) {
      onError(e instanceof Error ? e.message : following ? "Couldn't unfollow. Try again." : "Couldn't follow. Try again.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <button
      type="button"
      role="switch"
      aria-checked={following}
      className={`doc-pane-toolbar-btn author-view__follow${following ? " doc-pane-toolbar-btn--active" : ""}`}
      disabled={loading || busy}
      onClick={() => void toggle()}
      title={following
        ? "Stop following: their new papers will no longer reach your Discover feeds"
        : "Follow: their new papers reach the Discover feed of each collection holding their work"}
    >
      {following ? <IconCheck /> : <IconPlus />}
      <span className="doc-pane-toolbar-btn__label">{following ? "Following" : "Follow"}</span>
    </button>
  );
}
