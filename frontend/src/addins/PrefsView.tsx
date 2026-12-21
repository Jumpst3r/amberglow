import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  CITATION_LOCALES,
  type CitationLocale,
  type CslItem,
  DOCUMENT_STYLES,
  type DocumentStyleId,
  type StyleIndex,
  type StyleKind,
  type StyleMeta,
  loadStyleIndex,
  renderCitedDocument,
  searchStyles,
  styleKind,
  styleMeta,
} from "../lib/csl";
import { plural } from "./ui-helpers";

export interface DocumentPrefs {
  style: DocumentStyleId;
  locale: CitationLocale;
  bibHeading: boolean;
  linkCitations: boolean;
}

interface Props {
  current: DocumentPrefs;
  /** Whether this editor can link citations to the bibliography. */
  links: boolean;
  /** Whether this editor can put citations in footnotes. */
  noteStyles: boolean;
  /** Word's wording for where footnote styles work, when they don't here. */
  notesHint?: string;
  /** A paper this document cites, to preview the style with. */
  sample?: CslItem;
  /** How many citations the document has: what Apply restyles. */
  citations: number;
  busy: boolean;
  onApply: (changed: Partial<DocumentPrefs>) => void;
  onCancel: () => void;
}

// A made-up paper, for a document that cites nothing yet.
const SAMPLE: CslItem = {
  id: "sample",
  type: "article-journal",
  title: "Reading machines and the scientific record",
  author: [{ family: "Okafor", given: "Ada" }, { family: "Lindqvist", given: "Erik" }],
  "container-title": "Journal of Open Research",
  volume: "12",
  issue: "3",
  page: "45-67",
  issued: { "date-parts": [[2023]] },
  DOI: "10.5555/jor.2023.045",
};

const GROUPS = [
  { kind: "author-date", label: "Author-date" },
  { kind: "numeric", label: "Numbered" },
  { kind: "note", label: "Footnotes" },
] as const;

const KIND_LABEL: Record<StyleKind, string> = { "author-date": "Author-date", numeric: "Numbered", note: "Footnotes" };

/** Searching every style starts at this many characters. */
const SEARCH_ALL_FROM = 2;

/**
 * Document Preferences: the style, the language citations are written in and
 * the bibliography heading. Nothing changes until OK, as in a dialog; one
 * click restyles every citation and the bibliography.
 */
