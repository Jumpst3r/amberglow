import { useCallback, useEffect, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useFocusTrap } from "../hooks/useFocusTrap";
import { useIsPhone } from "../hooks/useMediaQuery";
import { useSwipeDismiss } from "../hooks/useSwipeDismiss";

interface Props {
  /** Accessible name shown in the modal header. */
  title: string;
  /** Optional glyph rendered beside the title — the same icon the menu uses. */
  icon?: ReactNode;
  onClose: () => void;
  /** Modifier on the dialog box itself, for surfaces that need their own size. */
  className?: string;
  /** Modifier on the scroll region, for surfaces that scroll internally. */
  bodyClassName?: string;
  /**
   * Leaves out the header bar, for a surface that brings its own title and
   * close control. The title still names the dialog to assistive technology.
   */
  bare?: boolean;
  /**
   * On a phone, rise from the bottom as a sheet (grab handle, swipe down to
   * dismiss, the phone's back gesture closes it) rather than float in the
   * middle of the screen. For short dialogs opened from inside a page; the
   * setup flows that are pages of their own on a phone leave it off.
   */
  sheet?: boolean;
  /** Selector for what takes focus on open, for a dialog whose first job is
   *  a field to type in; the scroll region otherwise (or when it matches
   *  nothing, the first control). */
  initialFocus?: string;
  children: ReactNode;
}

/**
 * Overlay window hosting a page-sized surface on top of the app.
 *
 * The MCP-connector and browser-extension flows are short, self-contained
 * setup tasks: leaving the library to run one and navigating back is more
 * disruption than the task is worth. On a desktop viewport they open here
 * instead, over whatever the reader was already looking at. Phones keep the
 * dedicated routes — a full-screen sheet and a page are the same thing there,
 * and the page comes with the browser's own back button.
 *
 * Rendered into `document.body` so the app's stacking contexts (sidebar,
 * docks, toasts) cannot clip it.
 */
export default function PageModal({ title, icon, onClose, className, bodyClassName, bare, sheet = false, initialFocus, children }: Props) {
  // Open focused on the scroll region rather than the close button: the first
  // thing in a dialog this tall should be readable and arrow-key scrollable,
  // and landing on "X" reads like the dialog is asking to be dismissed.
  const trapRef = useFocusTrap<HTMLDivElement>(true, initialFocus ?? ".page-modal__body");
  const isPhone = useIsPhone();
  const asSheet = sheet && isPhone;
  const backdropRef = useRef<HTMLDivElement | null>(null);
  const dragRef = useSwipeDismiss<HTMLDivElement>({ onDismiss: onClose, enabled: asSheet, backdropRef });
  const dialogRef = useCallback((node: HTMLDivElement | null) => {
    trapRef.current = node;
    dragRef.current = node;
  }, [trapRef, dragRef]);

  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", handler);
    return () => window.removeEventListener("keydown", handler);
  }, [onClose]);

  // Hold the page behind still while the overlay is open, so a scroll gesture
  // that runs past the end of the modal body does not move the background.
  useEffect(() => {
    const previous = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => { document.body.style.overflow = previous; };
  }, []);

  return createPortal(
    <div
      ref={backdropRef}
      className={`page-modal-backdrop${asSheet ? " page-modal-backdrop--sheet" : ""}`}
      onClick={(e) => { if (e.target === e.currentTarget) onClose(); }}
    >
      <div
        className={`page-modal${asSheet ? " page-modal--sheet" : ""}${className ? ` ${className}` : ""}`}
        ref={dialogRef}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-labelledby={bare ? undefined : "page-modal-title"}
        aria-label={bare ? title : undefined}
      >
        {asSheet && <span className="page-modal__grab sheet-grab" data-sheet-handle aria-hidden="true" />}
        {!bare && <div className="page-modal__header" data-sheet-handle={asSheet ? "" : undefined}>
          <h2 id="page-modal-title" className="page-modal__title">
            {icon}
            {title}
          </h2>
          <button
            type="button"
            className="page-modal__close"
            onClick={onClose}
            aria-label="Close"
          >
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <line x1="18" y1="6" x2="6" y2="18" />
              <line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        </div>}
        <div className={`page-modal__body${bodyClassName ? ` ${bodyClassName}` : ""}`} tabIndex={-1}>
          {children}
        </div>
      </div>
    </div>,
    document.body,
  );
}
