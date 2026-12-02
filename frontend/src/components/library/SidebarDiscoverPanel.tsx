import { useEffect, useMemo, type CSSProperties } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { useDiscoveryCollections } from "../../hooks/useDiscovery";
import { useLibraryScope } from "../../hooks/LibraryScopeContext";
import { buildCollectionTree, collectionDepth, collectionLabel, parentCollectionPath } from "../../lib/collectionTree";
import { sortCollections } from "../../lib/discovery";
import { pointDiscoverCollection } from "../../lib/discoverPointer";
import { getCollectionColor } from "../../lib/collectionColors";

/**
 * Discovery, as the sidebar's panel: the collections nested as the library's
 * tree nests them, each carrying the number of papers waiting in it. It is the
 * only collection picker on a desktop; the page beside it is the citation map,
 * and pointing at a row here lights that collection's papers there.
 *
 * The feed itself is a page; this is the way into it. It exists because the
 * rail gives each section the whole panel, and the question discovery is
 * always asked with — *which* collection am I discovering for — was until now
 * only answerable by opening the page and reading its picker.
 *
 * Mounted only while its section is the one showing, so the collections are
 * fetched when the reader asks for them rather than on every page load.
 */
export default function SidebarDiscoverPanel({ onPick }: { onPick?: () => void }) {
  const { collections, loading, error, reload } = useDiscoveryCollections();
  const { collections: ownPaths, collectionDetails } = useLibraryScope();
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
  const ranked = unfiled ? [...tree, unfiled] : tree;
  const names = new Set(tree.map((c) => c.name));
  // Indent only under a parent that is itself on the list; an orphan stands
  // at the top level under its full path.
  // `collectionDepth` counts a top-level collection as 1; a guide is drawn per
  // level *above* the row, as the library's tree does.
  const depthOf = (name: string) =>
    name && names.has(parentCollectionPath(name)) ? collectionDepth(name) - 1 : 0;

  // Nothing stays lit on the map once the panel is gone.
  useEffect(() => () => pointDiscoverCollection(null), []);

  const waiting = collections.reduce((sum, c) => sum + c.candidates, 0);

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
            <span className={`ctree__count${waiting === 0 ? " ctree__count--zero" : ""}`}>{waiting}</span>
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

        {!loading && !error && ranked.length === 0 && (
          <p className="sidebar-panel__state">
            File papers into collections to see what cites them.
          </p>
        )}

        <div className="ctree__list">
          {ranked.map((c) => {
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
                title={`${c.name || "Unfiled"}: ${c.candidates} new paper${c.candidates === 1 ? "" : "s"}`}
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
                <span className={`ctree__count${c.candidates === 0 ? " ctree__count--zero" : ""}`}>
                  {c.candidates}
                </span>
              </button>
            );
          })}
        </div>
      </div>

    </>
  );
}
