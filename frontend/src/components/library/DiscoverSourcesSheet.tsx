import { useEffect, useMemo, useState } from "react";
import { createPortal } from "react-dom";
import { useNavigate } from "react-router-dom";
import { useLibraryScope } from "../../hooks/LibraryScopeContext";
import { useMobileSheet } from "../../hooks/useMobileSheet";
import { getCollectionColor } from "../../lib/collectionColors";
import type { DiscoverChip } from "../../lib/discoverSegment";
import {
  collectionDepth, collectionHint, collectionLabel, collectionOwnLabel, collectionParentPath, collectionState,
  sortCollections, type DiscoveryCollection,
} from "../../lib/discovery";
import { useDiscoveryOverview } from "../../lib/discoveryOverview";
import { watchesUrl } from "../../lib/watchlist";
import { loadWatchlist, useWatchlistState } from "../../lib/watchlistStore";
import { useWatchMenus } from "../watches/useWatchMenus";
import WatchMenu, { type WatchMenuItem, type WatchMenuState } from "../watches/WatchMenu";
import { AuthorListRow, TopicListRow } from "../watches/WatchPhoneParts";
import { IconX } from "./icons";

type Tab = "collections" | "topics" | "authors";

/**
 * Everything Discover draws from, in one sheet: the collections (what cites
 * each, and why one has nothing), the topics being watched and the authors
 * being followed.
 *
 * These used to be the Discover tab's front page and Watching's own tabs.
 * They are where the reader goes now and then — to see what a collection is
 * waiting on, to pause a topic, to follow someone — not what they open the
 * tab for, so they are a sheet over the papers rather than a screen in front
 * of them. A row opens its papers; a topic's or an author's ⋯ (or a long
 * press) has the same menu it has everywhere else.
 */
