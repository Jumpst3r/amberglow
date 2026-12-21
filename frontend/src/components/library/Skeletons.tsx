import type { Ref } from "react";
import { LIBRARY_COLUMNS, type ColumnId } from "../../lib/libraryColumns";

/** Lightweight loading placeholders that mirror the real list layouts, so
 *  content settles into place instead of popping in after a bare spinner. */

export function CardSkeletonList({
  count = 6,
  layout = "rows",
  columns = [],
  gridTemplate,
  bulkMode = false,
  listRef,
}: {
  count?: number;
  layout?: "rows" | "table";
  columns?: ColumnId[];
  gridTemplate?: string;
  bulkMode?: boolean;
  listRef?: Ref<HTMLDivElement>;
}) {
  const isTable = layout === "table";

  return (
    <div
      ref={listRef}
      className={`lib-card-list lib-card-list--skeleton${isTable ? " lib-card-list--table" : ""}`}
      aria-busy="true"
      aria-label="Loading documents"
      style={isTable && gridTemplate ? ({ "--lib-cols": gridTemplate } as React.CSSProperties) : undefined}
    >
      {isTable && (
        <div className="lib-table__head" aria-hidden="true">
          {bulkMode && <div className="lib-th lib-th--select" />}
          <div className="lib-th lib-th--title"><span className="lib-th__label">Title</span></div>
          {LIBRARY_COLUMNS.filter((column) => columns.includes(column.id)).map((column) => (
            <div key={column.id} className={`lib-th lib-th--${column.id}`}>
              <span className="lib-th__label">{column.label}</span>
            </div>
          ))}
          <div className="lib-th lib-th--actions" />
        </div>
      )}
      {Array.from({ length: count }).map((_, i) => (
        isTable ? (
          <div key={i} className="lib-card lib-card--skeleton">
            {bulkMode && <div className="lib-cell lib-cell--select" />}
            <div className="lib-cell lib-cell--title">
              <span className={`skeleton-line skeleton-line--table-title skeleton-line--table-title-${i % 3}`} />
            </div>
            {columns.map((column) => (
              <div key={column} className={`lib-cell lib-cell--${column}`}>
                <span className={`skeleton-line skeleton-line--table-${column}`} />
              </div>
            ))}
            <div className="lib-cell lib-cell--actions" />
          </div>
        ) : (
          <div key={i} className="lib-card lib-card--skeleton">
            <div className="lib-card__body">
              <span className="skeleton-line skeleton-line--title" />
              <span className="skeleton-line skeleton-line--authors" />
            </div>
          </div>
        )
      ))}
    </div>
  );
}

export function RefRowSkeletonList({ count = 5 }: { count?: number }) {
  return (
    <div className="discover-ref-list discover-ref-list--skeleton" aria-busy="true" aria-label="Loading papers">
      {Array.from({ length: count }).map((_, i) => (
        <div key={i} className="discover-ref-row discover-ref-row--skeleton">
          <span className="discover-ref-row__rank skeleton-rank" />
          <div className="discover-ref-row__body">
            <span className="skeleton-line skeleton-line--title" />
            <span className="skeleton-line skeleton-line--authors" />
            <span className="skeleton-line skeleton-line--meta" />
          </div>
        </div>
      ))}
    </div>
  );
}

/** The notes tab before its editor arrives: the toolbar's band and a quiet
 *  line where the text goes, so the tab is never blank while the editor's
 *  code and the saved note load. */
export function NotesSkeleton({ toolbar = true }: { toolbar?: boolean }) {
  return (
    <div className="notes-editor-container notes-skeleton" aria-busy="true" aria-label="Loading notes">
      {toolbar && <div className="notes-toolbar notes-skeleton__toolbar" aria-hidden="true" />}
      <div className="notes-editor-content">
        <p className="notes-skeleton__hint">Loading notes…</p>
      </div>
    </div>
  );
}
