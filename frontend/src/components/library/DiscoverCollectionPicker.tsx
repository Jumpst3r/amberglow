import { useDiscoverPointer } from "../../lib/discoverPointer";
import { RESTORE_LIBRARY_VIEW, peekLibraryReturn, subscribeLibraryReturn } from "../../lib/libraryReturn";
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { usePaperEnrichment } from "../../hooks/usePaperEnrichment";
import { fetchCommonPapers, usePaperGraph } from "../../hooks/usePaperGraph";
import { pendingConversationState } from "../../lib/askNavigation";
import { MAP_PARAMS, decodeMapState, encodeMapState, type MapState } from "../../lib/mapFilters";
import { authFetch } from "../../lib/authFetch";
import { splitAuthors } from "../../lib/authors";
import { buildAdjacency, type GraphNode } from "../../lib/paperGraph";
import CitationMapPanel from "./CitationMapPanel";
import type { DiscoverWork } from "./DiscoverDetailPane";
import { UndoVerdict } from "./DiscoverFeed";
import { DiscoverMark, UnpaywallImportButton } from "./discoveryPrimitives";
import {
  collectionLabel,
  isExplorable,
  sortCollections,
  type DiscoveryCollection,
} from "../../lib/discovery";

/**
 * Outside citers each library paper brings onto the map. The map has the
 * whole page to itself on a desktop, so it asks for twice the server's
 * default of 12 (the server allows up to 60).
 */
const MAP_CITER_CAP = 24;
/** The most papers a question may be asked of at once from a selection. */
const MAX_ASK_PAPERS = 12;

interface Props {
  collections: DiscoveryCollection[];
  /** Every collection name, so accents match the library's. */
  collectionNames: string[];
  loading: boolean;
  error: string | null;
  /** The citation backfill is still filling in what cites the library. */
  backfilling: boolean;
  /** Bumped when the backfill turned up citation data the map should redraw for. */
  refreshKey: number;
  onOpen: (name: string) => void;
  /** A library paper to select on the map when it opens, by document id. */
  focusPaperId?: string | null;
}

/**
 * The first step of discovery: choose a collection.
 *
 * Collections are thematic — a reading list on one subject — so "what cites my
 * work?" is a different question for each of them, with a different answer.
 * Asking it once across a whole library ranked robotics papers against
 * ethnography ones, explained a paper against papers from a field it had never
 * heard of, and then offered chips to unmix what should never have been mixed.
 * Choosing first makes the scope explicit and the answer coherent.
 *
 * The screen is a ledger, not a grid of cards. The reader is comparing one
 * number across collections — how much new work is waiting — and a column of
 * right-aligned figures is read at a glance, while the same figures scattered
 * across eight bordered tiles have to be hunted for one at a time.
 *
 * A parent includes the papers in its descendants, matching the library's
 * subtree scope. Parent and child still get separate lines and separate feeds,
 * so the parent is a useful overview while a child remains a focused question.
 *
 * Every collection gets a line, including the ones that would come back empty.
 * A collection that simply vanished used to read as "discovery has never heard
 * of these papers"; a line that says "citation data arrives a few minutes after
 * upload" or "everything citing these is already yours" is the honest version,
 * and it tells the reader whether waiting would help.
 *
 * The ledger keeps the left of the screen and the citation map takes the right.
 * They are the same information asked two ways: the ledger is per collection
 * and countable, the map is library-wide and relational, and neither can be
 * turned into the other. Pointing at a row greys every paper that is not in
 * that collection, which is what makes the pair one screen rather than two
 * things side by side — it is how the reader finds out that the collection
 * with the biggest number is three papers in a corner, or that two of their
 * reading lists are really one.
 *
 * None of that survives a phone, where the pairing is built on pointing at
 * one half and reading the other. A phone does not show this screen at all:
 * its Discover tab opens on papers (DiscoverDigest), and the collections with
 * their counts are a sheet (DiscoverSourcesSheet).
 */
export default function DiscoverCollectionPicker({
  collections, collectionNames, loading, error, backfilling, refreshKey, onOpen,
  focusPaperId = null,
}: Props) {
  const sorted = sortCollections(collections);
  const graph = usePaperGraph(refreshKey, true, MAP_CITER_CAP);
  return (
    <DiscoverHome
      sorted={sorted}
      collectionNames={collectionNames}
      loading={loading}
      error={error}
      backfilling={backfilling}
      onOpen={onOpen}
      map={graph}
      focusPaperId={focusPaperId}
    />
  );
}

