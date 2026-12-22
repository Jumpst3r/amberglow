import type { DocumentProps } from "react-pdf";

import type { AnnotationStyle, Highlight, HighlightColor } from "../../lib/highlights";
import type { ItemRanges } from "./textMatching";

/**
 * The loaded pdf.js document, as react-pdf hands it back. Taken from react-pdf's
 * own callback type rather than from `pdfjs-dist` directly: the app renders with
 * react-pdf's bundled copy of pdf.js (see the alias in vite.config.ts), which is
 * not the same version as the top-level `pdfjs-dist` dependency.
 */
export type PdfDocument = NonNullable<Parameters<NonNullable<DocumentProps["onLoadSuccess"]>>[0]>;

export interface PdfViewerProps {
  docId: string;
  highlightText: string;
  /**
   * The page (1-based) the cited passage is on, as the answer's source says.
   * A citation jump waits for this page's text and prefers a match on it, so a
   * stray sentence matched on an earlier page can't take the jump.
   */
  highlightPage?: number;
  /**
   * Changes with every citation click. A new quote, page or request moves the
   * open document to the passage from where the reader is (see citationNav.ts),
   * so a host keeps one viewer per paper rather than re-keying it per citation;
   * a repeated click on the passage on screen only flashes its outline.
   */
  highlightRequest?: number;
  /** Externally managed highlights (when lifted to parent). If provided, internal fetch is skipped. */
  externalHighlights?: Highlight[];
  /** Callback when highlights change (created/updated/deleted). */
  onHighlightsChange?: (highlights: Highlight[]) => void;
  /** Scroll to this page when set (1-based). Cleared after scroll. */
  scrollToPage?: number;
  onScrollToPageDone?: () => void;
  /** Open straight into full-screen reading mode (e.g. double-click a library card). */
  autoReadingMode?: boolean;
  /**
   * Leave out the title / actions bar above the pages. For a host that draws
   * the paper's identity and the reading-mode button in its own chrome.
   */
  hideMetaHeader?: boolean;
  /** With the header hidden, show a small floating button that opens reading mode. */
  floatingReadButton?: boolean;
  /** Bump to open reading mode from the host's own button. 0 does nothing. */
  readingModeRequest?: number;
  /** Called once full-screen reading mode has closed. */
  onReadingModeExit?: () => void;
  /** The paper's DOI, offered as a place to get the file when it is missing. */
  doi?: string;
}

export interface TextItem {
  str: string;
  [key: string]: unknown;
}

export interface TextContent {
  items: Array<TextItem | { type: string }>;
}

export interface DocMetadata {
  description: string;
  authors: string;
  /** The source paper's shelf. Citation imports inherit it. */
  collection: string;
  venue: string;
  pub_year: string;
  bibtex_key: string;
  page_count: number;
}

/** A rectangle in viewport coordinates — what both floating surfaces anchor to. */
export interface AnchorRect {
  top: number;
  left: number;
  width: number;
  height: number;
}

/**
 * A selection the reader has made but not yet committed. The toolbar edits this;
 * committing turns it into a `Highlight`.
 */
export interface AnnotationDraft {
  /** Bounding rect of the selection in viewport coords, re-measured as the page scrolls. */
  anchorRect: AnchorRect;
  selectedText: string;
  pageNumber: number;
  contextBefore: string;
  contextAfter: string;
  color: HighlightColor;
  style: AnnotationStyle;
  note: string;
  noteOpen: boolean;
  /** The character range of each item on the selection's page that will be marked (drives the live preview). */
  pendingItems: ItemRanges;
  /** How many times the selected text occurs on its page: more than one offers "mark all". */
  occurrences: number;
  /** True when the native selection was left in place (touch), so it can be cleared on commit. */
  keepsSelection: boolean;
}

/**
 * The card shown over an existing annotation. `hover` is a quiet read-only
 * preview; `pinned` is the interactive editor opened by clicking the mark.
 */
export interface AnnotationCardState {
  mode: "hover" | "pinned";
  anchorRect: AnchorRect;
  /** Annotations under the pointer, innermost last — lets overlapping marks be cycled. */
  stack: string[];
  stackIndex: number;
}
