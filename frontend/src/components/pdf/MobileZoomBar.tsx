interface MobileZoomBarProps {
  zoom: number;
  onZoomIn: () => void;
  onZoomOut: () => void;
  onFitWidth: () => void;
}

/**
 * Zoom controls for the inline viewer on a phone.
 *
 * The pane has no toolbar of its own — on a desktop it doesn't need one, since
 * the page is drawn at the width of the pane and reading mode is a click away.
 * On a phone the page arrives too small to read, so pinch and double-tap move
 * it; this is the visible way to do the same thing, and the way back to the
 * whole page once a column is filling the screen. It hides itself at fit-width
 * so it isn't sitting over the page for a reader who never zooms.
 */
export default function MobileZoomBar({ zoom, onZoomIn, onZoomOut, onFitWidth }: MobileZoomBarProps) {
  const zoomed = zoom > 1.01;
  return (
    <div className={`pdf-mobile-zoom${zoomed ? " pdf-mobile-zoom--active" : ""}`} role="group" aria-label="Zoom">
      <button
        type="button"
        className="pdf-mobile-zoom__btn"
        onClick={onZoomOut}
        aria-label="Zoom out"
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" aria-hidden="true">
          <line x1="5" y1="12" x2="19" y2="12" />
        </svg>
      </button>
      <button
        type="button"
        className="pdf-mobile-zoom__level"
        onClick={onFitWidth}
        aria-label={`Zoom ${Math.round(zoom * 100)} percent. Fit the page to the screen`}
      >
        {Math.round(zoom * 100)}%
      </button>
      <button
        type="button"
        className="pdf-mobile-zoom__btn"
        onClick={onZoomIn}
        aria-label="Zoom in"
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" aria-hidden="true">
          <line x1="12" y1="5" x2="12" y2="19" />
          <line x1="5" y1="12" x2="19" y2="12" />
        </svg>
      </button>
    </div>
  );
}
