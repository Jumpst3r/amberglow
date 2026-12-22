import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { authFetch } from "../../lib/authFetch";
import { getCollectionColor } from "../../lib/collectionColors";
import { importDiscoveredPaper } from "../../lib/discoveredImport";
import { WATCHING_PATH, chipUrl, type DiscoverChip } from "../../lib/discoverSegment";
import { collectionLabel, collectionOwnLabel, type DiscoveryItem } from "../../lib/discovery";
import {
  dropOverviewPaper, loadDiscoveryOverview, restoreOverviewPaper, useDiscoveryOverview,
} from "../../lib/discoveryOverview";
import { watchItemCollection, watchesUrl, type WatchlistItem } from "../../lib/watchlist";
import {
  dismissWatchItem, loadWatchlist, noteWatchItemSaved, restoreWatchItem, useWatchlistState,
} from "../../lib/watchlistStore";
import { useRowSwipe } from "../../hooks/useRowSwipe";
import { WatchCard } from "../watches/WatchPhoneParts";
import { DiscoveryCard, UndoVerdict } from "./DiscoverFeed";
import ProfileNudgeCard from "./ProfileNudgeCard";
import PaperSwipeShell from "./PaperSwipeShell";
import { RefRowSkeletonList } from "./Skeletons";

/** How many of Watching's new papers the front page shows. */
const WATCH_PREVIEW = 3;

/** A swipe row's id: the same paper can be waiting in two collections. */
const rowId = (source: string, doi: string) => `${source}\u0000${doi}`;

interface Undo {
  title: string;
  run: () => void;
}

/**
 * The phone's Discover front page ("All"): the best of every source, before
 * any choosing.
 *
 * First what the reader's topics and authors turned up since they last
 * looked, then one section per collection with papers waiting — the ones
 * with the most new papers first, then the ones the reader works in most —
 * each showing the first few papers of that collection's own feed. Every
 * collection is still ranked on its own; the page only puts the answers side
 * by side, and "See all" (or the collection's chip) opens the whole feed.
 *
 * A paper opens in its own feed, where the sheet pages through its
 * neighbours; the row gestures are the feed's: right adds, left is "Not for
 * me".
 */
