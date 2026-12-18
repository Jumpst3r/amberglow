import { useEffect, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useFocusTrap } from "../../hooks/useFocusTrap";
import { useSwipeDismiss } from "../../hooks/useSwipeDismiss";

/**
 * A full-height screen that rises from the bottom of a phone: a grab handle to
 * swipe it away, a bar with the title and the way out, and a body that scrolls
 * under both. A screen pushed on top of another (`onBack`) shows a chevron
 * instead of a close, as a native stack does. Phone-only: it is only mounted
 * behind a phone check.
 */

interface Props {
  open: boolean;
  title: ReactNode;
  /** Pops this screen back to the one underneath, when there is one. */
  onBack?: () => void;
  /** Dismisses the whole stack. */
  onClose: () => void;
  children: ReactNode;
  className?: string;
  /** Controls for the whole screen ("Clear all"), in the bar beside the
   *  way out rather than on a row of their own. */
  actions?: ReactNode;
}

export default function MobileScreen({
  open, title, onBack, onClose, children, className = "", actions,
}: Props) {
  const trapRef = useFocusTrap<HTMLDivElement>(open);
  const backdropRef = useRef<HTMLDivElement>(null);
  const sheetRef = useSwipeDismiss<HTMLDivElement>({
    onDismiss: onClose,
    enabled: open,
    backdropRef,
    // The stack's owner holds one history entry per screen, so back pops one
    // screen at a time rather than throwing the whole stack away.
    backDismiss: false,
  });

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.stopPropagation();
      (onBack ?? onClose)();
    };
    document.addEventListener("keydown", onKey);
    document.documentElement.classList.add("scroll-locked");
    return () => {
      document.removeEventListener("keydown", onKey);
      document.documentElement.classList.remove("scroll-locked");
    };
  }, [open, onBack, onClose]);

  if (!open) return null;

  return createPortal(
    <div className="mscreen-layer">
      <div ref={backdropRef} className="mscreen-backdrop" onClick={onClose} aria-hidden="true" />
      <div
        className={`mscreen ${className}`.trim()}
        role="dialog"
        aria-modal="true"
        ref={(node) => {
          trapRef.current = node;
          sheetRef.current = node;
        }}
      >
        <div className="mscreen__grab" data-sheet-handle aria-hidden="true" />
        <header className="mscreen__bar" data-sheet-handle>
          {onBack ? (
            <button type="button" className="mscreen__back" onClick={onBack} aria-label="Back">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <polyline points="15 18 9 12 15 6" />
              </svg>
            </button>
          ) : (
            <span className="mscreen__bar-spacer" aria-hidden="true" />
          )}
          <h2 className="mscreen__title">{title}</h2>
          <div className="mscreen__bar-end">
            {actions}
            <button type="button" className="mscreen__close" onClick={onClose} aria-label="Close">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <line x1="18" y1="6" x2="6" y2="18" />
                <line x1="6" y1="6" x2="18" y2="18" />
              </svg>
            </button>
          </div>
        </header>
        <div className="mscreen__body">{children}</div>
      </div>
    </div>,
    document.body,
  );
}
