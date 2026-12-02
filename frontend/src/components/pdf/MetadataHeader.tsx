import type { DocMetadata } from "./types";

interface MetadataHeaderProps {
  metadata: DocMetadata | null;
  copied: boolean;
  onCopyBibtexKey: () => void;
  onEnterReadingMode: () => void;
}

export default function MetadataHeader({
  metadata,
  copied,
  onCopyBibtexKey,
  onEnterReadingMode,
}: MetadataHeaderProps) {
  return (
    <div className="pdf-meta-header">
      {metadata && (
        <div className="pdf-meta-info">
          {metadata.description && (
            <div className="pdf-meta-title" title={metadata.description}>
              {metadata.description}
            </div>
          )}
          <div className="pdf-meta-sub">
            {metadata.authors && (
              <span className="pdf-meta-authors">{metadata.authors}</span>
            )}
            {(metadata.venue || metadata.pub_year) && (
              <span className="pdf-meta-venue">
                {[metadata.venue, metadata.pub_year].filter(Boolean).join(" \u00B7 ")}
              </span>
            )}
          </div>
        </div>
      )}
      <div className="pdf-meta-actions">
        {metadata?.bibtex_key && (
          <button
            className="pdf-meta-btn"
            onClick={onCopyBibtexKey}
            title={copied ? "Copied" : `Copy citation key: ${metadata.bibtex_key}`}
          >
            {copied ? (
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <polyline points="20 6 9 17 4 12" />
              </svg>
            ) : (
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <rect x="9" y="9" width="13" height="13" rx="2" ry="2" />
                <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
              </svg>
            )}
            {copied ? "Copied" : metadata.bibtex_key}
          </button>
        )}
        {/* Reading mode button */}
        <button
          className="pdf-meta-btn pdf-meta-btn--reading"
          onClick={onEnterReadingMode}
          title="Reading mode \u2014 fullscreen view"
          aria-label="Enter reading mode"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <polyline points="15 3 21 3 21 9" />
            <polyline points="9 21 3 21 3 15" />
            <line x1="21" y1="3" x2="14" y2="10" />
            <line x1="3" y1="21" x2="10" y2="14" />
          </svg>
          Reading Mode
        </button>
      </div>
    </div>
  );
}
