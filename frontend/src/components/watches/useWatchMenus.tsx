import { useCallback } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { useLibraryScope } from "../../hooks/LibraryScopeContext";
import { authorPageUrl } from "../../lib/authors";
import { collectionOwnLabel } from "../../lib/discovery";
import { WATCHES_PATH, watchesUrl, type WatchlistAuthor, type WatchlistWatch } from "../../lib/watchlist";
import { requestWatchAction, setWatchPaused, type WatchAction } from "../../lib/watchlistStore";
import type { WatchMenuItem } from "./WatchMenu";
import { MenuIcon } from "./watchMenuIcons";

/**
 * What a topic, an author or the section as a whole can be asked, wherever
 * it is right-clicked: the sidebar's rows, the page's tables, the scope line
 * over the papers. One list per thing, so the same gesture offers the same
 * controls in every place.
 *
 * Dialogs and removals belong to the page (it holds the undo), so the menus
 * ask for them through the store and go to the page first when it is not
 * the one showing.
 */
export function useWatchMenus(onError?: (message: string) => void) {
  const navigate = useNavigate();
  const location = useLocation();
  const { setScope } = useLibraryScope();

  const ask = useCallback((a: WatchAction) => {
    if (!location.pathname.startsWith(WATCHES_PATH)) navigate(watchesUrl());
    requestWatchAction(a);
  }, [location.pathname, navigate]);

  const topicItems = useCallback((w: WatchlistWatch): WatchMenuItem[] => {
    const shelf = w.collection ? collectionOwnLabel(w.collection) : "Unfiled papers";
    return [
      { label: "Show its papers", icon: MenuIcon.list, onSelect: () => navigate(watchesUrl({ topic: w.id })) },
      { label: "Edit topic…", icon: MenuIcon.edit, onSelect: () => ask({ kind: "edit-topic", watch: w }) },
      w.paused
        ? { label: "Resume watching", icon: MenuIcon.play, onSelect: () => void setWatchPaused(w.id, false).catch((e: Error) => onError?.(e.message)) }
        : { label: "Pause", icon: MenuIcon.pause, hint: "Stop looking for new papers for now", onSelect: () => void setWatchPaused(w.id, true).catch((e: Error) => onError?.(e.message)) },
      "sep",
      { label: `Discover for ${shelf}`, icon: MenuIcon.compass, onSelect: () => navigate(`/library/citations?collection=${encodeURIComponent(w.collection)}`) },
      { label: `Open ${shelf} in library`, icon: MenuIcon.book, onSelect: () => { setScope(w.collection); navigate("/library"); } },
      "sep",
      { label: "Stop watching", icon: MenuIcon.trash, danger: true, onSelect: () => ask({ kind: "remove-topic", watch: w }) },
    ];
  }, [navigate, ask, setScope, onError]);

  const authorItems = useCallback((a: WatchlistAuthor): WatchMenuItem[] => [
    { label: "Show their papers", icon: MenuIcon.list, onSelect: () => navigate(watchesUrl({ author: a.author_id })) },
    { label: "Author page", icon: MenuIcon.person, onSelect: () => navigate(authorPageUrl(a.name)) },
    { label: "OpenAlex profile", icon: MenuIcon.link, href: `https://openalex.org/authors/${encodeURIComponent(a.author_id)}`, external: true },
    "sep",
    { label: "Unfollow", icon: MenuIcon.personMinus, danger: true, onSelect: () => ask({ kind: "unfollow-author", author: a }) },
  ], [navigate, ask]);

  const sectionItems = useCallback((): WatchMenuItem[] => [
    { label: "Watch a topic…", icon: MenuIcon.plus, onSelect: () => ask({ kind: "add-topic" }) },
    { label: "Follow an author…", icon: MenuIcon.personPlus, onSelect: () => ask({ kind: "follow-author" }) },
    "sep",
    { label: "All papers", icon: MenuIcon.list, onSelect: () => navigate(watchesUrl()) },
    { label: "Manage topics", icon: MenuIcon.hash, onSelect: () => navigate(watchesUrl({ view: "topics" })) },
    { label: "Manage authors", icon: MenuIcon.person, onSelect: () => navigate(watchesUrl({ view: "authors" })) },
  ], [ask, navigate]);

  return { topicItems, authorItems, sectionItems, ask };
}
