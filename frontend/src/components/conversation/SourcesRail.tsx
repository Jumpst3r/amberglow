import { useEffect, useState, type RefObject } from "react";
import type { ActivePdf, CitationItem, Source } from "../../types/conversation";

export interface RailTurn {
  /** The follow-up's question; null for the first answer. */
  question: string | null;
  sources: Source[];
  citedItems: CitationItem[];
}

interface Paper {
  source: Source;
  items: CitationItem[];
}

/** Each cited paper once, in the order the answer first cites it. */
function papersOf(turn: RailTurn): Paper[] {
  const byDoc = new Map<string, Paper>();
  for (const item of turn.citedItems) {
    const source = turn.sources[item.sourceIndex - 1];
    if (!source) continue;
    const paper = byDoc.get(source.doc_id) ?? { source, items: [] };
    paper.items.push(item);
    byDoc.set(source.doc_id, paper);
  }
  return [...byDoc.values()];
}

/** Which answer a citation mark belongs to: 0 for the first, then each follow-up. */
function turnOf(mark: Element, root: HTMLElement): number {
  const section = mark.closest(".followup-section");
  if (!section) return 0;
  return [...root.querySelectorAll(".followup-section")].indexOf(section) + 1;
}

/**
 * The papers an answer cites, in the source rail until one is opened there.
 * Each paper with the numbers that cite it: the paper opens its first cited
 * passage, a number opens that one. A citation hovered in the answer lights
 * its paper here, and a paper hovered here lights its marks in the answer.
 */
export default function SourcesRail({ turns, activePdf, onOpen, rootRef }: {
  turns: RailTurn[];
  activePdf: ActivePdf | null;
  onOpen: (docId: string, page: number, quote: string) => void;
  /** The answer column, whose citation marks this follows. */
  rootRef: RefObject<HTMLElement | null>;
}) {
  // The citation under the pointer in the answer, as "turn:number".
  const [hot, setHot] = useState<string | null>(null);

  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    const over = (e: MouseEvent) => {
      const mark = (e.target as Element).closest?.(".citation-ref");
      setHot(mark instanceof HTMLElement && mark.dataset.num ? `${turnOf(mark, root)}:${mark.dataset.num}` : null);
    };
    const leave = () => setHot(null);
    root.addEventListener("mouseover", over);
    root.addEventListener("mouseleave", leave);
    return () => { root.removeEventListener("mouseover", over); root.removeEventListener("mouseleave", leave); };
  }, [rootRef]);

  // A paper hovered here: its marks in that answer.
  const light = (turn: number, nums: number[] | null) => {
    const root = rootRef.current;
    if (!root) return;
    root.querySelectorAll(".citation-ref--hot").forEach((el) => el.classList.remove("citation-ref--hot"));
    if (!nums) return;
    for (const mark of root.querySelectorAll<HTMLElement>(".citation-ref[data-num]")) {
      if (turnOf(mark, root) === turn && nums.includes(Number(mark.dataset.num))) mark.classList.add("citation-ref--hot");
    }
  };

  const shown = turns.map((t, i) => ({ ...t, index: i, papers: papersOf(t) })).filter((t) => t.papers.length > 0);
  const count = new Set(shown.flatMap((t) => t.papers.map((p) => p.source.doc_id))).size;
  if (count === 0) return null;

  return (
    <section className="sources-rail" aria-label="Sources">
      <header className="sources-rail__head">
        <h2>Sources</h2>
        <span>{count} {count === 1 ? "paper" : "papers"}</span>
      </header>
      <div className="sources-rail__body">
        {shown.map((turn) => (
          <div key={turn.index} className="sources-rail__turn">
            {shown.length > 1 && (
              <p className="sources-rail__question" title={turn.question ?? undefined}>
                {turn.question ?? "First answer"}
              </p>
            )}
            <ul className="sources-rail__list">
              {turn.papers.map(({ source, items }) => {
                const first = items[0];
                const title = source.description || source.file_name;
                const isOpen = activePdf?.docId === source.doc_id;
                const isHot = !!hot && items.some((it) => hot === `${turn.index}:${it.displayNum}`);
                const open = (it: CitationItem) => {
                  const src = turn.sources[it.sourceIndex - 1] ?? source;
                  onOpen(src.doc_id, src.page, it.verbatimQuote);
                };
                return (
                  <li
                    key={source.doc_id}
                    className={`source-card${isOpen ? " is-open" : ""}${isHot ? " is-hot" : ""}`}
                    onMouseEnter={() => light(turn.index, items.map((it) => it.displayNum))}
                    onMouseLeave={() => light(turn.index, null)}
                  >
                    <button
                      type="button"
                      className="source-card__open"
                      onClick={() => open(first)}
                      aria-label={source.external ? `${title}, the paper's page (not in your library)` : `Open ${title} at the first cited passage`}
                    >
                      <span className="source-card__title">{title}</span>
                      {(source.authors || source.venue) && (
                        <span className="source-card__meta">{[source.authors, source.external ? source.venue : null].filter(Boolean).join(" · ")}</span>
                      )}
                    </button>
                    <div className="source-card__cites" aria-label="Cited as">
                      {items.map((it) => {
                        const src = turn.sources[it.sourceIndex - 1] ?? source;
                        return (
                          <button
                            key={it.displayNum}
                            type="button"
                            className={`source-card__num${hot === `${turn.index}:${it.displayNum}` ? " is-hot" : ""}`}
                            onClick={() => open(it)}
                            aria-label={`Open reference ${it.displayNum}${src.external ? "" : `, page ${src.page}`}`}
                            title={src.external ? "Abstract" : `Page ${src.page}`}
                          >
                            {it.displayNum}
                          </button>
                        );
                      })}
                      {!source.external && <span className="source-card__pages">p. {[...new Set(items.map((it) => (turn.sources[it.sourceIndex - 1] ?? source).page))].join(", ")}</span>}
                    </div>
                  </li>
                );
              })}
            </ul>
          </div>
        ))}
      </div>
    </section>
  );
}
