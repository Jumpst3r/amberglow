import { Fragment, useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { useMobileSheet } from "../../hooks/useMobileSheet";
import { useSheetPaging } from "../../hooks/useSheetPaging";
import AuthorLinks from "./AuthorLinks";
import { UnpaywallImportButton } from "./discoveryPrimitives";
import { collectionLabel, type DiscoverySeed } from "../../lib/discovery";
import { NO_PDF_HINT, QUEUED_HINT } from "../../lib/discoveredImport";
import DocPaneNavbar, { type PaneNav } from "./DocPaneNavbar";

/** A discovered (not-yet-imported) paper, as returned by the author-discovery
 *  endpoint and enriched with OpenAlex metadata. */
export interface DiscoverWork {
  doi: string;
  title: string;
  authors: string[];
  year: number;
  venue: string;
  type: string;
  abstract?: string;
  cited_by_count?: number;
  topics?: string[];
  oa_url?: string;
}

interface Props {
  work: DiscoverWork;
  /** The papers in the chosen collection that this work cites: the overlap
   *  that surfaced it in discovery. Empty when none are known. */
  overlap?: DiscoverySeed[];
  /** How the work is tied to those papers ("Builds on", "Cited by", ...):
   *  discovery lanes tie a paper to the collection in different directions. */
  overlapHeading?: string;
  /** The collection those papers belong to, named so the overlap list says
   *  where it is drawn from — and the shelf an import from this pane is filed
   *  on, since a paper recommended for a collection belongs in it. Omitted by
   *  surfaces with no collection scope. */
  collection?: string;
  /** The assistant's one-line case for recommending this paper, when it made one. */
  reason?: string;
  /** Factual ranking signals, shown whether or not a reason exists. */
  signals?: string[];
  /** How close the work is to the collection's subject, from its abstract's
   *  vector: a 0–1 position within the feed and a phrase for it. */
  similarity?: { value: number; label: string } | null;
  inLibrary: boolean;
  imported: boolean;
  onImported: (doi: string, opts?: { withoutPdf?: boolean }) => void;
  /** Take this paper off the collection's feed. Omitted where there is no
   *  feed to take it off — author lookup shows anyone's work, not a list the
   *  reader is being asked to decide about. */
  onHide?: () => void;
  onChangeAuthor: (name: string, doi?: string) => void;
  onClose: () => void;
  /** OpenAlex metadata (abstract, citations, topics) is loading for this paper. */
  enrichLoading?: boolean;
  /** OpenAlex metadata failed to load (and none is cached). */
  enrichError?: boolean;
  /** Retry the OpenAlex metadata fetch after a failure. */
  onRetryEnrich?: () => void;
  /** Inline column in the split (no backdrop) vs. a fixed slide-over drawer. */
  docked: boolean;
  /** Where this paper sits in the list it was opened from, and the way to its
   *  neighbours. With it the pane wears the library pane's own top strip —
   *  previous, next, "3 of 37", close — because reading down a list is the
   *  same act on both shelves. Without it the close button shares the
   *  title's row, as it always has. */
  nav?: DiscoverPaneNav;
  /** Where the pane was opened from, set as the library pane sets its own
   *  ("Library › Picks for you › Robustness"). Omitted on the Discover page,
   *  where the workspace's own header already says it. */
  breadcrumb?: string[];
  /** Extra verbs for the pane's top strip, beside close. */
  toolbar?: ReactNode;
  /** Label for the primary import action, when the surface has a better one
   *  than the button's default. */
  importLabel?: string;
  /** "pick": opened from the library's strip of discovery picks, so the pane
   *  wears discovery's teal where the library pane wears its amber. */
  tone?: "pick";
}

export type DiscoverPaneNav = PaneNav;

/**
 * What kind of work this is, when that is worth a reader's attention.
 *
 * Crossref and OpenAlex type names arrive hyphenated, and most of what
 * discovery surfaces is a journal or conference paper — saying so tells the
 * reader what they already assumed. A preprint, a chapter, a thesis or a
 * dataset changes how the work should be read and cited, so those are said, in
 * the words a reader would use rather than the schema's.
 */
const ASSUMED_TYPES = new Set(["journal-article", "proceedings-article", "article", "paper", ""]);

const TYPE_WORDS: Record<string, string> = {
  "posted-content": "preprint",
  preprint: "preprint",
  "book-chapter": "book chapter",
  "reference-entry": "reference entry",
  "peer-review": "peer review",
  dissertation: "thesis",
};

function notableType(t: string): string | null {
  const key = (t || "").toLowerCase();
  if (ASSUMED_TYPES.has(key)) return null;
  return TYPE_WORDS[key] ?? key.replace(/[-_]/g, " ");
}

/**
 * One discovered paper, presented as the decision it actually is: add this to
 * the library, or move on.
 *
 * That decision drives the order. What the paper is (title, byline, reference
 * line) comes first, because nothing else matters if the reader doesn't
 * recognise it. The action comes second and never scrolls away, so a reader who
 * has decided halfway down the abstract doesn't have to scroll back up to act.
 * Then the case for the paper — the assistant's sentence, the reader's own
 * papers it builds on, the ranking's factual signals — and only then the
 * abstract and OpenAlex's topic labels, which are reference material rather
 * than argument.
 *
 * It shares the library pane's shell (positioning, gutter, scroll behaviour)
 * and none of its chrome: a discovered paper has no tags, no collection, no
 * notes and nothing to edit, so the badge row that carries all of that in the
 * library pane is a reference line here instead.
 *
 * On a phone it is a sheet, and the library's sheet: it comes up over the
 * feed, a swipe down throws it away, and the whole paper is one scrolling
 * column — title, byline and all — rather than a fixed block of identity with
 * the abstract reading through a slot underneath it. The pane was not
 * scrollable there at all: the shell clips, and the desktop shape gave the
 * scroll to a body that the sheet had already told to flow. The one thing
 * that does not scroll away is the decision, which sits on the bottom edge
 * where a thumb already is.
 */
export default function DiscoverDetailPane({ work, overlap, overlapHeading = "Builds on", collection, reason, signals, similarity, inLibrary, imported, onImported, onHide, onChangeAuthor, onClose, enrichLoading, enrichError, onRetryEnrich, docked, nav, breadcrumb, toolbar, importLabel, tone }: Props) {
  const title = work.title?.trim() || "Untitled paper";
  const authorsStr = work.authors ? work.authors.join(", ") : "";
  const cites = work.cited_by_count ?? 0;
  const seeds = overlap ?? [];
  const topics = work.topics ?? [];
  const facts = signals ?? [];
  const type = notableType(work.type);
  const bibFacts: ReactNode[] = [];
  if (work.year > 0) bibFacts.push(String(work.year));
  if (type) bibFacts.push(type);
  if (cites > 0) {
    bibFacts.push(
      <span className="discover-detail-cited" title="Citation count from OpenAlex">
        Cited by {cites.toLocaleString()}
      </span>,
    );
  }
  const hasCase = !!reason || seeds.length > 0 || facts.length > 0 || !!similarity;
  const paneRef = useRef<HTMLElement | null>(null);

  // A sheet on a phone: pushing it down is how the phone closes things, and a
  // sheet that ignores the gesture reads as a web page. Never while docked —
  // that is the split's second column, not a layer over anything. Focus is
  // left alone, as it is in the library's own sheet: trapping it here and not
  // there would be two behaviours for one shape.
  const { ref: sheetRef, isPhone } = useMobileSheet({ onClose, active: !docked, trapFocus: false });
  const setPane = useCallback((node: HTMLElement | null) => {
    paneRef.current = node;
    sheetRef(node);
  }, [sheetRef]);
  const asSheet = isPhone && !docked;

  // On a phone the sheet pages sideways through the list it came from: the
  // position is in its bar, and the steps are a swipe rather than two arrows
  // at the top of the screen. The next paper's head slides in from the side
  // it was swiped from, so the turn reads as one.
  const [swap, setSwap] = useState<"left" | "right" | null>(null);
  // Papers added as a reference with no PDF this visit: they are in the
  // library already, not queued, and the badge says so.
  const [addedWithoutPdf, setAddedWithoutPdf] = useState<ReadonlySet<string>>(() => new Set());
  const handleImported = useCallback((doi: string, opts?: { withoutPdf?: boolean }) => {
    if (opts?.withoutPdf) setAddedWithoutPdf((prev) => new Set([...prev, doi.toLowerCase()]));
    onImported(doi, opts);
  }, [onImported]);
  const importedWithoutPdf = !!work.doi && addedWithoutPdf.has(work.doi.toLowerCase());
  const canPrev = !!nav?.onPrev && nav.index > 1;
  const canNext = !!nav?.onNext && nav.index < nav.total;
  useSheetPaging(paneRef, {
    enabled: asSheet && !!nav,
    onPrev: canPrev ? () => { setSwap("left"); nav?.onPrev?.(); } : undefined,
    onNext: canNext ? () => { setSwap("right"); nav?.onNext?.(); } : undefined,
  });

  // Escape closes the pane, matching the library detail pane. Ignore it while a
  // text field is focused so it just blurs there.
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      const t = e.target;
      if (t instanceof HTMLInputElement || t instanceof HTMLTextAreaElement) return;
      onClose();
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [onClose]);

  // A docked pane used to close on any press outside it. That made choosing
  // the next paper two events: the press closed the pane, the click that
  // followed opened it again, and the column blinked through its empty state
  // in between. The list beside a docked pane is how you change what it
  // shows, not a backdrop, so the pane stays put and only its contents turn.

  // A different paper starts at its own top. The pane is one element across
  // papers, so without this the next abstract would open scrolled to wherever
  // the last one was left.
  useEffect(() => {
    const pane = paneRef.current;
    if (!pane) return;
    for (const el of pane.querySelectorAll<HTMLElement>(".doc-summary-pane__paper, .doc-summary-pane-body")) {
      el.scrollTop = 0;
    }
  }, [work.doi]);

  // The decision. On a cursor it is held above the scroll so a reader who has
  // decided halfway down the abstract does not have to scroll back up to act;
  // on a phone it is the sheet's bottom edge, for the same reason and in the
  // place a thumb is already resting.
  const actionBar = (work.doi || inLibrary || imported) ? (
    <div className={`discover-detail-actions${asSheet ? " discover-detail-actions--bar" : ""}`}>
      {inLibrary ? (
        <span className="discover-import-badge discover-import-badge--dup">In your library</span>
      ) : imported && importedWithoutPdf ? (
        <span
          className="discover-import-badge discover-import-badge--done"
          title={NO_PDF_HINT}
        >
          {collection ? `Added to ${collectionLabel(collection)}, no PDF` : "Added without PDF"}
        </span>
      ) : imported ? (
        <span
          className="discover-import-badge discover-import-badge--done"
          title={collection
            ? `Queued for import into ${collectionLabel(collection)}`
            : QUEUED_HINT}
        >
          {collection ? `Queued for ${collectionLabel(collection)}` : "Import queued"}
        </span>
      ) : work.doi ? (
        <UnpaywallImportButton
          doi={work.doi}
          title={title}
          authors={authorsStr}
          year={work.year ? String(work.year) : undefined}
          /* The paper is filed on the shelf whose feed found it. "" is
             the unfiled bucket and author lookup passes nothing at all,
             so both leave the import unfiled — there is no collection
             either of them could claim. */
          collection={collection}
          onImported={handleImported}
          label={importLabel}
          prominent
        />
      ) : null}

      {/* The decision has two answers, and only one of them was on the
          page. A reader who has read the abstract and decided against
          the paper had nothing to do with that conclusion but close the
          pane and meet the same paper next week. */}
      {onHide && !inLibrary && !imported && (
        <button type="button" className="discover-detail-dismiss" onClick={onHide}>
          Not relevant
        </button>
      )}

    </div>
  ) : null;

  return (
    <>
      {!docked && <div className="doc-summary-backdrop" onClick={onClose} aria-label="Close paper details" />}
      <aside ref={setPane} className={`doc-summary-pane discover-detail-pane${docked ? " doc-summary-pane--docked" : " doc-summary-pane--drop"}${asSheet ? " discover-detail-pane--sheet" : ""}${tone === "pick" ? " discover-detail-pane--pick" : ""}`} aria-label="Paper details">
        {/* The sheet's handle. It has to be a real element for the gesture to
            find, and the sheet's top band belongs to it and nothing else. */}
        {asSheet && <div className="doc-sheet-grab" data-sheet-handle aria-hidden="true" />}

        {/* One scroller for the whole paper, which is what the phone sheet
            needs and what the docked column is happy with: there the body
            inside it keeps its own scroll, as the library pane's does. */}
        <DocPaneNavbar
          nav={nav}
          actions={toolbar ? <div className="doc-pane-toolbar">{toolbar}</div> : undefined}
          onClose={onClose}
        />

        <div className="doc-summary-pane__paper">
        {/* Head: the paper, set the way a reference is — title, byline, then
            venue and year on one line. The close button shares the title's row
            rather than owning one of its own. */}
        <div
          key={asSheet ? work.doi : undefined}
          className={`doc-summary-pane-header discover-detail-head${asSheet && swap ? ` doc-summary-pane-header--from-${swap}` : ""}`}
        >
          {breadcrumb && breadcrumb.length > 0 && (
            <div className="doc-pane-breadcrumb">
              {breadcrumb.map((part, i) => (
                <Fragment key={`${i}-${part}`}>
                  {i > 0 && <span className="doc-pane-breadcrumb__sep">&rsaquo;</span>}
                  <span className={i === 0 ? "doc-pane-breadcrumb__root" : undefined}>{part}</span>
                </Fragment>
              ))}
            </div>
          )}

          <div className="doc-pane-head__row">
            <h2 className="doc-pane-edit-title discover-detail-title">{title}</h2>
          </div>

          {authorsStr && (
            <div className="doc-pane-edit-authors discover-detail-authors">
              <AuthorLinks authors={authorsStr} doi={work.doi} max={12} onAuthorClick={onChangeAuthor} />
            </div>
          )}

          {/* The library pane's reference lines: the venue under the byline,
              then the facts as running text, closed on the right by the
              places the paper lives online. */}
          <div className="doc-pane-factline">
            {work.venue && <cite className="doc-pane-venue" title={work.venue}>{work.venue}</cite>}
            {(bibFacts.length > 0 || work.doi || work.oa_url) && (
              <div className="doc-pane-facts">
                {bibFacts.map((f, i) => (
                  <span className="doc-pane-facts__item" key={i}>
                    {i > 0 && <span className="doc-pane-facts__sep" aria-hidden="true">·</span>}
                    {f}
                  </span>
                ))}
                {(work.doi || work.oa_url) && (
                  <div className="doc-pane-meta-links doc-pane-facts__links">
                    {work.doi && (
                      <a className="doc-pane-meta-badge doc-pane-meta-badge--link" href={`https://doi.org/${work.doi}`} target="_blank" rel="noopener noreferrer" title={work.doi}>DOI</a>
                    )}
                    {work.oa_url && (
                      <a className="doc-pane-meta-badge doc-pane-meta-badge--link" href={work.oa_url} target="_blank" rel="noopener noreferrer" title="Open-access full text (OpenAlex)">Full text</a>
                    )}
                  </div>
                )}
              </div>
            )}
          </div>
        </div>

        {!asSheet && actionBar}

        <div className="doc-summary-pane-body discover-detail-body">
          {/* The case for the paper, strongest first: the assistant's sentence,
              then the reader's own papers this one builds on — named, because
              a count is a fact and a title is a reason — then the factual
              signals the deterministic ranking used. */}
          {hasCase && (
            <section className="discover-detail-case">
              <h3 className="discover-detail-label">Why this is here</h3>

              {reason && <p className="discover-detail-reason">{reason}</p>}

              {seeds.length > 0 && (
                <div className="discover-detail-overlap">
                  <p className="discover-detail-overlap__label">
                    {overlapHeading} {seeds.length} paper{seeds.length === 1 ? "" : "s"} in{" "}
                    {collection === undefined ? "your library" : collectionLabel(collection)}
                  </p>
                  <ul className="discover-detail-overlap__list">
                    {seeds.map((s, i) => (
                      <li key={`${s.doc_id}-${i}`} className="discover-detail-overlap__item">
                        {s.title?.trim() || "Untitled paper"}
                      </li>
                    ))}
                  </ul>
                </div>
              )}

              {similarity && (
                <div className="discover-similarity" title="Measured from the paper's abstract against this collection's papers">
                  <span className="discover-similarity__label">Subject match</span>
                  <span
                    className="discover-similarity__meter"
                    role="meter"
                    aria-valuemin={0}
                    aria-valuemax={100}
                    aria-valuenow={Math.round(similarity.value * 100)}
                    aria-label="Similarity to this collection's subject"
                  >
                    <span className="discover-similarity__fill" style={{ width: `${Math.max(4, similarity.value * 100)}%` }} />
                  </span>
                  <span className="discover-similarity__text">{similarity.label}</span>
                </div>
              )}

              {facts.length > 0 && (
                <div className="discover-signals">
                  {facts.map((s) => (
                    <span key={s} className="discover-signal">{s}</span>
                  ))}
                </div>
              )}
            </section>
          )}

          <section className="discover-detail-section">
            <h3 className="discover-detail-label">Abstract</h3>
            {enrichLoading ? (
              <div className="discover-detail-abstract-loading" aria-busy="true" aria-label="Loading abstract">
                <span className="skeleton-line" />
                <span className="skeleton-line" />
                <span className="skeleton-line skeleton-line--90" />
                <span className="skeleton-line skeleton-line--60" />
              </div>
            ) : enrichError ? (
              <p className="discover-detail-prose discover-detail-noabstract">
                OpenAlex didn't answer for this paper.{" "}
                {onRetryEnrich && (
                  <button type="button" className="discover-detail-retry" onClick={onRetryEnrich}>Try again</button>
                )}
              </p>
            ) : work.abstract ? (
              <p className="discover-detail-prose">{work.abstract}</p>
            ) : (
              <p className="discover-detail-prose discover-detail-noabstract">OpenAlex has no abstract for this paper.</p>
            )}
          </section>

          {topics.length > 0 && (
            <section className="discover-detail-section">
              <h3 className="discover-detail-label">Topics</h3>
              <div className="discover-detail-topics">
                {topics.map((t) => (
                  <span key={t} className="discover-detail-topic">{t}</span>
                ))}
              </div>
            </section>
          )}

          <p className="discover-detail-source">
            {enrichLoading ? "Loading metadata from OpenAlex…" : "Metadata from OpenAlex"}
          </p>
        </div>
        </div>{/* .doc-summary-pane__paper */}

        {/* The sheet's one fixed row: everything about the paper scrolls away,
            the decision does not. */}
        {asSheet && actionBar}
      </aside>
    </>
  );
}
