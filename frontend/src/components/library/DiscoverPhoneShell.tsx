import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { getCollectionColor } from "../../lib/collectionColors";
import {
  chipKey, chipUrl, rememberDiscoverChip, type DiscoverChip,
} from "../../lib/discoverSegment";
import { collectionLabel, collectionOwnLabel, isExplorable, sortCollections, type DiscoveryCollection } from "../../lib/discovery";
import { loadDiscoveryOverview, useDiscoveryOverview } from "../../lib/discoveryOverview";
import { refreshWatchlistUnseen, useWatchlistState } from "../../lib/watchlistStore";
import DiscoverSourcesSheet from "./DiscoverSourcesSheet";

/** Where the chip row was scrolled to, so moving between chips (each its own
 *  page) does not jump the row back to its start. */
let rowScroll = 0;

/**
 * The head of the phone's Discover tab: its name, the Sources button, and
 * the chips that narrow it.
 *
 * Discover used to open on a list of collections with a Collections |
 * Watching switch over it: a directory to pick from before any paper was on
 * screen, and two halves built as different screens. Now the tab is one
 * screen of papers. "All" is the front page (the best of every source),
 * Watching is what the reader's topics and authors found, and each
 * collection with papers waiting is a chip of its own. The chips stay at the
 * top while the papers scroll; the title scrolls away.
 *
 * Choosing a chip replaces the history entry rather than adding one: it is a
 * control on the screen, not a step through it, so Back leaves the tab.
 * Counting, pausing and managing the sources is occasional work, so it lives
 * in a sheet (DiscoverSourcesSheet) rather than on the front page.
 */
export default function DiscoverPhoneShell({ active, collections }: {
  active: DiscoverChip;
  /** The discovery collections, as the page already holds them. */
  collections: DiscoveryCollection[];
}) {
  const navigate = useNavigate();
  const { unseen } = useWatchlistState();
  const overview = useDiscoveryOverview();
  const [sourcesOpen, setSourcesOpen] = useState(false);
  const activeKey = chipKey(active);

  useEffect(() => { rememberDiscoverChip(active); }, [active]);
  // The chips' "new" counts come from the front page's data; any chip asks
  // for it once, so arriving straight on a collection still shows them.
  useEffect(() => {
    if (!overview.data && !overview.loading) void loadDiscoveryOverview();
    // Only on arrival: the front page refreshes it itself.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  // Watching's count is the only thing the other chips learn of it.
  useEffect(() => { if (active.kind !== "watching") void refreshWatchlistUnseen(); }, [active.kind]);

  const names = useMemo(() => collections.map((c) => c.name), [collections]);
  const chips = useMemo(() => {
    const newBy = new Map((overview.data?.collections ?? []).map((c) => [c.name, c.new_count]));
    const order = new Map((overview.data?.collections ?? []).map((c, i) => [c.name, i]));
    // The front page's order first (most new first, then the collections
    // the reader works in most), then the rest in the library's order.
    const list = sortCollections(collections).filter(isExplorable);
    const ranked = list
      .map((c, i) => ({ c, i }))
      .sort((a, b) => (order.get(a.c.name) ?? 1e6 + a.i) - (order.get(b.c.name) ?? 1e6 + b.i))
      .map(({ c }) => ({ name: c.name, fresh: newBy.get(c.name) ?? 0 }));
    // A collection opened from a link may have nothing waiting; its chip
    // still has to be there to be the lit one.
    if (active.kind === "collection" && !ranked.some((c) => c.name === active.name)) {
      ranked.unshift({ name: active.name, fresh: 0 });
    }
    return ranked;
  }, [collections, overview.data, active]);

  // Keep the row where it was, then make sure the lit chip is in view.
  const rowRef = useRef<HTMLDivElement | null>(null);
  useLayoutEffect(() => {
    const row = rowRef.current;
    if (!row) return;
    row.scrollLeft = rowScroll;
    const on = row.querySelector<HTMLElement>("[aria-selected=true]");
    if (!on) return;
    const pad = 16;
    if (on.offsetLeft - pad < row.scrollLeft) row.scrollLeft = Math.max(0, on.offsetLeft - pad);
    else if (on.offsetLeft + on.offsetWidth + pad > row.scrollLeft + row.clientWidth) {
      row.scrollLeft = on.offsetLeft + on.offsetWidth + pad - row.clientWidth;
    }
    rowScroll = row.scrollLeft;
  }, [activeKey, chips.length]);

  const go = (chip: DiscoverChip) => {
    if (chipKey(chip) === activeKey) {
      window.scrollTo({ top: 0 });
      return;
    }
    rememberDiscoverChip(chip);
    navigate(chipUrl(chip), { replace: true });
    window.scrollTo({ top: 0 });
  };

  const chip = (c: DiscoverChip, label: string, opts: { dot?: string; fresh?: number; title?: string; tone?: "watch" } = {}) => {
    const on = chipKey(c) === activeKey;
    const fresh = opts.fresh ?? 0;
    return (
      <button
        key={chipKey(c)}
        type="button"
        role="tab"
        aria-selected={on}
        className={`dsc-chip${on ? " dsc-chip--on" : ""}${opts.tone ? ` dsc-chip--${opts.tone}` : ""}`}
        title={opts.title}
        aria-label={fresh > 0 ? `${opts.title ?? label}, ${fresh} new` : opts.title ?? label}
        onClick={() => go(c)}
      >
        {opts.dot && <span className="dsc-chip__dot" style={{ background: opts.dot }} aria-hidden="true" />}
        <span className="dsc-chip__label">{label}</span>
        {fresh > 0 && <span className="dsc-chip__new" aria-hidden="true">{fresh > 99 ? "99+" : fresh}</span>}
      </button>
    );
  };

  return (
    <>
      <header className="dsc-ph">
        <h1 className="dsc-ph__title">Discover</h1>
        <button
          type="button"
          className="dsc-ph__btn"
          onClick={() => setSourcesOpen(true)}
          aria-haspopup="dialog"
          aria-label="Sources: collections, topics and authors"
          title="Sources"
        >
          <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M4 6h10" /><path d="M18 6h2" /><circle cx="16" cy="6" r="2" />
            <path d="M4 12h4" /><path d="M12 12h8" /><circle cx="10" cy="12" r="2" />
            <path d="M4 18h12" /><circle cx="18" cy="18" r="2" />
          </svg>
          <span className="dsc-ph__btn-label">Sources</span>
        </button>
      </header>

      <div className="dsc-chips-wrap">
        <div
          className="dsc-chips"
          role="tablist"
          aria-label="Show papers from"
          ref={rowRef}
          onScroll={(e) => { rowScroll = e.currentTarget.scrollLeft; }}
        >
          {chip({ kind: "all" }, "All")}
          {chip({ kind: "watching" }, "Watching", { fresh: active.kind === "watching" ? 0 : unseen, tone: "watch" })}
          {chips.map((c) => chip(
            { kind: "collection", name: c.name },
            collectionOwnLabel(c.name),
            { dot: getCollectionColor(c.name, names).solid, fresh: c.fresh, title: collectionLabel(c.name) },
          ))}
        </div>
      </div>

      <DiscoverSourcesSheet
        open={sourcesOpen}
        onClose={() => setSourcesOpen(false)}
        collections={collections}
        onOpenChip={(c) => { setSourcesOpen(false); go(c); }}
      />
    </>
  );
}