export default function DiscoverSourcesSheet({ open, onClose, collections, onOpenChip }: {
  open: boolean;
  onClose: () => void;
  collections: DiscoveryCollection[];
  onOpenChip: (c: DiscoverChip) => void;
}) {
  const sheet = useMobileSheet({ onClose, active: open });
  const [tab, setTab] = useState<Tab>("collections");
  const [menu, setMenu] = useState<WatchMenuState | null>(null);
  const [error, setError] = useState<string | null>(null);
  const navigate = useNavigate();
  const { data, loaded } = useWatchlistState();
  const overview = useDiscoveryOverview();
  const { collections: ownPaths } = useLibraryScope();
  const { topicItems, authorItems, ask } = useWatchMenus(setError);

  useEffect(() => {
    if (!open) { setMenu(null); setError(null); return; }
    if (!loaded) void loadWatchlist();
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || menu) return;
      e.stopPropagation();
      onClose();
    };
    document.addEventListener("keydown", onKey);
    document.documentElement.classList.add("scroll-locked");
    return () => {
      document.removeEventListener("keydown", onKey);
      document.documentElement.classList.remove("scroll-locked");
    };
  }, [open, loaded, menu, onClose]);

  const sorted = useMemo(() => sortCollections(collections), [collections]);
  const names = useMemo(() => collections.map((c) => c.name), [collections]);
  const byName = useMemo(() => new Map(sorted.map((c) => [c.name, c])), [sorted]);
  const newBy = useMemo(
    () => new Map((overview.data?.collections ?? []).map((c) => [c.name, c.new_count])),
    [overview.data],
  );
  const known = useMemo(() => new Set(names), [names]);

  if (!open) return null;

  // A menu item that leaves for another page closes the sheet behind it.
  const closing = (items: WatchMenuItem[]): WatchMenuItem[] => items.map((it) => (
    it === "sep" || !("onSelect" in it) ? it : { ...it, onSelect: () => { it.onSelect(); if (!/^(Pause|Resume)/.test(it.label)) onClose(); } }
  ));
  const openMenu = (title: string, items: WatchMenuItem[]) => (at: { x: number; y: number }) =>
    setMenu({ title, items: closing(items), ...at });

  const tabs: { id: Tab; label: string; count: number }[] = [
    { id: "collections", label: "Collections", count: sorted.length },
    { id: "topics", label: "Topics", count: data.watches.length },
    { id: "authors", label: "Authors", count: data.authors.length },
  ];

  const body = () => {
    if (tab === "collections") {
      if (sorted.length === 0) {
        return <p className="dsc-src__empty">Add papers to your library and discovery will start tracking what cites them.</p>;
      }
      return (
        <ul className="dsc-src__list">
          {sorted.map((c) => {
            const ready = collectionState(c) === "ready";
            const depth = c.name && byName.has(collectionParentPath(c.name)) ? collectionDepth(c.name) : 0;
            const hasChildren = sorted.some((o) => o.name !== "" && collectionParentPath(o.name) === c.name);
            const fresh = newBy.get(c.name) ?? 0;
            const inner = (
              <>
                <span className="dsc-src__dot" style={{ background: getCollectionColor(c.name, names).solid }} aria-hidden="true" />
                <span className="dsc-src__text">
                  <span className="dsc-src__name">{depth > 0 ? collectionOwnLabel(c.name) : collectionLabel(c.name)}</span>
                  <span className="dsc-src__meta">
                    {ready
                      ? `${c.documents} ${c.documents === 1 ? "paper" : "papers"}${hasChildren ? " · incl. sub-collections" : ""}`
                      : collectionHint(c, hasChildren)}
                  </span>
                </span>
                {ready && (
                  <span className={`dsc-src__fig${fresh > 0 ? " dsc-src__fig--new" : ""}`}>
                    {fresh > 0 ? `${fresh} new` : `${c.candidates.toLocaleString()} waiting`}
                  </span>
                )}
              </>
            );
            return (
              <li key={c.name || "__unfiled"} style={depth > 0 ? { paddingLeft: `${Math.min(depth, 3) * 0.875}rem` } : undefined}>
                {ready ? (
                  <button type="button" className="dsc-src__row" onClick={() => onOpenChip({ kind: "collection", name: c.name })}>
                    {inner}
                  </button>
                ) : (
                  <div className="dsc-src__row dsc-src__row--dim">{inner}</div>
                )}
              </li>
            );
          })}
        </ul>
      );
    }
    if (tab === "topics") {
      return (
        <div className="wch-lrows dsc-src__wch">
          {data.watches.length === 0 && (
            <p className="dsc-src__empty">Get new papers on a topic every day.</p>
          )}
          {data.watches.map((w) => (
            <TopicListRow
              key={w.id}
              watch={w}
              known={known}
              allCollections={ownPaths}
              onOpen={() => { onClose(); navigate(watchesUrl({ topic: w.id }), { replace: true }); }}
              onMenu={openMenu(w.query, topicItems(w))}
            />
          ))}
          <button type="button" className="dsc-src__add" onClick={() => { onClose(); ask({ kind: "add-topic" }); }}>
            + Watch a topic
          </button>
        </div>
      );
    }
    return (
      <div className="wch-lrows dsc-src__wch">
        {data.authors.length === 0 && (
          <p className="dsc-src__empty">Follow an author and their new papers show up in Watching.</p>
        )}
        {data.authors.map((a) => (
          <AuthorListRow
            key={a.author_id}
            author={a}
            onOpen={() => { onClose(); navigate(watchesUrl({ author: a.author_id }), { replace: true }); }}
            onMenu={openMenu(a.name, authorItems(a))}
          />
        ))}
        <button type="button" className="dsc-src__add" onClick={() => { onClose(); ask({ kind: "follow-author" }); }}>
          + Follow an author
        </button>
      </div>
    );
  };

  return createPortal(
    <div className="lib-fsheet-backdrop" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="lib-fsheet dsc-src" role="dialog" aria-modal="true" aria-label="Sources" ref={sheet.ref}>
        <span className="lib-fsheet__grab" data-sheet-handle aria-hidden="true" />
        <header className="lib-fsheet__head">
          <h2 className="lib-fsheet__title">Sources</h2>
          <button type="button" className="lib-fsheet__close" onClick={onClose} aria-label="Close">
            <IconX />
          </button>
        </header>
        <div className="lib-fsheet__segmented dsc-src__tabs" role="tablist" aria-label="Sources">
          {tabs.map((t) => (
            <button
              key={t.id}
              type="button"
              role="tab"
              aria-selected={tab === t.id}
              className={`lib-fsheet__segment${tab === t.id ? " lib-fsheet__segment--on" : ""}`}
              onClick={() => setTab(t.id)}
            >
              {t.label}
              {t.count > 0 && <span className="dsc-src__tabcount">{t.count}</span>}
            </button>
          ))}
        </div>
        {error && <p className="discover-verdict-error" role="alert">{error}</p>}
        <div className="lib-fsheet__body dsc-src__body">{body()}</div>
      </div>
      {menu && <WatchMenu menu={menu} onClose={() => setMenu(null)} />}
    </div>,
    document.body,
  );
}
