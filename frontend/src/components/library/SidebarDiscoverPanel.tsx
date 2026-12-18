import { useEffect, useMemo, type CSSProperties } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { useDiscoveryCollections } from "../../hooks/useDiscovery";
import { useLibraryScope } from "../../hooks/LibraryScopeContext";
import { buildCollectionTree, collectionDepth, collectionLabel, parentCollectionPath } from "../../lib/collectionTree";
import {
  collectionCount,
  collectionRowTitle,
  collectionsWithoutDiscovery,
  sortCollections,
} from "../../lib/discovery";
import { pointDiscoverCollection } from "../../lib/discoverPointer";
import { getCollectionColor } from "../../lib/collectionColors";

/**
 * Discovery, as the sidebar's panel: the collections nested as the library's
 * tree nests them, each carrying the number of papers waiting in it. It is the
 * only collection picker on a desktop; the page beside it is the citation map,
 * and pointing at a row here lights that collection's papers there.
 *
 * The feed itself is a page; this is the way into it, and says which
 * collection discovery is running for.
 *
 * Mounted only while its section is the one showing, so the collections are
 * fetched when the reader asks for them rather than on every page load.
 */
export default function SidebarDiscoverPanel({ onPick }: { onPick?: () => void }) {
  const { collections, loading, error, reload } = useDiscoveryCollections();
  const { collections: ownPaths, collectionDetails, documents } = useLibraryScope();
  const navigate = useNavigate();
  const location = useLocation();
  const [params] = useSearchParams();

  // Which feed is open, if any. `?collection=` (empty) is the unfiled bucket
  // and no parameter at all is the picker, so the two cannot be collapsed
  // into one check.
  const onDiscover = location.pathname.startsWith("/library/citations");
  const openName = onDiscover ? params.get("collection") : null;

  const go = (name: string | null) => {
    navigate(
      name === null
        ? "/library/citations"
        : `/library/citations?collection=${encodeURIComponent(name)}`
    );
    onPick?.();
  };

  // The library's own order — the reader's arrangement, not the alphabet — so
  // the two sidebars list the same collections the same way and a nested
  // collection sits under its parent. A collection the library tree does not
  // know keeps its alphabetical place after the rest. Unfiled goes last.
  const libraryOrder = useMemo(() => {
    const order = new Map<string, number>();
    buildCollectionTree(ownPaths, [], collectionDetails).forEach((n, i) => order.set(n.path, i));
    return order;
  }, [ownPaths, collectionDetails]);
  const tree = sortCollections(collections.filter((c) => c.name !== "")).sort(
    (a, b) => (libraryOrder.get(a.name) ?? Infinity) - (libraryOrder.get(b.name) ?? Infinity),
  );
  const unfiled = collections.find((c) => c.name === "");

  // The library's collections discovery has no row for (one with no papers of
  // its own, say). Listed in their place, greyed, so this tree does not lose a
  // collection the library's tree shows.
  const absent = useMemo(() => {
    if (loading || error) return [];
    const archived = new Set(collectionDetails.filter((d) => d.archived).map((d) => d.name));
    return collectionsWithoutDiscovery(ownPaths, collections, archived);
  }, [loading, error, ownPaths, collections, collectionDetails]);
  type Row = { name: string; col: (typeof collections)[number] | null };
  const rows: Row[] = [
    ...tree.map((c) => ({ name: c.name, col: c })),
    ...absent.map((name) => ({ name, col: null })),
  ].sort((a, b) => (libraryOrder.get(a.name) ?? Infinity) - (libraryOrder.get(b.name) ?? Infinity));
  if (unfiled) rows.push({ name: "", col: unfiled });
  const names = new Set(rows.filter((r) => r.name !== "").map((r) => r.name));
  // Indent only under a parent that is itself on the list; an orphan stands
  // at the top level under its full path.
  // `collectionDepth` counts a top-level collection as 1; a guide is drawn per
  // level *above* the row, as the library's tree does.
  const depthOf = (name: string) =>
    name && names.has(parentCollectionPath(name)) ? collectionDepth(name) - 1 : 0;

  // Nothing stays lit on the map once the panel is gone.
  useEffect(() => () => pointDiscoverCollection(null), []);

  const filedHere = (path: string) =>
    documents.some((d) => (d.collections ?? [d.collection]).some((c) => c === path || c.startsWith(`${path}/`)));

  return (
    <>
      <div className="sidebar-panel__body ctree ctree--sidebar ctree--discover">
        <div className="ctree__shelves">
          <button
            type="button"
            className={`ctree__row ctree__row--button ctree__row--shelf${onDiscover && openName === null ? " ctree__row--active" : ""}`}
            onClick={() => go(null)}
            title="Your library's citation map"
          >
            <span className="ctree__twisty-spacer" aria-hidden="true" />
            <span className="ctree__icon">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <circle cx="12" cy="12" r="10" />
                <polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" />
              </svg>
            </span>
            <span className="ctree__label">Citation map</span>
            {/* No count: a sum over the collections counts a paper once per
                collection it cites, which is no number the map shows. */}
          </button>
        </div>

        <div className="ctree__head">
          <span className="ctree__head-label">Collections</span>
        </div>

        {loading && <p className="sidebar-panel__state">Reading your collections…</p>}

        {error && !loading && (
          <p className="sidebar-panel__state">
            {error}{" "}
            <button type="button" className="sidebar-panel__retry" onClick={() => void reload()}>
              Try again
            </button>
          </p>
        )}

        {!loading && !error && rows.length === 0 && (
          <p className="sidebar-panel__state">
            File papers into collections to see what cites them.
          </p>
        )}

        <div className="ctree__list">
          {rows.map(({ name, col: c }) => {
            if (!c) {
              const depth = depthOf(name);
              return (
                <div
                  key={`absent:${name}`}
                  className="ctree__row ctree__row--inert"
                  style={{ "--ctree-col": getCollectionColor(name, ownPaths).solid } as CSSProperties}
                  title={filedHere(name)
                    ? `${name}: Discovery follows each paper's first collection, and the papers here are filed first in another one.`
                    : `${name}: No papers yet. Add papers here and discovery will track what cites them.`}
                >
                  {Array.from({ length: depth }, (_, i) => (
                    <span key={i} className="ctree__guide" aria-hidden="true" />
                  ))}
                  <span className="ctree__twisty-spacer" aria-hidden="true" />
                  <span className="ctree__dot" aria-hidden="true" />
                  <span className="ctree__label">{depth > 0 ? collectionLabel(name) : name}</span>
                  <span className="ctree__count ctree__count--empty" aria-hidden="true">–</span>
                </div>
              );
            }
            const depth = depthOf(c.name);
            const label = !c.name ? "Unfiled" : depth > 0 ? collectionLabel(c.name) : c.name;
            const color = getCollectionColor(c.name, ownPaths);
            const active = onDiscover && openName === c.name;
            return (
              <button
                key={c.name || "__unfiled"}
                type="button"
                className={`ctree__row ctree__row--button${active ? " ctree__row--active" : ""}`}
                style={{ "--ctree-col": color.solid } as CSSProperties}
                title={collectionRowTitle(c, !!c.name && tree.some((o) => o.name.startsWith(`${c.name}/`)))}
                onClick={() => go(c.name)}
                onMouseEnter={() => pointDiscoverCollection(c.name)}
                onMouseLeave={() => pointDiscoverCollection(null)}
                onFocus={() => pointDiscoverCollection(c.name)}
                onBlur={() => pointDiscoverCollection(null)}
              >
                {Array.from({ length: depth }, (_, i) => (
                  <span key={i} className="ctree__guide" aria-hidden="true" />
                ))}
                <span className="ctree__twisty-spacer" aria-hidden="true" />
                <span className="ctree__dot" aria-hidden="true" />
                <span className="ctree__label">{label}</span>
                <span className={`ctree__count${collectionCount(c) === 0 ? " ctree__count--empty" : ""}`}>
                  {collectionCount(c)}
                </span>
              </button>
            );
          })}
        </div>
      </div>

    </>
  );
}