export default function PrefsView({ current, links, noteStyles, notesHint, sample, citations, busy, onApply, onCancel }: Props) {
  const [draft, setDraft] = useState<DocumentPrefs>(current);
  const [filter, setFilter] = useState("");
  const [preview, setPreview] = useState<{ cite: string; bib: string } | null>(null);
  const [previewFailed, setPreviewFailed] = useState("");
  const dockRef = useRef<HTMLDivElement>(null);
  const formRef = useRef<HTMLFormElement>(null);
  // Every style of the CSL project, loaded the first time someone searches.
  const [index, setIndex] = useState<StyleIndex | null>(null);
  const [indexError, setIndexError] = useState("");
  const searching = filter.trim().length >= SEARCH_ALL_FROM;

  // Load the list when searching, or to name a served style in use.
  const needIndex = searching || current.style.startsWith("csl:") || draft.style.startsWith("csl:");
  useEffect(() => {
    if (!needIndex || index) return;
    let live = true;
    setIndexError("");
    loadStyleIndex().then(
      (i) => { if (live) setIndex(i); },
      (err: unknown) => { if (live) setIndexError(err instanceof Error ? err.message : "Couldn't load the list of styles."); },
    );
    return () => { live = false; };
  }, [needIndex, index]);

  useEffect(() => { setDraft(current); }, [current]);

  const paper = sample ?? SAMPLE;
  useEffect(() => {
    let live = true;
    renderCitedDocument(
      [paper],
      [{ id: "p", items: [{ id: paper.id, locator: "47", label: "page" }], noteIndex: styleKind(draft.style) === "note" ? 1 : undefined }],
      draft.style,
      { locale: draft.locale },
    ).then(
      (r) => { if (live) { setPreview({ cite: r.citations.p ?? "", bib: r.bibliography.html[0] ?? "" }); setPreviewFailed(""); } },
      (err: unknown) => { if (live) { setPreview(null); setPreviewFailed(err instanceof Error ? err.message : "Couldn't preview this style."); } },
    );
    return () => { live = false; };
  }, [paper, draft.style, draft.locale]);

  const shown = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return DOCUMENT_STYLES.filter((s) => (s.kind !== "note" || noteStyles || s.id === current.style) && (!f || s.label.toLowerCase().includes(f)));
  }, [filter, noteStyles, current.style]);

  // The rest of the CSL project's styles that match: journals, societies,
  // publishers. The bundled ones are listed above already.
  const more = useMemo(
    () =>
      index && searching
        ? searchStyles(index, filter, 80).filter((s) => !s.bundled && (s.kind !== "note" || noteStyles || s.id === current.style))
        : [],
    [index, searching, filter, noteStyles, current.style],
  );

  // A served style in use or picked stays in view while not searching.
  const chosen = useMemo(() => {
    const ids = [...new Set([current.style, draft.style])].filter((id) => id.startsWith("csl:"));
    return ids.map((id): StyleMeta => index?.byId.get(id) ?? styleMeta(id) ?? { id, label: id.slice(4), kind: "author-date", bundled: false });
  }, [current.style, draft.style, index]);

  // The preview pinned under the list changes height with the style; the
  // style just picked must not end up under it.
  useLayoutEffect(() => {
    const picked = formRef.current?.querySelector<HTMLElement>(".style--on");
    const dock = dockRef.current;
    if (!picked || !dock) return;
    const hidden = picked.getBoundingClientRect().bottom - dock.getBoundingClientRect().top;
    if (hidden > 0) formRef.current?.closest(".pane__main")?.scrollBy({ top: hidden + 8 });
  }, [draft.style, preview, previewFailed]);

  const option = (s: { id: DocumentStyleId; label: string; short?: string; kind: StyleKind }, detail?: boolean) => (
    <label key={s.id} className={`style${draft.style === s.id ? " style--on" : ""}`}>
      <input
        type="radio"
        name="style"
        className="sr-only"
        checked={draft.style === s.id}
        onChange={() => setDraft((d) => ({ ...d, style: s.id }))}
      />
      <span className="style__radio" aria-hidden="true" />
      <span className="style__name">
        {s.label}
        {detail && (
          <span className="style__detail">
            {s.short ? `${s.short} · ` : ""}
            {KIND_LABEL[s.kind]}
          </span>
        )}
      </span>
      {/* The radio is the choice; this marks what the document has while another is picked. */}
      {s.id === current.style && draft.style !== current.style && <span className="style__cur">in use</span>}
    </label>
  );

  const changed: Partial<DocumentPrefs> = {};
  if (draft.style !== current.style) changed.style = draft.style;
  if (draft.locale !== current.locale) changed.locale = draft.locale;
  if (draft.bibHeading !== current.bibHeading) changed.bibHeading = draft.bibHeading;
  if (draft.linkCitations !== current.linkCitations) changed.linkCitations = draft.linkCitations;
  const dirty = Object.keys(changed).length > 0;
  const note = styleKind(draft.style) === "note";

  return (
    <form
      ref={formRef}
      className="pv"
      onSubmit={(e) => { e.preventDefault(); if (dirty) onApply(changed); else onCancel(); }}
      // Escape on the language list closes the list, not the preferences.
      onKeyDown={(e) => { if (e.key === "Escape" && !(e.target instanceof HTMLSelectElement)) onCancel(); }}
    >
      <div className="pv__scroll">
        <section className="pv__section" aria-labelledby="pv-style">
          <div className="pv__sechead">
            <h2 id="pv-style" className="pv__title">Citation style</h2>
            <span className="pv__count">{index ? `${index.list.length.toLocaleString("en")} styles` : "10,000+ styles"}</span>
          </div>
          <div className="pv__filter">
            <input
              className="ctl"
              type="search"
              placeholder="Find a style or journal…"
              aria-label="Find a citation style or journal"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            />
          </div>
          <div className="styles" role="radiogroup" aria-labelledby="pv-style">
            {!searching && chosen.length > 0 && (
              <div className="styles__group">
                <div className="styles__head">This document</div>
                {chosen.map((s) => option(s, true))}
              </div>
            )}
            {GROUPS.map((g) => {
              const list = shown.filter((s) => s.kind === g.kind);
              if (!list.length) return null;
              return (
                <div key={g.kind} className="styles__group">
                  <div className="styles__head">{g.label}</div>
                  {list.map((s) => option(s))}
                </div>
              );
            })}
            {searching && (
              <div className="styles__group">
                <div className="styles__head">Journals and other styles</div>
                {more.map((s) => option(s, true))}
                {!index && !indexError && <p className="results__empty">Searching every style…</p>}
                {indexError && <p className="results__empty" role="alert">{indexError}</p>}
                {index && more.length === 0 && shown.length === 0 && <p className="results__empty">No style matches “{filter}”.</p>}
                {index && more.length === 80 && <p className="results__empty">Showing the first 80. Type more of the name to narrow it down.</p>}
              </div>
            )}
            {!searching && filter.trim() !== "" && shown.length === 0 && <p className="results__empty">Keep typing to search every journal's style.</p>}
          </div>
          {!noteStyles && notesHint && <p className="hint">{notesHint}</p>}
        </section>

        <section className="pv__section" aria-labelledby="pv-format">
          <h2 id="pv-format" className="pv__title">Formatting</h2>
          <label className="fld">
            <span className="fld__name">Language</span>
            <select
              className="ctl"
              value={draft.locale}
              onChange={(e) => setDraft((d) => ({ ...d, locale: e.target.value as CitationLocale }))}
            >
              {CITATION_LOCALES.map((l) => <option key={l.id} value={l.id}>{l.label}</option>)}
            </select>
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={draft.bibHeading}
              onChange={(e) => setDraft((d) => ({ ...d, bibHeading: e.target.checked }))}
            />
            <span>
              Start the bibliography with a heading
              <span className="check__hint">“References”, in the document's language</span>
            </span>
          </label>
          {links && (
            <label className="check">
              <input
                type="checkbox"
                checked={draft.linkCitations}
                onChange={(e) => setDraft((d) => ({ ...d, linkCitations: e.target.checked }))}
              />
              <span>
                Link citations to the bibliography
                <span className="check__hint">Ctrl+click a citation, or click it in a PDF, to jump to its entry</span>
              </span>
            </label>
          )}
        </section>
      </div>

      {/* Pinned under the list, so each style picked shows at once. */}
      <div className="pv__dock" ref={dockRef}>
        <section className="pv__preview" aria-labelledby="pv-preview">
          <h2 id="pv-preview" className="sample__k">
            Preview{sample ? " · from this document" : ""}
          </h2>
          <div className="sample">
            <p className="sample__cite" aria-label={note ? "Footnote" : "In text"}>{previewFailed || preview?.cite || "…"}</p>
            {/* Sanitised by the citation engine. */}
            <div className="sample__bib" aria-label="Bibliography" dangerouslySetInnerHTML={{ __html: preview?.bib || "…" }} />
          </div>
        </section>
        <div className="pv__foot">
          <button type="button" className="btn btn--ghost" onClick={onCancel}>Cancel</button>
          <button type="submit" className="btn btn--primary" disabled={busy}>
            {!dirty ? "Done" : citations > 0 ? `Apply to ${plural(citations, "citation")}` : "Apply"}
          </button>
        </div>
      </div>
    </form>
  );
}
