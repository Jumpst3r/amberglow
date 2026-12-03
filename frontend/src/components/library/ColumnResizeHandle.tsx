import React from "react";

/**
 * A drag handle on the leading edge of a table head cell.
 *
 * The title column is the one flexible track and sits left of every sizable
 * column, so a column's leading edge is the boundary that moves when it is
 * resized: dragging it left widens the column and the title gives up the room.
 * Double-click puts the column back to its own default track; the arrow keys
 * nudge it for keyboard users.
 */
export function ColumnResizeHandle({ label, onResize }: {
  label: string;
  /** New width in px, or null to go back to the default track. */
  onResize: (px: number | null) => void;
}) {
  const startRef = React.useRef<{ x: number; width: number } | null>(null);

  const cellWidth = (el: HTMLElement) => el.parentElement?.getBoundingClientRect().width ?? 0;

  const onPointerDown = (e: React.PointerEvent<HTMLSpanElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    e.stopPropagation();
    startRef.current = { x: e.clientX, width: cellWidth(e.currentTarget) };
    e.currentTarget.setPointerCapture(e.pointerId);
    document.body.classList.add("col-resizing");
  };
  const onPointerMove = (e: React.PointerEvent<HTMLSpanElement>) => {
    const start = startRef.current;
    if (!start) return;
    onResize(start.width - (e.clientX - start.x));
  };
  const end = (e: React.PointerEvent<HTMLSpanElement>) => {
    if (!startRef.current) return;
    startRef.current = null;
    if (e.currentTarget.hasPointerCapture(e.pointerId)) e.currentTarget.releasePointerCapture(e.pointerId);
    document.body.classList.remove("col-resizing");
  };
  const onKeyDown = (e: React.KeyboardEvent<HTMLSpanElement>) => {
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    e.preventDefault();
    e.stopPropagation();
    const step = e.shiftKey ? 48 : 16;
    onResize(cellWidth(e.currentTarget) + (e.key === "ArrowLeft" ? step : -step));
  };

  return (
    <span
      className="col-resize-handle"
      role="separator"
      aria-orientation="vertical"
      aria-label={`Resize ${label} column`}
      title="Drag to resize · double-click to reset"
      tabIndex={0}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={end}
      onPointerCancel={end}
      onDoubleClick={(e) => { e.stopPropagation(); onResize(null); }}
      onClick={(e) => e.stopPropagation()}
      onKeyDown={onKeyDown}
    />
  );
}
