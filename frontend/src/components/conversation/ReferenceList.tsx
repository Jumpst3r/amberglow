import { useCallback, useId, useState } from "react";
import type { Source, CitationItem, ActivePdf } from "../../types/conversation";
import ExternalPaperActions from "./ExternalPaperActions";
import RichText from "../RichText";
import { citationPage } from "../../utils/citationHelpers";

interface ReferenceListProps {
  citedItems: CitationItem[];
  sources: Source[];
  activePdf: ActivePdf | null;
  onOpenPdf: (docId: string, page: number, highlightText: string) => void;
  readOnly?: boolean;
}

function CopyIcon() {
  return (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="9" y="9" width="13" height="13" rx="2" ry="2" />
      <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
    </svg>
  );
}

function CheckIcon() {
  return (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="20 6 9 17 4 12" />
    </svg>
  );
}

/**
 * The passages an answer cites, grouped under the paper they come from.
 *
 * Open by default in the app: the citations are what the answer stands on,
 * and a list of paper titles is the quickest way to see what it was built
 * from. Each row shows its quote on one line; expanding it lets the same line
 * run to its full length in place, rather than repeating the quote in a
 * second box.
 *
 * A shared conversation (`readOnly`) starts with the list closed. Its quotes
 * are shown in full, so open it is a wall of text after the answer, and a
 * reader there checks a claim through its citation number, not the list.
 */
