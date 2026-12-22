import { Suspense, lazy, useCallback, useEffect, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { fetchDocMetadata } from "../../lib/docMetadataCache";
import { preloadCitationEngine } from "../../lib/csl";
import { type Highlight, fetchHighlights } from "../../lib/highlights";
import CitePopover from "../library/CitePopover";
import DocAiSummary from "../library/DocAiSummary";
import DocPaneHighlights from "../DocPaneHighlights";
import LazyPaneFallback from "../LazyPaneFallback";
import type { ActivePdf } from "../../types/conversation";
import RichText from "../RichText";

const PdfViewer = lazy(() => import("../PdfViewer"));
const DocPaneNotes = lazy(() => import("../library/DocPaneNotes"));

type SourceTab = "summary" | "notes" | "highlights" | "pdf";
const TABS: readonly SourceTab[] = ["summary", "notes", "highlights", "pdf"];
const TAB_LABELS: Record<SourceTab, string> = { summary: "Summary", notes: "Notes", highlights: "Highlights", pdf: "PDF" };

interface SourceMeta {
  description?: string;
  authors?: string;
  pub_year?: string;
  venue?: string;
  bibtex_key?: string;
  abstract?: string;
}

/**
 * The cited paper beside a conversation, with the same four tabs as the
 * library's detail pane. It opens on the PDF — a citation click is a request
 * to see the passage. One slim header names the paper and the cited page and
 * holds the close button, so the reader always knows which of several cited
 * papers is open, on every tab, and can put it away again.
 */
export default function SourcePane({
  activePdf,
  title,
  authors,
  onClose,
}: {
  activePdf: ActivePdf;
  /** The paper's title as the answer's sources know it; shown until metadata lands. */
  title?: string;
  authors?: string;
  onClose?: () => void;
}) {
  const { docId } = activePdf;
  const [meta, setMeta] = useState<SourceMeta | null>(null);
  const [readingModeRequest, setReadingModeRequest] = useState(0);
  const [keyCopied, setKeyCopied] = useState(false);
  const [citeOpen, setCiteOpen] = useState(false);
  const [bibtex, setBibtex] = useState("");
  const [bibtexLoading, setBibtexLoading] = useState(true);
  const [tab, setTab] = useState<SourceTab>("pdf");
  const [highlights, setHighlights] = useState<Highlight[]>([]);
  const [scrollToPage, setScrollToPage] = useState<number | undefined>(undefined);
  const [summary, setSummary] = useState<string | null>(null);
  const [summaryFailed, setSummaryFailed] = useState(false);

  // Every new citation is a request to see the passage, even when the reader
  // had wandered off to the notes of the same paper.
  useEffect(() => { setTab("pdf"); }, [activePdf]);

  useEffect(() => {
    let cancelled = false;
    setHighlights([]);
    fetchHighlights(docId).then((hs) => { if (!cancelled) setHighlights(hs); }).catch(() => {});
    return () => { cancelled = true; };
  }, [docId]);

  // The summary is only fetched once someone asks for it: most citation
  // clicks never leave the PDF.
  useEffect(() => { setSummary(null); setSummaryFailed(false); }, [docId]);
  const summaryWanted = tab === "summary" && summary === null;
  useEffect(() => {
    if (!summaryWanted) return;
    let cancelled = false;
    authFetch(`/api/user/documents/${docId}/summary`, { credentials: "include" })
      .then((res) => { if (!res.ok) throw new Error(String(res.status)); return res.json(); })
      .then((data) => { if (!cancelled) setSummary(typeof data?.summary === "string" ? data.summary : ""); })
      .catch(() => { if (!cancelled) { setSummary(""); setSummaryFailed(true); } });
    return () => { cancelled = true; };
  }, [docId, summaryWanted]);

  // The citation the Cite popover renders from: the same server-built BibTeX
  // the library's detail pane uses. Fetched with the paper rather than on
  // click, so the popover opens with something to show.
  useEffect(() => {
    let cancelled = false;
    setCiteOpen(false);
    setBibtex("");
    setBibtexLoading(true);
    authFetch(`/api/user/documents/${docId}/bib`, { credentials: "include" })
      .then((res) => (res.ok ? res.text() : ""))
      .then((text) => { if (!cancelled) setBibtex(text); })
      .catch(() => { if (!cancelled) setBibtex(""); })
      .finally(() => { if (!cancelled) setBibtexLoading(false); });
    return () => { cancelled = true; };
  }, [docId]);

  // Identity for the header (and the abstract for the Summary tab).
  useEffect(() => {
    let cancelled = false;
    setMeta(null);
    fetchDocMetadata<SourceMeta>(docId)
      .then((data) => { if (!cancelled) setMeta(data ?? {}); })
      .catch(() => { if (!cancelled) setMeta({}); });
    return () => { cancelled = true; };
  }, [docId]);
  const abstract = meta?.abstract ?? "";
  const displayTitle = meta?.description || title || "Source paper";
  const displayAuthors = meta?.authors || authors || "";
  const year = meta?.pub_year;

  const copyKey = () => {
    if (!meta?.bibtex_key) return;
    void navigator.clipboard?.writeText(meta.bibtex_key).then(() => {
      setKeyCopied(true);
      window.setTimeout(() => setKeyCopied(false), 1600);
    });
  };

  const handleHighlightNavigate = useCallback((pageNumber: number) => {
    setTab("pdf");
    setTimeout(() => setScrollToPage(pageNumber), 100);
  }, []);

  return (
    <div className="source-pane">
      <div className="source-pane__head">
        <div className="source-pane__id">
          <div className="source-pane__title" title={displayTitle}>{displayTitle}</div>
          <div className="source-pane__sub">
            {displayAuthors && <span className="source-pane__authors">{displayAuthors}</span>}
            {year && <span>{year}</span>}
            <span className="source-pane__page">p. {activePdf.page}</span>
          </div>
        </div>
        {onClose && (
          <button type="button" className="source-pane__close" onClick={onClose} aria-label="Close source" title="Close source">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" /></svg>
          </button>
        )}
      </div>
      <div className="doc-pane-tabbar">
        <div className="doc-summary-pane-tabs" role="tablist" aria-label="Source paper"
          onKeyDown={(e) => {
            const idx = TABS.indexOf(tab);
            const step = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
            if (!step) return;
            e.preventDefault();
            const next = (idx + step + TABS.length) % TABS.length;
            setTab(TABS[next]);
            (e.currentTarget.children[next] as HTMLElement)?.focus();
          }}
        >
          {TABS.map((t) => (
            <button key={t} className={`doc-summary-tab${tab === t ? " doc-summary-tab--active" : ""}`} onClick={() => setTab(t)} role="tab" aria-selected={tab === t} tabIndex={tab === t ? 0 : -1}>
              {TAB_LABELS[t]}
              {t === "highlights" && highlights.length > 0 && <span className="doc-summary-tab__badge">{highlights.length}</span>}
            </button>
          ))}
        </div>
        <div className="doc-pane-toolbar">
          {tab === "pdf" && meta?.bibtex_key && (
            <button type="button" className="doc-pane-toolbar-btn source-pane__key" onClick={copyKey} title={`Copy citation key: ${meta.bibtex_key}`} aria-label={keyCopied ? "Citation key copied" : `Copy citation key ${meta.bibtex_key}`}>
              {keyCopied ? (
                <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12" /></svg>
              ) : (
                <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M20.59 13.41 13.42 20.58a2 2 0 0 1-2.83 0L2 12V2h10l8.59 8.59a2 2 0 0 1 0 2.82z" /><line x1="7" y1="7" x2="7.01" y2="7" /></svg>
              )}
              <span className="doc-pane-toolbar-btn__label">{keyCopied ? "Copied" : meta.bibtex_key}</span>
            </button>
          )}
          {/* The same Cite control as the library's detail pane, on every tab:
              copying a reference does not depend on which view is open. */}
          <div className="doc-pane-cite-wrapper">
            {(() => {
              const citeUnavailable = !bibtex && !bibtexLoading;
              const citeTitle = bibtexLoading
                ? "Loading citation data…"
                : citeUnavailable
                  ? "Couldn't load citation data for this paper."
                  : "Cite (APA, IEEE, ACM, MLA, Chicago, BibTeX)";
              return (
                <>
                  <button
                    type="button"
                    className={`doc-pane-toolbar-btn${citeOpen ? " doc-pane-toolbar-btn--active" : ""}${citeUnavailable ? " doc-pane-toolbar-btn--disabled" : ""}`}
                    onClick={() => setCiteOpen((o) => !o)}
                    // The citation processor is a separate chunk; start fetching
                    // it on the way to a click.
                    onPointerEnter={preloadCitationEngine}
                    onFocus={preloadCitationEngine}
                    aria-expanded={citeOpen}
                    aria-haspopup="dialog"
                    aria-disabled={citeUnavailable}
                    title={citeTitle}
                    disabled={citeUnavailable}
                  >
                    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M3 21c3-3 3-6 3-9V5h6v7c0 3 0 6-3 9" /><path d="M13 21c3-3 3-6 3-9V5h6v7c0 3 0 6-3 9" /></svg>
                    <span className="doc-pane-toolbar-btn__label">Cite</span>
                  </button>
                  {citeOpen && (
                    <CitePopover
                      bibtex={bibtex}
                      loading={bibtexLoading}
                      bibUrl={`/api/user/documents/${docId}/bib`}
                      onClose={() => setCiteOpen(false)}
                    />
                  )}
                </>
              );
            })()}
          </div>
          {tab === "pdf" && (
            <button
              type="button"
              className="doc-pane-toolbar-btn doc-pane-toolbar-btn--overflow"
              onClick={() => setReadingModeRequest((n) => n + 1)}
              aria-label="Open in reading mode"
              title="Reading mode (full screen)"
            >
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <polyline points="15 3 21 3 21 9" /><polyline points="9 21 3 21 3 15" /><line x1="21" y1="3" x2="14" y2="10" /><line x1="3" y1="21" x2="10" y2="14" />
              </svg>
            </button>
          )}
        </div>
      </div>

      {tab === "pdf" ? (
        <div className="doc-summary-pane-body doc-summary-pane-body--pdf">
          <Suspense fallback={<LazyPaneFallback />}>
            {/* One viewer per paper: a citation of another passage moves it
                from where the reader is (see pdf/citationNav.ts) rather than
                re-keying it, which reloaded the paper from page one. */}
            <PdfViewer
              key={docId}
              docId={docId}
              highlightText={activePdf.highlightText}
              highlightPage={activePdf.page}
              highlightRequest={activePdf.request}
              externalHighlights={highlights}
              onHighlightsChange={setHighlights}
              scrollToPage={scrollToPage}
              onScrollToPageDone={() => setScrollToPage(undefined)}
              hideMetaHeader
              readingModeRequest={readingModeRequest}
            />
          </Suspense>
        </div>
      ) : tab === "notes" ? (
        <div className="doc-summary-pane-body">
          <Suspense fallback={<LazyPaneFallback />}>
            <DocPaneNotes docId={docId} canWrite />
          </Suspense>
        </div>
      ) : tab === "highlights" ? (
        <div className="doc-summary-pane-body">
          <DocPaneHighlights docId={docId} externalHighlights={highlights} onHighlightsChange={setHighlights} onNavigate={handleHighlightNavigate} />
        </div>
      ) : (
        <div className="doc-summary-pane-body doc-summary-pane-body--summary">
          <div className="doc-summary-layout">
            {abstract && (
              <aside className="doc-pane-abstract doc-summary-layout__aside">
                <h3 className="doc-pane-abstract__label">Abstract</h3>
                <p className="doc-pane-abstract__text"><RichText text={abstract} mode="math" /></p>
              </aside>
            )}
            <div className="doc-summary-layout__main">
              <div className="doc-ai-summary-section">
                <h3 className="doc-summary-heading doc-ai-summary-heading">
                  Summary
                  <span className="doc-ai-summary-note">Generated from excerpts of the PDF</span>
                  {summary === null && <span className="spinner spinner--sm" style={{ marginLeft: 6 }} />}
                </h3>
                {summary === null ? (
                  <div className="doc-summary-skeleton">
                    <div className="skeleton-line skeleton-line--80" /><div className="skeleton-line" /><div className="skeleton-line skeleton-line--90" />
                    <div className="skeleton-line skeleton-line--60" /><div className="skeleton-line" /><div className="skeleton-line skeleton-line--70" />
                  </div>
                ) : summary.trim() ? (
                  <div className="doc-summary-pane-content">
                    <DocAiSummary summary={summary} />
                  </div>
                ) : (
                  <p className="source-pane__empty">
                    {summaryFailed
                      ? "The summary could not be loaded. Try again in a moment."
                      : "No summary yet."}
                  </p>
                )}
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
