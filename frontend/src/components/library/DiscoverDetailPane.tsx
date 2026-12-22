import { Fragment, useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { useMobileSheet } from "../../hooks/useMobileSheet";
import { useSheetPaging } from "../../hooks/useSheetPaging";
import AuthorLinks from "./AuthorLinks";
import { UnpaywallImportButton } from "./discoveryPrimitives";
import { collectionLabel, type DiscoverySeed } from "../../lib/discovery";
import { NO_PDF_HINT } from "../../lib/discoveredImport";
import DocPaneNavbar, { type PaneNav } from "./DocPaneNavbar";
import RichText from "../RichText";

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
  /** The collection those papers belong to, named in the overlap list, and
   *  where an import from this pane is filed. Omitted by surfaces with no
   *  collection scope. */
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
   *  feed (author lookup). */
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
   *  neighbours, shown in the library pane's top strip (previous, next,
   *  "3 of 37", close). */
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

type DiscoverPaneNav = PaneNav;

/**
 * What kind of work this is, when it is not the assumed journal or conference
 * paper: Crossref/OpenAlex type names, in a reader's words.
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
 * One discovered paper, laid out around the decision: add it, or move on.
 *
 * Order: what the paper is (title, byline, reference line); the action, which
 * never scrolls away; the case for it (the assistant's reason, the library
 * papers it builds on, ranking signals); then the abstract and topics.
 *
 * It shares the library pane's shell but none of its chrome (no tags, notes
 * or editing). On a phone it is a swipe-dismissable sheet whose whole content
 * scrolls as one column, with the action bar pinned to the bottom edge.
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

  // A swipe-dismissable sheet on a phone, never while docked (then it is the
  // split's second column). Focus is not trapped, matching the library's sheet.
  const { ref: sheetRef, isPhone } = useMobileSheet({ onClose, active: !docked, trapFocus: false });
  const setPane = useCallback((node: HTMLElement | null) => {
    paneRef.current = node;
    sheetRef(node);
  }, [sheetRef]);
  const asSheet = isPhone && !docked;

  // On a phone the sheet pages sideways through its list by swipe; the next
  // paper's head slides in from the side it was swiped from.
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

  // A docked pane deliberately does not close on a press outside it: the list
  // beside it is how the reader picks the next paper, and closing first would
  // blink the column through its empty state.

  // A different paper starts at its own top: the pane element is reused across
  // papers.
  useEffect(() => {
    const pane = paneRef.current;
    if (!pane) return;
    for (const el of pane.querySelectorAll<HTMLElement>(".doc-summary-pane__paper, .doc-summary-pane-body")) {
      el.scrollTop = 0;
    }
  }, [work.doi]);

  // The decision: above the scrolling body on desktop, the sheet's bottom
  // edge on a phone.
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
        <span className="discover-import-badge discover-import-badge--done">
          {collection ? `Being added to ${collectionLabel(collection)}` : "Being added to your library"}
        </span>
      ) : work.doi ? (
        <UnpaywallImportButton
          doi={work.doi}
          title={title}
          authors={authorsStr}
          year={work.year ? String(work.year) : undefined}
          /* Filed in the collection whose feed found it; "" (unfiled) and
             undefined (author lookup) both leave the import unfiled. */
          collection={collection}
          onImported={handleImported}
          label={importLabel}
          prominent
        />
      ) : null}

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
        {/* The sheet's handle: a real element for the swipe gesture to find. */}
        {asSheet && <div className="doc-sheet-grab" data-sheet-handle aria-hidden="true" />}

        <DocPaneNavbar
          nav={nav}
          actions={toolbar ? <div className="doc-pane-toolbar">{toolbar}</div> : undefined}
          onClose={onClose}
        />

        <div className="doc-summary-pane__paper">
        {/* Head: title, byline, then venue and facts, set like a reference. */}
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
          {/* The case for the paper, strongest first: the assistant's reason,
              the library papers it builds on (by title), then the ranking's
              factual signals. */}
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
                        {/* Each is one of the reader's own papers: open it. */}
                        {s.doc_id ? (
                          <Link
                            className="discover-detail-overlap__link"
                            to={`/library/doc/${encodeURIComponent(s.doc_id)}`}
                            title="Open this paper in your library"
                          >
                            {s.title?.trim() || "Untitled paper"}
                          </Link>
                        ) : (
                          s.title?.trim() || "Untitled paper"
                        )}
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
              <p className="discover-detail-prose"><RichText text={work.abstract} mode="math" /></p>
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

        {asSheet && actionBar}
      </aside>
    </>
  );
}