export default function DiscoverDigest({ collectionNames, onOpenChip }: {
  collectionNames: string[];
  onOpenChip: (c: DiscoverChip) => void;
}) {
  const navigate = useNavigate();
  const overview = useDiscoveryOverview();
  const watch = useWatchlistState();
  const [undo, setUndo] = useState<Undo | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [adding, setAdding] = useState<ReadonlySet<string>>(() => new Set());
  // Stable, so the toast's timer is not restarted by every render.
  const clearUndo = useCallback(() => setUndo(null), []);

  // Read afresh on every arrival: a visit to a feed changes what is new.
  useEffect(() => { void loadDiscoveryOverview(); }, []);
  // The watched papers without recording a visit: reading the front page is
  // not reading Watching, so its "new" markers stay until Watching is open.
  useEffect(() => { if (!watch.loaded && !watch.loading) void loadWatchlist(); }, [watch.loaded, watch.loading]);

  const watchNew = useMemo(() => watch.data.items.filter((it) => it.is_new), [watch.data.items]);
  const sections = useMemo(() => overview.data?.collections ?? [], [overview.data]);

  // ── Answers ─────────────────────────────────────────────────────
  const verdict = useCallback(async (collection: string, item: DiscoveryItem, state: "hidden" | "saved") => {
    const r = await authFetch("/api/user/discovery-feedback", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ collection, doi: item.doi, state, title: item.title }),
    });
    if (!r.ok) throw new Error(`Feedback failed (${r.status})`);
  }, []);

  const hidePick = useCallback((collection: string, item: DiscoveryItem) => {
    const at = sections.find((s) => s.name === collection)?.items.findIndex((it) => it.doi === item.doi) ?? 0;
    dropOverviewPaper(collection, item.doi);
    setNotice(null);
    setUndo({
      title: item.title,
      run: () => {
        restoreOverviewPaper(collection, item, Math.max(0, at));
        void authFetch(
          `/api/user/discovery-feedback?collection=${encodeURIComponent(collection)}&doi=${encodeURIComponent(item.doi)}`,
          { method: "DELETE", credentials: "include" },
        ).catch(() => undefined);
      },
    });
    verdict(collection, item, "hidden").catch(() => {
      restoreOverviewPaper(collection, item, Math.max(0, at));
      setUndo(null);
      setNotice("Couldn't hide that paper.");
    });
  }, [sections, verdict]);

  const openPick = useCallback((collection: string, doi: string) => {
    navigate(`${chipUrl({ kind: "collection", name: collection })}&open=${encodeURIComponent(doi)}`);
  }, [navigate]);

  const addPick = useCallback(async (collection: string, item: DiscoveryItem) => {
    const id = rowId(collection, item.doi);
    setAdding((s) => new Set([...s, id]));
    const r = await importDiscoveredPaper({
      doi: item.doi, title: item.title, authors: item.authors, year: item.pub_year, collection,
    });
    setAdding((s) => { const n = new Set(s); n.delete(id); return n; });
    if (r.status === "done") {
      dropOverviewPaper(collection, item.doi);
      void verdict(collection, item, "saved").catch(() => undefined);
      return;
    }
    if (r.status === "error") { setNotice(r.message || "Couldn't add that paper."); return; }
    // The paper needs the reader's hands (no open copy): its pane says how.
    openPick(collection, item.doi);
  }, [verdict, openPick]);

  const openWatched = useCallback((doi: string) => {
    navigate(`${WATCHING_PATH}?open=${encodeURIComponent(doi)}`);
  }, [navigate]);

  const hideWatched = useCallback((item: WatchlistItem) => {
    const at = watch.data.items.findIndex((it) => it.doi === item.doi);
    setNotice(null);
    setUndo({ title: item.title, run: () => void restoreWatchItem(item, Math.max(0, at)) });
    dismissWatchItem(item).catch((e: Error) => { setUndo(null); setNotice(e.message || "Couldn't hide that paper."); });
  }, [watch.data.items]);

  const addWatched = useCallback(async (item: WatchlistItem) => {
    const id = rowId("watch", item.doi);
    setAdding((s) => new Set([...s, id]));
    const r = await importDiscoveredPaper({
      doi: item.doi, title: item.title, authors: item.authors, year: item.pub_year,
      collection: watchItemCollection(item),
    });
    setAdding((s) => { const n = new Set(s); n.delete(id); return n; });
    if (r.status === "done") { noteWatchItemSaved(item); return; }
    if (r.status === "error") { setNotice(r.message || "Couldn't add that paper."); return; }
    openWatched(item.doi);
  }, [openWatched]);

  // ── Row gestures ────────────────────────────────────────────────
  const commitRef = useRef<(id: string) => void>(() => undefined);
  commitRef.current = (id: string) => {
    const [source, doi] = id.split("\u0000");
    if (source === "watch") {
      const it = watch.data.items.find((x) => x.doi === doi);
      if (it) void addWatched(it);
      return;
    }
    const it = sections.find((s) => s.name === source)?.items.find((x) => x.doi === doi);
    if (it) void addPick(source, it);
  };
  const rowSwipe = useRowSwipe({
    enabled: true,
    onLeadingCommit: useCallback((id: string) => commitRef.current(id), []),
  });

  // ── Render ──────────────────────────────────────────────────────
  const firstLoad = !overview.data && (overview.loading || !overview.error);
  const nothing = !firstLoad && sections.length === 0 && watchNew.length === 0;

  return (
    <div className="dsc-digest" ref={rowSwipe.attach}>
      {notice && <p className="discover-verdict-error" role="alert">{notice}</p>}

      {!firstLoad && <ProfileNudgeCard />}

      {watchNew.length > 0 && (
        <section className="dsc-dsec dsc-dsec--watch" aria-labelledby="dsc-dsec-watch">
          <header className="dsc-dsec__head">
            <h2 className="dsc-dsec__title" id="dsc-dsec-watch">
              <span className="dsc-dsec__icon" aria-hidden="true">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
                  <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12Z" /><circle cx="12" cy="12" r="3" />
                </svg>
              </span>
              New in Watching
            </h2>
            <button type="button" className="dsc-dsec__more" onClick={() => onOpenChip({ kind: "watching" })}>
              {watchNew.length > WATCH_PREVIEW ? `See all ${watchNew.length}` : "Open"}
            </button>
          </header>
          <div className="discover-ref-list wch-cards">
            {watchNew.slice(0, WATCH_PREVIEW).map((it) => {
              const id = rowId("watch", it.doi);
              return (
                <PaperSwipeShell
                  key={id}
                  id={id}
                  canAdd={!adding.has(id)}
                  addLabel={(() => { const shelf = watchItemCollection(it); return shelf ? `Add to ${collectionOwnLabel(shelf)}` : "Add to library"; })()}
                  onAdd={() => { rowSwipe.close(); void addWatched(it); }}
                  onDismiss={() => { rowSwipe.close(); hideWatched(it); }}
                >
                  <WatchCard
                    item={it}
                    imported={false}
                    adding={adding.has(id)}
                    selected={false}
                    narrowedTo={null}
                    onOpen={() => { if (!rowSwipe.isSuppressingClick()) openWatched(it.doi); }}
                    onHide={() => hideWatched(it)}
                    onMenu={() => openWatched(it.doi)}
                    onSource={(s) => navigate(
                      s.kind === "topic" ? watchesUrl({ topic: s.watch_id ?? null }) : watchesUrl({ author: s.author_id ?? null }),
                      { replace: true },
                    )}
                  />
                </PaperSwipeShell>
              );
            })}
          </div>
        </section>
      )}

      {firstLoad && <RefRowSkeletonList count={5} />}

      {overview.error && !overview.data && (
        <div className="discover-empty">
          <p>{overview.error}</p>
          <p className="discover-empty-hint">
            <button type="button" className="discover-import-retry" onClick={() => void loadDiscoveryOverview()}>Try again</button>
          </p>
        </div>
      )}

      {sections.map((s) => {
        const headId = `dsc-dsec-${collectionNames.indexOf(s.name)}-${s.items.length}`;
        return (
          <section key={s.name || "__unfiled"} className="dsc-dsec" aria-labelledby={headId}>
            <header className="dsc-dsec__head">
              <h2 className="dsc-dsec__title" id={headId} title={collectionLabel(s.name)}>
                <span className="dsc-dsec__dot" style={{ background: getCollectionColor(s.name).solid }} aria-hidden="true" />
                <span className="dsc-dsec__name">{collectionOwnLabel(s.name)}</span>
                {s.new_count > 0 && <span className="dsc-dsec__new">{s.new_count} new</span>}
              </h2>
              <button type="button" className="dsc-dsec__more" onClick={() => onOpenChip({ kind: "collection", name: s.name })}>
                {s.total > s.items.length ? `See all ${s.total}` : "Open"}
              </button>
            </header>
            {s.items.length === 0 ? (
              <p className="dsc-dsec__empty">You've answered for everything shown here. Open the collection for the rest.</p>
            ) : (
              <div className="discover-ref-list">
                {s.items.map((it) => {
                  const id = rowId(s.name, it.doi);
                  return (
                    <PaperSwipeShell
                      key={id}
                      id={id}
                      canAdd={!adding.has(id)}
                      addLabel={`Add to ${collectionOwnLabel(s.name)}`}
                      onAdd={() => { rowSwipe.close(); void addPick(s.name, it); }}
                      onDismiss={() => { rowSwipe.close(); hidePick(s.name, it); }}
                    >
                      <DiscoveryCard
                        item={it}
                        imported={false}
                        adding={adding.has(id)}
                        selected={false}
                        onSelect={() => { if (!rowSwipe.isSuppressingClick()) openPick(s.name, it.doi); }}
                        onHide={() => hidePick(s.name, it)}
                      />
                    </PaperSwipeShell>
                  );
                })}
              </div>
            )}
          </section>
        );
      })}

      {nothing && (
        <div className="discover-empty">
          <p>Nothing waiting right now.</p>
          <p className="discover-empty-hint">
            Discover re-checks what cites your library as papers are added, and Watching looks for your topics every day.
          </p>
        </div>
      )}

      {!firstLoad && !nothing && (
        <p className="dsc-digest__foot">
          {overview.data && overview.data.more > 0
            ? `${overview.data.more} more ${overview.data.more === 1 ? "collection has" : "collections have"} papers waiting. Pick one above, or open Sources.`
            : "That's the top of every source. Swipe right to add, left for “Not for me”."}
        </p>
      )}

      {undo && (
        <UndoVerdict
          title={undo.title}
          onUndo={() => { undo.run(); setUndo(null); }}
          onDismiss={clearUndo}
        />
      )}
    </div>
  );
}
