import { useCallback, useEffect, useState, type CSSProperties, type MouseEvent, type ReactNode } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { useLibraryScope } from "../../hooks/LibraryScopeContext";
import { getCollectionColor } from "../../lib/collectionColors";
import { WATCHES_PATH, parseWatchLocation, watchesUrl, type WatchLocation } from "../../lib/watchlist";
import { loadWatchlist, useWatchlistState } from "../../lib/watchlistStore";
import { IconPlus } from "../library/icons";
import { useWatchMenus } from "./useWatchMenus";
import WatchMenu, { type WatchMenuItem, type WatchMenuState } from "./WatchMenu";
import { IconPerson, WatchMark } from "./watchParts";

/**
 * Watching, as the sidebar's panel: every paper, then every topic and every
 * author as a row that narrows the papers to its own. It is to the watching
 * page what the collection tree is to the library, and it is the page's only
 * navigation: the heads open the tables of topics and authors, and every row
 * answers a right-click (or a long press) with what can be done to it.
 *
 * It reads the copy of the list the page reads (lib/watchlistStore), so a
 * watch dropped on the page leaves here in the same moment.
 */
export default function SidebarWatchesPanel({ onPick }: { onPick?: () => void }) {
  const { data, loaded, loading, error } = useWatchlistState();
  const { collections: ownPaths } = useLibraryScope();
  const navigate = useNavigate();
  const location = useLocation();
  const [params] = useSearchParams();

  const onPage = location.pathname.startsWith(WATCHES_PATH);
  const loc = onPage ? parseWatchLocation(params) : null;

  // The page reads the list itself when it opens; the panel does so only
  // when it is showing beside some other page.
  useEffect(() => {
    if (!onPage && !loaded) void loadWatchlist();
  }, [onPage, loaded]);

  const go = (next: Partial<WatchLocation>) => {
    navigate(watchesUrl(next));
    onPick?.();
  };

  const [menu, setMenu] = useState<WatchMenuState | null>(null);
  const closeMenu = useCallback(() => setMenu(null), []);
  const [failure, setFailure] = useState<string | null>(null);
  const { topicItems, authorItems, sectionItems, ask } = useWatchMenus(setFailure);
  const openMenu = (title: string, items: WatchMenuItem[]) => (e: MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    setMenu({ title, items, x: e.clientX, y: e.clientY });
  };

  const newCount = data.items.filter((it) => it.is_new).length;
  const narrowed = loc !== null && (loc.topic !== null || loc.author !== null);

  const shelf = (key: string, label: string, icon: ReactNode, count: number, active: boolean, onClick: () => void, title: string) => (
    <button
      key={key}
      type="button"
      className={`ctree__row ctree__row--button ctree__row--shelf${active ? " ctree__row--active" : ""}`}
      onClick={onClick}
      onContextMenu={openMenu("Watching", sectionItems())}
      title={title}
    >
      <span className="ctree__twisty-spacer" aria-hidden="true" />
      <span className="ctree__icon">{icon}</span>
      <span className="ctree__label">{label}</span>
      <span className={`ctree__count${count === 0 ? " ctree__count--zero" : ""}`}>{count}</span>
    </button>
  );

  return (
    <div className="sidebar-panel__body ctree ctree--sidebar ctree--watching" onContextMenu={openMenu("Watching", sectionItems())}>
      <div className="ctree__shelves">
        {shelf("new", "All papers", <WatchMark />, data.items.length, loc?.view === "new" && !narrowed,
          () => go({ view: "new" }),
          newCount > 0 ? `${data.items.length} papers, ${newCount} new since your last visit` : `${data.items.length} papers from your topics and authors`)}
      </div>

      {!loaded && loading && <p className="sidebar-panel__state">Reading your watches…</p>}
      {failure && (
        <p className="sidebar-panel__state" role="alert">
          {failure}{" "}
          <button type="button" className="sidebar-panel__retry" onClick={() => setFailure(null)}>Dismiss</button>
        </p>
      )}
      {error && !loading && (
        <p className="sidebar-panel__state">
          {error}{" "}
          <button type="button" className="sidebar-panel__retry" onClick={() => void loadWatchlist()}>Try again</button>
        </p>
      )}
      {loaded && data.watches.length === 0 && data.authors.length === 0 && (
        <p className="sidebar-panel__state">
          Watch a topic or follow an author, and their new papers are collected for you every day.
        </p>
      )}

      {(data.watches.length > 0 || loaded) && (
        <>
          <div className="ctree__head">
            <button type="button" className={`ctree__head-label ctree__head-link${loc?.view === "topics" ? " ctree__head-link--active" : ""}`} onClick={() => go({ view: "topics" })} title="All your topics, as a table">Topics</button>
            <span className="ctree__head-actions">
              <button type="button" className="ctree__head-btn" onClick={() => { ask({ kind: "add-topic" }); onPick?.(); }} title="Watch a topic" aria-label="Watch a topic">
                <IconPlus />
              </button>
            </span>
          </div>
          <div className="ctree__list">
            {data.watches.map((w) => {
              const active = loc?.view === "new" && loc.topic === w.id;
              return (
                <button
                  key={w.id}
                  type="button"
                  className={`ctree__row ctree__row--button${active ? " ctree__row--active" : ""}${w.paused ? " ctree__row--paused" : ""}`}
                  style={{ "--ctree-col": getCollectionColor(w.collection, ownPaths).solid } as CSSProperties}
                  title={`“${w.query}” for ${w.collection || "Unfiled papers"}${w.paused ? " (paused)" : `: ${w.matches} ${w.matches === 1 ? "paper" : "papers"}`}`}
                  onClick={() => go({ view: "new", topic: w.id })}
                  onContextMenu={openMenu(w.query, topicItems(w))}
                >
                  <span className="ctree__twisty-spacer" aria-hidden="true" />
                  <span className="ctree__dot" aria-hidden="true" />
                  <span className="ctree__label">{w.query}</span>
                  {w.new > 0 && !w.paused && <span className="ctree__fresh" aria-label={`${w.new} new`} />}
                  <span className={`ctree__count${w.paused || w.matches === 0 ? " ctree__count--empty" : ""}`}>
                    {w.paused ? "paused" : w.matches}
                  </span>
                </button>
              );
            })}
          </div>
        </>
      )}

      {(data.authors.length > 0 || loaded) && (
        <>
          <div className="ctree__head">
            <button type="button" className={`ctree__head-label ctree__head-link${loc?.view === "authors" ? " ctree__head-link--active" : ""}`} onClick={() => go({ view: "authors" })} title="All the authors you follow, as a table">Authors</button>
            <span className="ctree__head-actions">
              <button type="button" className="ctree__head-btn" onClick={() => { ask({ kind: "follow-author" }); onPick?.(); }} title="Follow an author" aria-label="Follow an author">
                <IconPlus />
              </button>
            </span>
          </div>
          <div className="ctree__list">
            {data.authors.map((a) => {
              const active = loc?.view === "new" && loc.author === a.author_id;
              return (
                <button
                  key={a.author_id}
                  type="button"
                  className={`ctree__row ctree__row--button${active ? " ctree__row--active" : ""}`}
                  title={[a.name, a.affiliation, `${a.works} recent ${a.works === 1 ? "paper" : "papers"}`].filter(Boolean).join(" · ")}
                  onClick={() => go({ view: "new", author: a.author_id })}
                  onContextMenu={openMenu(a.name, authorItems(a))}
                >
                  <span className="ctree__twisty-spacer" aria-hidden="true" />
                  <span className="ctree__icon ctree__icon--person"><IconPerson /></span>
                  <span className="ctree__label">{a.name}</span>
                  {a.new > 0 && <span className="ctree__fresh" aria-label={`${a.new} new`} />}
                  <span className={`ctree__count${a.works === 0 ? " ctree__count--empty" : ""}`}>{a.works}</span>
                </button>
              );
            })}
          </div>
        </>
      )}

      {menu && <WatchMenu menu={menu} onClose={closeMenu} />}
    </div>
  );
}
