import type { CitationItem, Source } from "../types/conversation";

/** One answer's citations and the sources they point into. */
export interface CitedTurn {
  items: CitationItem[];
  sources: Source[];
}

export interface CitedPaper {
  source: Source;
  /** The first passage cited from it. */
  item: CitationItem;
}

/** Each cited paper once, in the order the answers cite them. */
export function citedPapers(turns: CitedTurn[]): CitedPaper[] {
  const papers = new Map<string, CitedPaper>();
  for (const { items, sources } of turns) {
    for (const item of items) {
      const source = sources[item.sourceIndex - 1];
      if (!source?.doc_id || papers.has(source.doc_id)) continue;
      papers.set(source.doc_id, { source, item });
    }
  }
  return [...papers.values()];
}
