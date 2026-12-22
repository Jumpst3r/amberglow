import { citedPapers, type CitedPaper, type CitedTurn } from "../../lib/citedPapers";
import { citationPage } from "../../utils/citationHelpers";

export function CitedPaperRow({ paper: { source, item }, onOpen }: {
  paper: CitedPaper;
  onOpen: (docId: string, page: number, quote: string) => void;
}) {
  const title = source.description || source.file_name || "Untitled paper";
  const meta = [source.authors, source.venue].filter(Boolean).join(" · ");
  return (
    <li>
      <button
        type="button"
        className="shared-papers__item"
        onClick={() => onOpen(source.doc_id, citationPage(source, item.page), item.verbatimQuote)}
        title={title}
      >
        <span className="shared-papers__title">{title}</span>
        {meta && <span className="shared-papers__meta">{meta}</span>}
      </button>
    </li>
  );
}

/** Beside a chat with no source open: the papers its answers cite, each
 *  opening at the first passage cited from it. */
export default function CitedPapersRail({ turns, onOpen }: {
  turns: CitedTurn[];
  onOpen: (docId: string, page: number, quote: string) => void;
}) {
  const papers = citedPapers(turns);
  return (
    <section className="cited-rail" aria-labelledby="cited-rail-title">
      <h2 id="cited-rail-title" className="cited-rail__title">
        {papers.length === 1 ? "1 cited paper" : `${papers.length} cited papers`}
      </h2>
      <p className="cited-rail__hint">Open one here, or click a citation in the answer.</p>
      <ul className="shared-papers__list">
        {papers.map((paper) => <CitedPaperRow key={paper.source.doc_id} paper={paper} onOpen={onOpen} />)}
      </ul>
    </section>
  );
}
