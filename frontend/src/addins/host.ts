import type {
  CitationLocale,
  CitationMode,
  CiteRef,
  CslItem,
  DocumentStyleId,
  RenderedDocument,
} from "../lib/csl";

/** What a citation says about one of its papers, beyond which paper it is. */
export type RefOptions = Omit<CiteRef, "id">;

/** Everything about a citation except which papers it cites. */
export interface ClusterOptions {
  mode?: CitationMode;
  /** By document id. */
  refs?: Record<string, RefOptions>;
}

/**
 * What the add-ins keep inside the document itself. It travels with the file,
 * so a co-author without access to the library can still refresh or restyle
 * every citation from the details stored here.
 *
 * Fields added after version 1 are optional, so a document written by this
 * version still opens in an older pane, which ignores them.
 */
export interface StoredData {
  version: 1;
  style: DocumentStyleId;
  locale?: CitationLocale;
  /** Every citation ever inserted, by cluster id → the documents it cites.
   *  Kept after a citation is deleted, so undoing the deletion still works. */
  clusters: Record<string, string[]>;
  /** Locators, prefixes and narrative form, by cluster id. */
  options?: Record<string, ClusterOptions>;
  /** CSL-JSON of the papers the document currently cites, by document id. */
  items: Record<string, CslItem>;
  /** Whether the bibliography starts with a heading ("References"). */
  bibHeading?: boolean;
  /** Whether each citation links to its first paper's bibliography entry. */
  linkCitations?: boolean;
}

export type Bibliography = RenderedDocument["bibliography"];

/** One citation found in the document. */
export interface CitationMark {
  id: string;
  /** The 1-based number of the footnote holding it, when it is in one. */
  note?: number;
}

/** A citation as written: plain text, and HTML for hosts that keep italics. */
export interface CitationText {
  text: string;
  html?: string;
  /** The paper whose bibliography entry the citation links to, if it links. */
  link?: string;
}

export interface InsertOptions {
  /** Put the citation in a new footnote at the cursor instead of in the text. */
  note?: boolean;
}

export interface BibliographyOptions {
  heading?: string;
  /** Rewrite it even when its text is unchanged: the style changed, and
   *  with it, perhaps, the indent; or links were turned on or off. */
  force?: boolean;
  /** Mark each entry so citations can link to it. */
  links?: boolean;
}

/**
 * The word processor, as the citation pane sees it: Word implements it, and
 * the pane and the sync logic are written against it. Optional members are
 * features not every host has; the pane hides what a host lacks.
 */
export interface DocHost {
  readonly name: "word";
  /** `fresh` re-reads what co-authors may have saved since the pane opened. */
  loadData(opts?: { fresh?: boolean }): Promise<StoredData | null>;
  saveData(data: StoredData): Promise<void>;
  /** The citations present in the document, in reading order. */
  listCitations(): Promise<CitationMark[]>;
  /** Inserts a citation at the cursor, marked so it can be found again. */
  insertCitation(clusterId: string, text: CitationText, opts?: InsertOptions): Promise<void>;
  /** After an insert and the renumbering that follows it: puts the caret
   *  back behind the new citation, outside it, and the keyboard in the
   *  document where the host can. Resolves to false when the caret is still
   *  inside a citation, so the pane can say how to step out. */
  restoreCaret?(): Promise<boolean>;
  /** Rewrites the text of the citations named. */
  setCitationTexts(texts: Record<string, CitationText>): Promise<void>;
  hasBibliography(): Promise<boolean>;
  /** Rewrites the bibliography, or inserts one at the cursor when there is
   *  none and `create` is set. Resolves to whether the document now has one,
   *  where the host can tell. */
  writeBibliography(bibliography: Bibliography, create: boolean, opts?: BibliographyOptions): Promise<boolean | void>;
  /** The add-in key, which is per person, not per document. */
  getToken(): Promise<string | null>;
  setToken(token: string | null): Promise<void>;

  /** Whether inserting a citation hands the keyboard back to the document,
   *  so the writer can keep typing without clicking. */
  readonly returnsFocus?: boolean;
  /** Whether citations can link to their bibliography entries. */
  readonly supportsLinks?: boolean;
  /** Whether citations can go in footnotes (note styles). */
  readonly supportsNotes?: boolean;
  /** Why footnote styles are hidden, where supportsNotes is false. */
  readonly notesHint?: string;
  /** Gives the citations at these reading-order positions new cluster ids:
   *  a citation copied and pasted arrives with its original's id. */
  renameCitations?(renames: { index: number; id: string }[]): Promise<void>;
  /** Moves every citation into its own footnote, or back into the text. */
  convertCitations?(toNotes: boolean): Promise<void>;
  /** The cluster id of the citation holding the cursor, if any. */
  citationAtCursor?(): Promise<string | null>;
  /** Selects the first citation with this cluster id and scrolls to it. */
  selectCitation?(clusterId: string): Promise<void>;
  /** Turns every citation and the bibliography into plain text. */
  unlinkCitations?(): Promise<void>;
  /** Calls back when the cursor moves; returns the unsubscribe. */
  onSelectionChange?(cb: () => void): () => void;
  /** Opens a page in the user's browser rather than inside the pane. */
  openUrl?(url: string): void;
  /** Signs in through the host's own dialog and returns a new key. */
  signIn?(): Promise<string>;
}

export function emptyData(): StoredData {
  return { version: 1, style: "apa", clusters: {}, items: {} };
}

// Fields citeproc never prints. They stay in the library; the document,
// which travels to everyone it is sent to, gets only what it renders.
const UNRENDERED_FIELDS = ["abstract", "note", "annote", "keyword", "file", "references"];

/** A paper's CSL without the fields no citation or bibliography shows. */
export function slimItem(item: CslItem): CslItem {
  const out: CslItem = { ...item };
  for (const f of UNRENDERED_FIELDS) delete out[f];
  return out;
}

/**
 * Combines what this pane is about to save with what is saved in the
 * document now, which a co-author may have changed since it was read.
 *
 * Citations are only ever added to the store, so both sides' clusters are
 * kept. `ours` has already dropped papers this document no longer cites;
 * the only papers taken from `latest` are those of clusters `ours` has never
 * seen, which a co-author inserted meanwhile; options follow the same rule.
 * Style, language and heading are this pane's: the person acting just chose
 * them.
 */
export function mergeData(latest: StoredData | null, ours: StoredData): StoredData {
  if (!latest) return ours;
  const merged: StoredData = {
    ...ours,
    clusters: { ...latest.clusters, ...ours.clusters },
    items: { ...ours.items },
  };
  // A cluster this pane knows takes its options from `ours` alone: an edit
  // that cleared a locator or form must not get it back from `latest`.
  const options = { ...ours.options };
  for (const [id, docIds] of Object.entries(latest.clusters)) {
    if (ours.clusters[id]) continue;
    if (latest.options?.[id]) options[id] = latest.options[id];
    for (const docId of docIds) {
      const item = latest.items[docId];
      if (item && !merged.items[docId]) merged.items[docId] = item;
    }
  }
  if (Object.keys(options).length) merged.options = options;
  else delete merged.options;
  return merged;
}