export default function ReferenceList({
  citedItems,
  sources,
  activePdf,
  onOpenPdf,
  readOnly = false,
}: ReferenceListProps) {
  const [expanded, setExpanded] = useState<Set<number>>(new Set());
  const [open, setOpen] = useState(!readOnly);
  const [copiedNum, setCopiedNum] = useState<number | null>(null);
  // "Add all": raised once to start every outside paper's own add button.
  const [addAll, setAddAll] = useState(0);
  // After "Add all", the papers with no PDF the server can fetch wait for
  // "Add without PDF"; "Add the rest without PDF" does that for all of them.
  const [waiting, setWaiting] = useState<Set<string>>(new Set());
  const [addRest, setAddRest] = useState(0);
  const onNeedsChoice = useCallback((doi: string, isWaiting: boolean) => {
    setWaiting((prev) => {
      if (prev.has(doi) === isWaiting) return prev;
      const next = new Set(prev);
      if (isWaiting) next.add(doi); else next.delete(doi);
      return next;
    });
  }, []);
  const listId = useId();

  // Grouped by paper, but each row keeps its own passage: two quotes from one
  // paper are usually from different passages, on different pages, and a row
  // shows and opens the page its own quote is on (citationPage), the same
  // page its citation mark's preview names. The group's source only labels
  // the paper.
  const groups = new Map<string, { source: Source; items: { item: CitationItem; source: Source; page: number }[] }>();
  for (const item of citedItems) {
    const source = sources[item.sourceIndex - 1];
    if (!source) continue;
    if (!groups.has(source.doc_id)) groups.set(source.doc_id, { source, items: [] });
    groups.get(source.doc_id)!.items.push({ item, source, page: citationPage(source, item.page) });
  }
  const shownCount = [...groups.values()].reduce((n, g) => n + g.items.length, 0);
  if (shownCount === 0) return null;

  const withQuotes = citedItems.filter((i) => i.verbatimQuote.trim());
  // The outside papers, in list order, for "Add all" (each adds through its
  // own button, which then shows how its add went).
  const outsideOrder = [...groups.values()].filter((g) => g.source.external).map((g) => g.source.doc_id);
  const allExpanded = withQuotes.length > 0 && withQuotes.every((i) => expanded.has(i.displayNum));
  const toggleAll = () => {
    setExpanded(allExpanded ? new Set() : new Set(withQuotes.map((i) => i.displayNum)));
  };

  return (
    <section className={`reference-list${readOnly ? " reference-list--read-only" : ""}`} aria-label="References">
      <div className="reference-header">
        <button
          type="button"
          className={`reference-toggle${open ? " reference-toggle--open" : ""}`}
          onClick={() => setOpen((v) => !v)}
          aria-expanded={open}
          aria-controls={listId}
        >
          <svg className="reference-chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <polyline points="9 18 15 12 9 6" />
          </svg>
          References <span className="reference-count">{shownCount}</span>
        </button>
        {/* Once pressed it goes: each paper's own button shows how its add went. */}
        {!readOnly && open && outsideOrder.length > 1 && addAll === 0 && (
          <button
            type="button"
            className="reference-add-all"
            onClick={() => setAddAll(1)}
            title="Add every paper below that is not in your library yet. Each is fetched with its open-access PDF where there is one."
          >
            Add all {outsideOrder.length} to library
          </button>
        )}
        {!readOnly && open && addAll > 0 && addRest === 0 && waiting.size > 0 && (
          <button
            type="button"
            className="reference-add-all"
            onClick={() => setAddRest(1)}
            title="These have no open-access PDF Amberglow can download. Add them with their details now and attach a PDF later."
          >
            Add the other {waiting.size} without PDF
          </button>
        )}
        {!readOnly && open && withQuotes.length > 1 && (
          <button type="button" className="reference-expand-all" onClick={toggleAll}>
            {allExpanded ? "Collapse quotes" : "Expand quotes"}
          </button>
        )}
      </div>

      {/* Closed, the rows are clipped, not removed (the wrapper animates its
          height): inert keeps them out of the tab order and the reading order. */}
      <div id={listId} className={`reference-items-wrapper${open ? " reference-items-wrapper--open" : ""}`} inert={!open}>
        <div className="reference-items-inner">
          {[...groups.entries()].map(([docKey, { source: paper, items }]) => (
            <div key={docKey} className="reference-group">
              <div className="reference-group__label" title={paper.description || paper.file_name}>
                <span className="reference-group__title">{paper.description || paper.file_name}</span>
                {paper.authors && <span className="reference-group__authors">{paper.authors}</span>}
                {paper.external && (
                  <ExternalPaperActions
                    source={paper}
                    readOnly={readOnly}
                    addAll={addAll}
                    addAllDelayMs={Math.max(0, outsideOrder.indexOf(paper.doc_id)) * 400}
                    addRestWithoutPdf={addRest}
                    onNeedsChoice={onNeedsChoice}
                  />
                )}
              </div>
              {items.map(({ item, source, page }) => {
                const quote = item.verbatimQuote.trim();
                const isExpanded = readOnly || expanded.has(item.displayNum);
                const isActive =
                  activePdf?.docId === source.doc_id &&
                  activePdf?.page === page &&
                  activePdf?.highlightText === item.verbatimQuote;
                const meta = [source.version, source.figure?.label, source.external ? "abstract" : `p. ${page}`].filter(Boolean).join(" · ");
                const openPdf = () => onOpenPdf(source.doc_id, page, item.verbatimQuote);
                const toggle = (e: React.MouseEvent) => {
                  e.stopPropagation();
                  setExpanded((prev) => {
                    const next = new Set(prev);
                    if (next.has(item.displayNum)) next.delete(item.displayNum);
                    else next.add(item.displayNum);
                    return next;
                  });
                };
                const copy = (e: React.MouseEvent) => {
                  e.stopPropagation();
                  void navigator.clipboard?.writeText(quote).then(() => {
                    setCopiedNum(item.displayNum);
                    window.setTimeout(() => setCopiedNum(null), 1600);
                  });
                };
                return (
                  <div
                    key={item.displayNum}
                    className={`reference-item${isActive ? " reference-item--active" : ""}${isExpanded ? " reference-item--expanded" : ""}`}
                    onClick={openPdf}
                    onKeyDown={(e) => {
                      if (e.target !== e.currentTarget) return;
                      if (e.key === "Enter" || e.key === " ") { e.preventDefault(); openPdf(); }
                    }}
                    role="button"
                    tabIndex={0}
                    aria-label={source.external
                      ? `Open reference ${item.displayNum}: ${source.description || source.file_name}, the paper's page (not in your library)`
                      : `Open reference ${item.displayNum}: ${source.description || source.file_name}, page ${page}`}
                  >
                    <span className="reference-number" aria-hidden="true">{item.displayNum}</span>
                    <div className="reference-body">
                      {quote ? (
                        <p className={`reference-quote${isExpanded ? " reference-quote--open" : ""}`}>“<RichText text={quote} mode="math" />”</p>
                      ) : (
                        <p className="reference-quote reference-quote--none">Cited passage</p>
                      )}
                    </div>
                    <span className="reference-meta">{meta}</span>
                    {!readOnly && quote && (
                      <div className="reference-actions">
                        {isExpanded && (
                          <button type="button" className="reference-icon-btn" onClick={copy} aria-label="Copy quote" title="Copy quote">
                            {copiedNum === item.displayNum ? <CheckIcon /> : <CopyIcon />}
                          </button>
                        )}
                        <button
                          type="button"
                          className={`reference-icon-btn reference-expand${isExpanded ? " reference-expand--open" : ""}`}
                          onClick={toggle}
                          aria-expanded={isExpanded}
                          aria-label={isExpanded ? "Collapse quote" : "Show full quote"}
                          title={isExpanded ? "Collapse quote" : "Show full quote"}
                        >
                          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                            <polyline points="6 9 12 15 18 9" />
                          </svg>
                        </button>
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          ))}
        </div>
      </div>
    </section>
  );
}