// ── The picker on a desktop ────────────────────────────────────────

/**
 * Discovery's front page, on anything with a pointer.
 *
 * Two panes under one bar, the way the library is a list and a detail under
 * one bar. On the left, the collections, one line each, the name where the
 * library's tree puts it (the counts live in the sidebar). On the right, the
 * citation map, which is the half of this page that cannot be a list.
 *
 * Pointing at a row lights that collection on the map. Selecting a paper on
 * the map says what it is connected to and offers what can be done with it:
 * one of the reader's own opens the feed of the collection it is filed in, and
 * an outside paper — which is, after all, exactly what the feeds recommend —
 * can be read about, sent to the library or dismissed without leaving the
 * map. The two panes are the same information asked two ways, so each is a
 * way into the other.
 */
function DiscoverHome({
  sorted, collectionNames, loading, error, backfilling, onOpen, map, focusPaperId = null,
}: {
  sorted: DiscoveryCollection[];
  collectionNames: string[];
  loading: boolean;
  error: string | null;
  backfilling: boolean;
  onOpen: (name: string) => void;
  /** A library paper to select when the map opens, by document id. */
  focusPaperId?: string | null;
  map: ReturnType<typeof usePaperGraph>;
}) {
  const navigate = useNavigate();
  const [params, setParams] = useSearchParams();
  const returnView = useSyncExternalStore(subscribeLibraryReturn, peekLibraryReturn);
  // The bars are read against the busiest collection, so the longest one is
  // always full and the rest are a share of it.
  // The collection pointed at in the sidebar's Discovery panel, lit on the map.
  const highlight = useDiscoverPointer();
  const explorable = useMemo(() => new Set(sorted.filter(isExplorable).map((c) => c.name)), [sorted]);


  // ── What the reader is doing on the map ────────────────────────────
  // A paper sent here from the library starts out selected: ringed, labelled,
  // its links drawn and its card open. A later link to another paper moves it.
  const [selectedId, setSelectedId] = useState<string | null>(focusPaperId);
  useEffect(() => { if (focusPaperId) setSelectedId(focusPaperId); }, [focusPaperId]);

  // ── The map as a link ──────────────────────────────────────────────
  // What the reader set — the selected paper, the arrangement, the filters, a
  // selection of several — is kept in the address, so the page can be
  // bookmarked, sent to someone, or come back to after a reload as it was
  // left. The entries replace one another: stepping back through every
  // position of a slider is not what the back button is for.
  const [initialMapState] = useState(() => decodeMapState(params));
  const selectPaper = useCallback((id: string | null) => {
    setSelectedId(id);
    setParams((prev) => {
      const next = new URLSearchParams(prev);
      if (id) next.set("paper", id); else next.delete("paper");
      return next;
    }, { replace: true });
  }, [setParams]);
  const rememberMapState = useCallback((state: MapState) => {
    setParams((prev) => {
      const next = new URLSearchParams(prev);
      for (const key of MAP_PARAMS) next.delete(key);
      for (const [key, value] of encodeMapState(state)) next.append(key, value);
      return next;
    }, { replace: true });
  }, [setParams]);
  /** Outside papers dismissed here, which leave the map at once. */
  const [dismissed, setDismissed] = useState<Set<string>>(new Set());
  /** Outside papers sent to the library from here, by lower-cased DOI. */
  const [imported, setImported] = useState<Set<string>>(new Set());
  /** The last dismissal — one paper or a selection of them — while it can still be taken back. */
  const [lastHidden, setLastHidden] = useState<{ node: GraphNode; collections: string[] }[] | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  /** The outside paper whose full details are open, by node id. */
  const [detailId, setDetailId] = useState<string | null>(null);

  const adjacency = useMemo(() => buildAdjacency(map.view), [map.view]);
  const nodeById = useMemo(() => new Map(map.view.nodes.map((n) => [n.id, n])), [map.view]);

  /**
   * The reader's papers an outside paper is tied to, either way round, and the
   * collections they are filed in — most-connected first. The first is where
   * an import from the map is filed: the paper was found *because* of those
   * papers, so that is the shelf it belongs on.
   */
  const tiesOf = useCallback((node: GraphNode) => {
    const nb = adjacency.get(node.id);
    const papers = [...(nb?.cites ?? []), ...(nb?.citedBy ?? [])]
      .map((id) => nodeById.get(id))
      .filter((n): n is GraphNode => !!n && n.in_library);
    const tally = new Map<string, number>();
    for (const p of papers) tally.set(p.collection, (tally.get(p.collection) ?? 0) + 1);
    const collections = [...tally.entries()].sort((a, b) => b[1] - a[1]).map(([name]) => name);
    return { papers, collections };
  }, [adjacency, nodeById]);

  const sendFeedback = useCallback(async (node: GraphNode, collections: string[], state: "hidden" | "saved") => {
    const results = await Promise.all(collections.map((collection) =>
      authFetch("/api/user/discovery-feedback", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ collection, doi: node.doi, state, title: node.title }),
      })
    ));
    if (results.some((r) => !r.ok)) throw new Error("Feedback failed");
  }, []);

  /**
   * Dismiss outside papers: off the map now, and off the feed of every
   * collection each was citing — the same answer the feed's own "not relevant"
   * records, so the two surfaces cannot disagree about it. One paper from its
   * card, or a whole selection at once.
   */
  const hideMany = useCallback(async (nodes: GraphNode[]) => {
    const items = nodes.map((node) => ({ node, collections: tiesOf(node).collections }));
    if (items.length === 0) return;
    const ids = new Set(items.map((it) => it.node.id));
    setActionError(null);
    setDismissed((prev) => new Set([...prev, ...ids]));
    setSelectedId((id) => (id && ids.has(id) ? null : id));
    setDetailId((id) => (id && ids.has(id) ? null : id));
    setLastHidden(items);
    const results = await Promise.allSettled(items.map((it) => sendFeedback(it.node, it.collections, "hidden")));
    const failed = items.filter((_, i) => results[i].status === "rejected");
    if (failed.length === 0) return;
    // The ones that did not take come back; the rest stay answered.
    setDismissed((prev) => { const next = new Set(prev); failed.forEach((it) => next.delete(it.node.id)); return next; });
    setLastHidden(failed.length === items.length ? null : items.filter((it) => !failed.includes(it)));
    setActionError(failed.length === 1 && items.length === 1 ? "Couldn't hide that paper." : `Couldn't hide ${failed.length} of those papers.`);
  }, [tiesOf, sendFeedback]);
  const hide = useCallback((node: GraphNode) => hideMany([node]), [hideMany]);

  const undoHide = useCallback(async () => {
    if (!lastHidden) return;
    const items = lastHidden;
    setLastHidden(null);
    setDismissed((prev) => { const next = new Set(prev); items.forEach((it) => next.delete(it.node.id)); return next; });
    if (items.length === 1) setSelectedId(items[0].node.id);
    const results = await Promise.all(items.flatMap((it) => it.collections.map((collection) =>
      authFetch(
        `/api/user/discovery-feedback?collection=${encodeURIComponent(collection)}&doi=${encodeURIComponent(it.node.doi ?? "")}`,
        { method: "DELETE", credentials: "include" }
      ).then((r) => r.ok, () => false)
    )));
    if (results.some((ok) => !ok)) setActionError("Couldn't undo that.");
  }, [lastHidden]);
  const dismissUndo = useCallback(() => setLastHidden(null), []);

  /** A paper sent to the library has had its answer too: stop recommending it. */
  const noteImported = useCallback((doi: string) => {
    const key = doi.toLowerCase();
    setImported((prev) => new Set(prev).add(key));
    const node = nodeById.get(`doi:${key}`);
    if (node && node.kind === "citer") void sendFeedback(node, tiesOf(node).collections, "saved").catch(() => {});
  }, [nodeById, tiesOf, sendFeedback]);

  const detailNode = detailId ? nodeById.get(detailId) ?? null : null;
  const detailDoi = detailNode?.doi ?? null;
  const { enrich, fetchEnrichment, loading: enrichLoading, error: enrichError } = usePaperEnrichment(detailDoi);
  const detailWork: DiscoverWork | null = useMemo(() => {
    if (!detailNode?.doi) return null;
    const base: DiscoverWork = {
      doi: detailNode.doi,
      title: detailNode.title,
      authors: splitAuthors(detailNode.authors ?? ""),
      year: parseInt(detailNode.year ?? "", 10) || 0,
      venue: "",
      type: "",
    };
    const e = enrich[detailNode.doi.toLowerCase()]?.data;
    return e ? { ...base, ...e, title: base.title.trim() || e.title || base.title } : base;
  }, [detailNode, enrich]);

  /** What the selected paper's card offers. */
  const renderActions = useCallback((node: GraphNode) => {
    if (node.in_library) {
      return (
        <>
          {explorable.has(node.collection) && (
            <button type="button" className="dsc-mapcard__btn dsc-mapcard__btn--primary" onClick={() => onOpen(node.collection)}>
              Open this collection's feed
            </button>
          )}
          <Link className="dsc-mapcard__btn" to={`/library/doc/${encodeURIComponent(node.id)}`}>
            Open in library
          </Link>
        </>
      );
    }
    if (!node.doi) return null;
    const { collections } = tiesOf(node);
    return (
      <>
        <UnpaywallImportButton
          doi={node.doi}
          title={node.title}
          authors={node.authors}
          year={node.year}
          collection={collections[0] ?? ""}
          onImported={noteImported}
        />
        <button
          type="button"
          className="dsc-mapcard__btn"
          aria-expanded={detailId === node.id}
          onClick={() => setDetailId((id) => (id === node.id ? null : node.id))}
        >
          {detailId === node.id ? "Hide details" : "Abstract & details"}
        </button>
        {node.kind === "citer" && !imported.has(node.doi.toLowerCase()) && (
          <button type="button" className="dsc-mapcard__btn" onClick={() => void hide(node)}>
            Not relevant
          </button>
        )}
        {imported.has(node.doi.toLowerCase()) && (
          <p className="dsc-mapcard__note">Queued for your library{collections[0] ? `, filed in ${collectionLabel(collections[0])}` : ""}.</p>
        )}
      </>
    );
  }, [explorable, onOpen, tiesOf, noteImported, imported, hide, detailId]);

  /**
   * What can be done with several papers at once. The reader's own can be
   * asked about together — a selection drawn round a cluster is, as often as
   * not, a question about how those papers relate — and the outside ones can
   * be dismissed in one go, which is what a cluster of off-topic citers wants.
   */
  const renderBulkActions = useCallback((nodes: GraphNode[], clear: () => void) => {
    const own = nodes.filter((n) => n.in_library);
    const citers = nodes.filter((n) => n.kind === "citer" && n.doi && !imported.has(n.doi.toLowerCase()));
    return (
      <>
        {own.length >= 2 && own.length <= MAX_ASK_PAPERS && (
          <button
            type="button"
            className="dsc-mapcard__btn dsc-mapcard__btn--primary"
            onClick={() => navigate("/conversation/pending", {
              state: pendingConversationState(
                "How do these papers relate to each other? Where do they agree, differ, or build on one another?",
                [], false, own.map((n) => n.id), `${own.length} papers from the citation map`,
              ),
            })}
          >
            Ask how {own.length === nodes.length ? "these" : `your ${own.length}`} relate
          </button>
        )}
        {citers.length > 0 && (
          <button type="button" className="dsc-mapcard__btn" onClick={() => { clear(); void hideMany(citers); }}>
            Not relevant{citers.length === nodes.length ? "" : ` (${citers.length.toLocaleString()})`}
          </button>
        )}
      </>
    );
  }, [imported, navigate, hideMany]);

  const [expandError, setExpandError] = useState(false);
  const expandPaper = useCallback((node: GraphNode) => {
    setExpandError(false);
    void map.expand(node.id).then((ok) => setExpandError(!ok));
  }, [map]);

  /**
   * The abstract and the rest of what OpenAlex knows, opened inside the
   * selected paper's card. This page is the desktop's; a slide-over sheet
   * here covered the map the reader was using to choose the paper.
   */
  const renderDetails = useCallback((node: GraphNode) => {
    if (node.id !== detailId || !detailWork) return null;
    return (
      <MapCardDetails
        work={detailWork}
        loading={enrichLoading}
        error={enrichError}
        onRetry={() => detailDoi && fetchEnrichment(detailDoi)}
      />
    );
  }, [detailId, detailWork, enrichLoading, enrichError, detailDoi, fetchEnrichment]);

  return (
    <>
    <div className="dsc dsc--home">
      <header className="dsc-bar dsc-bar--home">
        <div className="dsc-home__heading">
          {/* Sent here from the library by "Show on discovery map": one click
              back to the list as it was left — shelf, filters, scroll and the
              open paper (lib/libraryReturn). */}
          {returnView && (
            <button
              type="button"
              className="dsc-mapcard__btn dsc-home__back"
              onClick={() => navigate(returnView.path, { state: { [RESTORE_LIBRARY_VIEW]: true } })}
              title="Return to the library view you came from"
            >
              <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="19" y1="12" x2="5" y2="12"/><polyline points="12 19 5 12 12 5"/></svg>
              Back to library
            </button>
          )}
          <h1 className="dsc-home__title"><DiscoverMark />Discover</h1>
        </div>

        {/* One status line for the whole page, and only while it is true. */}
        {!loading && !error && sorted.length > 0 && backfilling && (
          <p className="dsc-home__status" role="status">
            <span className="spinner" style={{ width: 11, height: 11, borderWidth: 2 }} aria-hidden="true" />
            Looking up what cites your library…
          </p>
        )}
      </header>

      <div className="dsc-home__body">
        <CitationMapPanel
          view={map.view}
          loading={map.loading}
          error={map.error}
          onRetry={() => void map.reload()}
          collectionNames={collectionNames}
          highlight={highlight}
          selectedId={selectedId}
          // Details belong to the paper they were opened on: moving the
          // selection, or clearing it, folds them away.
          onSelect={(id) => { selectPaper(id); if (id !== detailId) setDetailId(null); }}
          concealed={dismissed}
          renderActions={renderActions}
          renderDetails={renderDetails}
          renderBulkActions={renderBulkActions}
          onExpand={expandPaper}
          expandingId={map.expanding}
          expandedIds={map.expanded}
          fetchCommon={fetchCommonPapers}
          onAdd={map.add}
          authorHref={(name) => `/library/author/${encodeURIComponent(name)}`}
          initialState={initialMapState}
          onStateChange={rememberMapState}
        />
      </div>


      {actionError && <p className="discover-verdict-error dsc-home__error" role="alert">{actionError}</p>}
      {expandError && <p className="discover-verdict-error dsc-home__error" role="alert">Couldn't fetch the citing papers.</p>}

      {lastHidden && (
        <UndoVerdict
          title={lastHidden.length === 1 ? lastHidden[0].node.title : `${lastHidden.length.toLocaleString()} papers`}
          onUndo={() => void undoHide()}
          onDismiss={dismissUndo}
        />
      )}
    </div>
    </>
  );
}

