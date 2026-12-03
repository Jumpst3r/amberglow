// citeproc-js ships no types. This covers the part of its API the Cite popover
// and the document add-ins use: https://citeproc-js.readthedocs.io/en/latest/running.html
declare module "citeproc" {
  export interface CiteprocSys {
    retrieveLocale(lang: string): string;
    retrieveItem(id: string): unknown;
  }

  /** The first element of makeBibliography()'s result. */
  export interface BibliographyParams {
    hangingindent?: number;
    "second-field-align"?: string | false;
    entry_ids: string[][];
  }

  /** One cited item within a citation. */
  export interface CitationItem {
    id: string;
    locator?: string;
    label?: string;
    prefix?: string;
    suffix?: string;
    "suppress-author"?: boolean;
  }

  export class Engine {
    constructor(sys: CiteprocSys, style: string, lang?: string, forceLang?: boolean);
    setOutputFormat(format: "html" | "text" | "rtf"): void;
    updateItems(ids: string[]): void;
    /** False when the style defines no bibliography. */
    makeBibliography(): [BibliographyParams, string[]] | false;
    makeCitationCluster(items: { id: string; locator?: string; label?: string }[]): string;
    /**
     * Registers a document's citations in order and renders each one, which
     * is what numbers a numeric style by first citation. Returns
     * [citationID, noteIndex, rendered] per citation.
     */
    rebuildProcessorState(
      citations: {
        citationID: string;
        citationItems: CitationItem[];
        /** composite: "Doe (2020)" in running text (author-date styles only). */
        properties: { noteIndex: number; mode?: "composite" | "author-only" | "suppress-author" };
      }[],
      mode?: "html" | "text" | "rtf",
      uncitedItemIDs?: string[],
    ): [string, number, string][];
  }

  const CSL: { Engine: typeof Engine };
  export default CSL;
}
