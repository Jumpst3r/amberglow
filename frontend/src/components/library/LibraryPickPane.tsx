import { useMemo } from "react";
import DiscoverDetailPane, { type DiscoverWork } from "./DiscoverDetailPane";
import { usePaperEnrichment } from "../../hooks/usePaperEnrichment";
import { splitAuthors } from "../../lib/authors";
import { pickShelfLabel, type LibraryPick } from "../../lib/libraryPicks";
import type { PaneNav } from "./DocPaneNavbar";

interface Props {
  pick: LibraryPick;
  docked: boolean;
  queued: boolean;
  nav?: PaneNav;
  onClose: () => void;
  onImported: (pick: LibraryPick) => void;
  onDismiss: (pick: LibraryPick) => void;
  onOpenInDiscover: (pick: LibraryPick) => void;
  onMenu: (at: { x: number; y: number }, pick: LibraryPick) => void;
  onOpenAuthor: (name: string, doi?: string) => void;
}

/**
 * A discovery pick opened from the library: the discovery pane, in the
 * library's detail column, under the library pane's chrome — previous and
 * next walk picks and papers as one list, the breadcrumb says where it came
 * from, and the primary action names the shelf it would be filed on.
 */
export default function LibraryPickPane({ pick, docked, queued, nav, onClose, onImported, onDismiss, onOpenInDiscover, onMenu, onOpenAuthor }: Props) {
  const { enrich, fetchEnrichment, loading, error } = usePaperEnrichment(pick.doi);
  const shelf = pickShelfLabel(pick.collection);

  const work: DiscoverWork = useMemo(() => {
    const base: DiscoverWork = {
      doi: pick.doi,
      title: pick.title,
      authors: splitAuthors(pick.authors),
      year: parseInt(pick.pub_year, 10) || 0,
      venue: pick.venue,
      type: "",
      ...(pick.cited_by >= 0 ? { cited_by_count: pick.cited_by } : {}),
    };
    const e = enrich[base.doi.toLowerCase()]?.data;
    if (!e) return base;
    // The pick's own count stays: it is the one its "Widely cited" signal
    // was made from, so the pane does not show a second number for it.
    return {
      ...base,
      ...e,
      title: base.title.trim() || e.title || base.title,
      cited_by_count: base.cited_by_count ?? e.cited_by_count,
    };
  }, [pick, enrich]);

  const toolbar = (
    <>
      <button type="button" className="doc-pane-toolbar-btn" onClick={() => onOpenInDiscover(pick)} title={`Open ${shelf}'s feed in Discover`}>
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10" /><polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" /></svg>
        <span className="doc-pane-toolbar-btn__label">Discover</span>
      </button>
      <button
        type="button"
        className="doc-pane-toolbar-btn doc-pane-toolbar-btn--overflow"
        title="More actions"
        aria-label="More actions"
        aria-haspopup="menu"
        data-pick-menu-trigger
        onClick={(e) => {
          const r = e.currentTarget.getBoundingClientRect();
          onMenu({ x: r.right - 200, y: r.bottom + 4 }, pick);
        }}
      >
        <svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="5" cy="12" r="1.6" /><circle cx="12" cy="12" r="1.6" /><circle cx="19" cy="12" r="1.6" /></svg>
      </button>
    </>
  );

  return (
    <DiscoverDetailPane
      key={pick.doi}
      work={work}
      collection={pick.collection}
      inLibrary={false}
      imported={queued}
      onImported={() => onImported(pick)}
      onHide={() => onDismiss(pick)}
      onChangeAuthor={onOpenAuthor}
      onClose={onClose}
      enrichLoading={loading}
      enrichError={error}
      onRetryEnrich={() => fetchEnrichment(pick.doi)}
      docked={docked}
      nav={nav}
      breadcrumb={["Library", "Picks for you", shelf]}
      toolbar={toolbar}
      importLabel={`Add to ${shelf}`}
      tone="pick"
    />
  );
}