/** The selected paper's abstract, bibliographic line, topics and links, in the map card. */
function MapCardDetails({ work, loading, error, onRetry }: {
  work: DiscoverWork;
  loading: boolean;
  error: boolean;
  onRetry: () => void;
}) {
  const cites = work.cited_by_count ?? 0;
  const topics = work.topics ?? [];
  return (
    <section className="dsc-mapcard__details" aria-label="Abstract and details">
      {/* Authors, venue and year are already the card's byline. */}
      {cites > 0 && (
        <p className="dsc-mapcard__meta" title="Citation count from OpenAlex">
          Cited by {cites.toLocaleString()} work{cites === 1 ? "" : "s"}
        </p>
      )}
      <h4 className="dsc-mapcard__h">Abstract</h4>
      {loading && !work.abstract ? (
        <div className="discover-detail-abstract-loading" aria-busy="true" aria-label="Loading abstract">
          <span className="skeleton-line" />
          <span className="skeleton-line" />
          <span className="skeleton-line skeleton-line--90" />
          <span className="skeleton-line skeleton-line--60" />
        </div>
      ) : work.abstract ? (
        <p className="dsc-mapcard__abstract">{work.abstract}</p>
      ) : error ? (
        <p className="dsc-mapcard__meta">
          Couldn't load the abstract.{" "}
          <button type="button" className="discover-import-retry" onClick={onRetry}>Try again</button>
        </p>
      ) : (
        <p className="dsc-mapcard__meta">OpenAlex has no abstract for this paper.</p>
      )}
      {topics.length > 0 && (
        <div className="dsc-mapcard__topics">
          {topics.map((t) => <span key={t} className="dsc-mapcard__topic">{t}</span>)}
        </div>
      )}
      <p className="dsc-mapcard__links">
        <a href={`https://doi.org/${work.doi}`} target="_blank" rel="noopener noreferrer" title={work.doi}>DOI ↗</a>
        {work.oa_url && (
          <a href={work.oa_url} target="_blank" rel="noopener noreferrer" title="Open-access full text (OpenAlex)">Open access ↗</a>
        )}
      </p>
    </section>
  );
}
