import type React from "react";

interface SearchBarProps {
  visible: boolean;
  query: string;
  hitIdx: number;
  totalHits: number;
  inputRef: React.RefObject<HTMLInputElement | null>;
  onQueryChange: (query: string) => void;
  onKeyDown: (e: React.KeyboardEvent<HTMLInputElement>) => void;
  onPrev: () => void;
  onNext: () => void;
  onClose: () => void;
}

export default function SearchBar({
  visible,
  query,
  hitIdx,
  totalHits,
  inputRef,
  onQueryChange,
  onKeyDown,
  onPrev,
  onNext,
  onClose,
}: SearchBarProps) {
  if (!visible) return null;

  return (
    <div className="pdf-search-bar">
      <svg className="pdf-search-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
        <circle cx="11" cy="11" r="8" />
        <line x1="21" y1="21" x2="16.65" y2="16.65" />
      </svg>
      <input
        ref={inputRef}
        className="pdf-search-input"
        type="text"
        placeholder="Search in PDF\u2026"
        value={query}
        onChange={(e) => onQueryChange(e.target.value)}
        onKeyDown={onKeyDown}
      />
      {query.trim() && (
        <span className="pdf-search-count">
          {totalHits === 0
            ? "No results"
            : `${hitIdx + 1} / ${totalHits}`}
        </span>
      )}
      {totalHits > 1 && (
        <>
          <button
            className="pdf-search-nav"
            onClick={onPrev}
            title="Previous match (Shift+Enter)"
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
              <polyline points="18 15 12 9 6 15" />
            </svg>
          </button>
          <button
            className="pdf-search-nav"
            onClick={onNext}
            title="Next match (Enter)"
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
              <polyline points="6 9 12 15 18 9" />
            </svg>
          </button>
        </>
      )}
      <button
        className="pdf-search-close"
        onClick={onClose}
        title="Close (Esc)"
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
          <line x1="18" y1="6" x2="6" y2="18" />
          <line x1="6" y1="6" x2="18" y2="18" />
        </svg>
      </button>
    </div>
  );
}
