import type { ReactNode } from "react";
import { IconX } from "./icons";

/** Where a paper sits in the list it was opened from, and the way to its
 *  neighbours. Absent `onPrev`/`onNext` disable that step. */
export interface PaneNav {
  /** 1-based position in the list on screen. */
  index: number;
  total: number;
  onPrev?: () => void;
  onNext?: () => void;
  /** Steps that lie outside the count, before its first item and after its
   *  last: the library's picks lead its papers, and "3 of 16" counts papers
   *  only, yet previous from the first paper still reaches them. */
  extraBefore?: number;
  extraAfter?: number;
  /** Says the position when "index of total" would not ("Pick 2 of 3"). */
  label?: string;
}

interface Props {
  nav?: PaneNav;
  /** The pane's verbs, set before the close button on the same strip. */
  actions?: ReactNode;
  onClose: () => void;
  /** Extra attributes for the close button (the library pane tags it for the
   *  keyboard navigator). */
  closeProps?: Record<string, string>;
}

/**
 * The strip across the top of every paper pane (library and discovery):
 * previous, next, "3 of 37", the pane's own actions, close.
 */
export default function DocPaneNavbar({ nav, actions, onClose, closeProps }: Props) {
  const showNav = !!nav && nav.total > 0;
  return (
    <div className="doc-pane-navbar">
      <div className="doc-pane-navbar__nav">
        {showNav && (
          <>
            <button
              type="button"
              className="doc-pane-navbtn"
              onClick={nav.onPrev}
              disabled={!nav.onPrev || (nav.index <= 1 && !nav.extraBefore)}
              title="Previous paper (k)"
              aria-label="Previous paper"
            >
              <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="12" y1="19" x2="12" y2="5" /><polyline points="5 12 12 5 19 12" /></svg>
            </button>
            <button
              type="button"
              className="doc-pane-navbtn"
              onClick={nav.onNext}
              disabled={!nav.onNext || (nav.index >= nav.total && !nav.extraAfter)}
              title="Next paper (j)"
              aria-label="Next paper"
            >
              <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="12" y1="5" x2="12" y2="19" /><polyline points="19 12 12 19 5 12" /></svg>
            </button>
            <span className="doc-pane-navbar__pos" aria-live="polite">
              {nav.label ?? `${nav.index} of ${nav.total.toLocaleString()}`}
            </span>
          </>
        )}
      </div>
      <div className="doc-pane-navbar__actions">
        {actions}
        <button {...closeProps} type="button" className="doc-pane-close-btn icon-btn" onClick={onClose} title="Close (Esc)" aria-label="Close panel">
          <IconX />
        </button>
      </div>
    </div>
  );
}
