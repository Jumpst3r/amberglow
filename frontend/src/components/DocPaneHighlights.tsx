import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  type AnnotationStyle,
  type Highlight,
  type HighlightColor,
  ANNOTATION_STYLES,
  HIGHLIGHT_COLORS,
  colorDef,
  styleDef,
  fetchHighlights,
  formatQuote,
  updateHighlight,
  deleteHighlight,
} from "../lib/highlights";
import { getCachedUserEmail } from "../lib/currentUser";
import { downloadText } from "../lib/download";
import { downloadPdfWithAnnotations } from "../lib/pdfAnnotations/download";
import AnnoMenu from "./pdf/AnnoMenu";
import { showAnnoToast } from "./pdf/annoToast";
import { joinSpace } from "./pdf/rangeText";
import {
  CheckIcon,
  CopyIcon,
  DownloadIcon,
  ImportIcon,
  NoteIcon,
  SearchIcon,
  SortIcon,
  StyleIcon,
  TrashIcon,
} from "./pdf/annotationIcons";
import { avatarSrc } from "../lib/avatar";

/** Inline preview of an excerpt, drawn the way the annotation is drawn on the page. */
function excerptStyle(hl: Highlight): React.CSSProperties {
  const accent = colorDef(hl.color).accent;
  switch (hl.style) {
    case "underline":
      return { boxShadow: `inset 0 -2px 0 ${accent}` };
    case "strikethrough":
      return { textDecoration: "line-through", textDecorationColor: accent, textDecorationThickness: "2px" };
    case "box":
      return { boxShadow: `inset 0 0 0 1.5px ${accent}`, borderRadius: "3px" };
    default:
      return { background: colorDef(hl.color).rgba };
  }
}

type SortMode = "newest" | "page";

/** A short excerpt is hard to place on its own; show the words around it. */
const CONTEXT_BELOW_LENGTH = 48;

function formatDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const sameYear = d.getFullYear() === new Date().getFullYear();
  return d.toLocaleDateString(undefined, sameYear ? { month: "short", day: "numeric" } : { month: "short", day: "numeric", year: "numeric" });
}

const byPage = (a: Highlight, b: Highlight) => a.page_number - b.page_number || a.created_at.localeCompare(b.created_at);

interface DocPaneHighlightsProps {
  docId: string;
  /** Externally managed highlights (lifted state from parent). */
  externalHighlights?: Highlight[];
  /** Callback when highlights change (created/updated/deleted). */
  onHighlightsChange?: (highlights: Highlight[]) => void;
  /** Navigate to a page in the PDF viewer. */
  onNavigate?: (pageNumber: number) => void;
}

export default function DocPaneHighlights({
  docId,
  externalHighlights,
  onHighlightsChange,
  onNavigate,
}: DocPaneHighlightsProps) {
  // Internal state (used only when not externally managed)
  const [internalHighlights, setInternalHighlights] = useState<Highlight[]>([]);
  const [fetchedDocId, setFetchedDocId] = useState<string | null>(null);

  const highlights = externalHighlights ?? internalHighlights;
  // Refs so async updates (optimistic → reconcile across await) always see the latest
  // externalHighlights / onHighlightsChange rather than a stale closure snapshot.
  const externalHighlightsRef = useRef<Highlight[] | undefined>(externalHighlights);
  externalHighlightsRef.current = externalHighlights;
  const onHighlightsChangeRef = useRef(onHighlightsChange);
  onHighlightsChangeRef.current = onHighlightsChange;
  const setHighlights = useCallback(
    (updater: Highlight[] | ((prev: Highlight[]) => Highlight[])) => {
      const ext = externalHighlightsRef.current;
      if (ext && onHighlightsChangeRef.current) {
        const next = typeof updater === "function" ? updater(ext) : updater;
        onHighlightsChangeRef.current(next);
      } else {
        setInternalHighlights(updater);
      }
    },
    [],
  );

  const [editingNoteId, setEditingNoteId] = useState<string | null>(null);
  const [editingNoteText, setEditingNoteText] = useState("");
  const [sortMode, setSortMode] = useState<SortMode>("page");
  const [filterColor, setFilterColor] = useState<HighlightColor | null>(null);
  const [filterStyle, setFilterStyle] = useState<AnnotationStyle | null>(null);
  const [filterHasNote, setFilterHasNote] = useState(false);
  const [filterUser, setFilterUser] = useState<string | null>(null);
  const [searchText, setSearchText] = useState("");
  // Bulk selection — when non-empty, the list shows checkboxes and a bulk action bar.
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());

  const [undoItem, setUndoItem] = useState<Highlight | null>(null);
  const undoTimerRef = useRef<number | null>(null);

  // Import from an annotated PDF
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const [importing, setImporting] = useState(false);

  useEffect(() => {
    if (externalHighlights) return; // skip fetch when externally managed
    let cancelled = false;
    fetchHighlights(docId).then((hs) => {
      if (!cancelled) {
        setInternalHighlights(hs);
        setFetchedDocId(docId);
      }
    });
    return () => { cancelled = true; };
  }, [docId, externalHighlights]);

  const loading = !externalHighlights && fetchedDocId !== docId;

  // Distinct authors present in the list — used to populate the by-user filter.
  const authors = useMemo(() => {
    const seen = new Map<string, string>();
    for (const h of highlights) {
      const key = h.user_id || "";
      if (!seen.has(key)) seen.set(key, h.user_name || h.user_id || "Me");
    }
    return Array.from(seen.entries()); // [[userId, displayName], ...]
  }, [highlights]);

  // Sorted & filtered highlights
  const displayHighlights = useMemo(() => {
    let result = [...highlights];
    if (filterColor) result = result.filter((h) => h.color === filterColor);
    if (filterStyle) result = result.filter((h) => h.style === filterStyle);
    if (filterHasNote) result = result.filter((h) => !!h.note?.trim());
    if (filterUser !== null) result = result.filter((h) => (h.user_id || "") === filterUser);
    if (searchText.trim()) {
      const q = searchText.toLowerCase();
      result = result.filter(
        (h) =>
          h.selected_text.toLowerCase().includes(q) ||
          h.note.toLowerCase().includes(q),
      );
    }
    if (sortMode === "page") {
      result.sort(byPage);
    } else {
      result.sort((a, b) => b.created_at.localeCompare(a.created_at));
    }
    return result;
  }, [highlights, filterColor, filterStyle, filterHasNote, filterUser, searchText, sortMode]);

  // Bulk-action helpers
  const toggleSelected = useCallback((id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id); else next.add(id);
      return next;
    });
  }, []);
  const clearSelection = useCallback(() => setSelectedIds(new Set()), []);
  async function bulkDelete() {
    const ids = [...selectedIds];
    if (ids.length === 0) return;
    setHighlights((prev) => prev.filter((h) => !selectedIds.has(h.id)));
    setSelectedIds(new Set());
    await Promise.all(ids.map((id) => deleteHighlight(id).catch(() => {})));
  }
  async function bulkRecolor(color: HighlightColor) {
    const ids = [...selectedIds];
    if (ids.length === 0) return;
    const targets = highlights.filter((h) => selectedIds.has(h.id));
    // Optimistic local update; reconcile per server response.
    setHighlights((prev) => prev.map((h) => (selectedIds.has(h.id) ? { ...h, color } : h)));
    const results = await Promise.all(targets.map((h) => updateHighlight(h.id, { color })));
    setHighlights((prev) => prev.map((h) => {
      const r = results.find((u) => u && u.id === h.id);
      return r ? r : h;
    }));
    setSelectedIds(new Set());
  }

  async function bulkRestyle(style: AnnotationStyle) {
    const ids = [...selectedIds];
    if (ids.length === 0) return;
    const targets = highlights.filter((h) => selectedIds.has(h.id));
    setHighlights((prev) => prev.map((h) => (selectedIds.has(h.id) ? { ...h, style } : h)));
    const results = await Promise.all(targets.map((h) => updateHighlight(h.id, { style })));
    setHighlights((prev) => prev.map((h) => {
      const r = results.find((u) => u && u.id === h.id);
      return r ? r : h;
    }));
    setSelectedIds(new Set());
  }

  async function handleColorChange(hl: Highlight, color: HighlightColor) {
    setHighlights((prev) => prev.map((h) => (h.id === hl.id ? { ...h, color } : h)));
    const updated = await updateHighlight(hl.id, { color });
    if (updated) {
      setHighlights((prev) => prev.map((h) => (h.id === updated.id ? updated : h)));
    }
  }

  async function handleStyleChange(hl: Highlight, style: AnnotationStyle) {
    setHighlights((prev) => prev.map((h) => (h.id === hl.id ? { ...h, style } : h)));
    const updated = await updateHighlight(hl.id, { style });
    if (updated) {
      setHighlights((prev) => prev.map((h) => (h.id === updated.id ? updated : h)));
    }
  }

  function startEditNote(hl: Highlight) {
    setEditingNoteId(hl.id);
    setEditingNoteText(hl.note);
  }

  async function saveNote(hl: Highlight) {
    const updated = await updateHighlight(hl.id, { note: editingNoteText });
    if (updated) {
      setHighlights((prev) => prev.map((h) => (h.id === updated.id ? updated : h)));
    }
    setEditingNoteId(null);
  }

  // Soft delete with undo: gone from the list at once, and only deleted on
  // the server once the undo window closes.
  const undoItemRef = useRef<Highlight | null>(null);
  undoItemRef.current = undoItem;
  function handleDelete(hl: Highlight) {
    if (undoTimerRef.current !== null) {
      // A second delete ends the first one's undo window; it must still happen.
      clearTimeout(undoTimerRef.current);
      if (undoItemRef.current) deleteHighlight(undoItemRef.current.id).catch(() => {});
    }
    setHighlights((prev) => prev.filter((h) => h.id !== hl.id));
    setSelectedIds((prev) => {
      if (!prev.has(hl.id)) return prev;
      const next = new Set(prev);
      next.delete(hl.id);
      return next;
    });
    setUndoItem(hl);
    undoTimerRef.current = window.setTimeout(() => {
      deleteHighlight(hl.id).catch(() => {});
      setUndoItem(null);
      undoTimerRef.current = null;
    }, 5000);
  }

  function handleUndo() {
    if (!undoItem) return;
    if (undoTimerRef.current !== null) clearTimeout(undoTimerRef.current);
    undoTimerRef.current = null;
    // Re-add locally: it was never deleted from the server.
    setHighlights((prev) => [...prev, undoItem]);
    setUndoItem(null);
  }

  // Leaving the pane ends the undo window too: the delete goes through rather
  // than being silently dropped and the annotation coming back on reload.
  useEffect(() => {
    return () => {
      if (undoTimerRef.current === null) return;
      clearTimeout(undoTimerRef.current);
      if (undoItemRef.current) deleteHighlight(undoItemRef.current.id).catch(() => {});
    };
  }, []);

  // ── Export ──────────────────────────────────────────────────────────────
  function copyAsMarkdown() {
    const lines = [...highlights].sort(byPage).map((hl) => {
      const text = hl.style === "strikethrough" ? `~~${hl.selected_text}~~` : hl.selected_text;
      let line = `- **p.${hl.page_number}**: "${text}"`;
      if (hl.note) line += `\n  - _Note_: ${hl.note}`;
      return line;
    });
    navigator.clipboard.writeText(`# Highlights\n\n${lines.join("\n\n")}`)
      .then(() => showAnnoToast("Annotations copied as Markdown."))
      .catch(() => showAnnoToast("Couldn't reach the clipboard.", { tone: "error" }));
  }

  function exportFile(format: "csv" | "json") {
    const sorted = [...highlights].sort(byPage);
    if (format === "json") {
      downloadText(JSON.stringify(sorted, null, 2), `highlights-${docId}.json`, "application/json");
      return;
    }
    const escape = (s: string) => `"${(s ?? "").replace(/"/g, '""')}"`;
    const headers = ["id", "page_number", "color", "style", "selected_text", "note", "context_before", "context_after", "user_name", "created_at"];
    const rows = sorted.map((h) => [h.id, h.page_number, h.color, h.style, h.selected_text, h.note, h.context_before, h.context_after, h.user_name ?? "", h.created_at].map((v) => escape(String(v))).join(","));
    downloadText([headers.join(","), ...rows].join("\n"), `highlights-${docId}.csv`, "text/csv;charset=utf-8");
  }

  function copyQuote(hl: Highlight) {
    navigator.clipboard.writeText(formatQuote(hl))
      .then(() => showAnnoToast("Quote copied."))
      .catch(() => showAnnoToast("Couldn't reach the clipboard.", { tone: "error" }));
  }

  // ── Import ──────────────────────────────────────────────────────────────
  async function importFromFile(file: File) {
    if (importing) return;
    setImporting(true);
    showAnnoToast("Reading the PDF's annotations…", { busy: true });
    try {
      const { planImportFromFile, saveImportedAnnotations } = await import("../lib/pdfAnnotations");
      const plan = await planImportFromFile(docId, file, highlights);
      if (plan.fresh.length === 0) {
        showAnnoToast(
          plan.alreadyPresent > 0
            ? "Nothing new: every annotation in that PDF is already here."
            : plan.unplaced > 0
              ? "That PDF's annotations don't match this paper's text. Is it the same paper?"
              : "No highlights or notes found in that PDF.",
          { duration: 6000 },
        );
        return;
      }
      const created = await saveImportedAnnotations(docId, plan.fresh, (done, total) =>
        showAnnoToast(`Importing ${done} of ${total}…`, { busy: true }));
      if (created.length > 0) setHighlights((prev) => [...prev, ...created]);
      const parts = [`Imported ${created.length} annotation${created.length === 1 ? "" : "s"}.`];
      if (plan.alreadyPresent > 0) parts.push(`${plan.alreadyPresent} already here.`);
      if (plan.unplaced > 0) parts.push(`${plan.unplaced} didn't match the text.`);
      if (created.length < plan.fresh.length) parts.push(`${plan.fresh.length - created.length} couldn't be saved.`);
      showAnnoToast(parts.join(" "), { tone: created.length === 0 ? "error" : "info", duration: 6000 });
    } catch {
      showAnnoToast("Couldn't read that file. It needs to be a PDF.", { tone: "error", duration: 6000 });
    } finally {
      setImporting(false);
    }
  }

  const fileInput = (
    <input
      ref={fileInputRef}
      type="file"
      accept="application/pdf,.pdf"
      hidden
      onChange={(e) => {
        const file = e.target.files?.[0];
        e.target.value = "";
        if (file) void importFromFile(file);
      }}
    />
  );

  if (loading) {
    return (
      <div className="doc-summary-pane-loading">
        <span className="spinner" />
        <p>Loading highlights…</p>
      </div>
    );
  }

  if (highlights.length === 0) {
    return (
      <div className="anno-list-empty">
        {fileInput}
        <span className="anno-list-empty__icon" aria-hidden="true"><StyleIcon style="highlight" size={22} /></span>
        <p className="anno-list-empty__title">No annotations yet</p>
        <p className="anno-list-empty__hint">
          Select text in the PDF to highlight, underline, strike through or box it, and add a note.
        </p>
        <button type="button" className="anno-list-empty__action" onClick={() => fileInputRef.current?.click()} disabled={importing}>
          <ImportIcon size={14} />
          Import from an annotated PDF
        </button>
        <p className="anno-list-empty__sub">Brings in highlights and notes made in Acrobat, Preview, Zotero or a tablet app.</p>
      </div>
    );
  }

  const currentEmail = getCachedUserEmail();
  const filtersActive = filterColor !== null || filterStyle !== null || filterHasNote || filterUser !== null || searchText.trim() !== "";
  const usedColors = new Set(highlights.map((h) => h.color));
  const usedStyles = new Set(highlights.map((h) => h.style));
  const notedCount = highlights.filter((h) => h.note?.trim()).length;
  const showFilters = highlights.length > 3 || filtersActive;

  return (
    <div className="anno-list">
      {fileInput}
      <div className="anno-list__bar">
        <label className="anno-list__search">
          <SearchIcon size={14} />
          <input
            type="search"
            placeholder={`Search ${highlights.length} annotation${highlights.length === 1 ? "" : "s"}`}
            aria-label="Search annotations"
            value={searchText}
            onChange={(e) => setSearchText(e.target.value)}
          />
        </label>
        <button
          type="button"
          className="anno-list__btn"
          onClick={() => setSortMode(sortMode === "page" ? "newest" : "page")}
          title={sortMode === "page" ? "Sorted by page. Switch to newest first" : "Sorted newest first. Switch to page order"}
          aria-label={sortMode === "page" ? "Sorted by page. Switch to newest first" : "Sorted newest first. Switch to page order"}
        >
          <SortIcon size={14} />
          <span>{sortMode === "page" ? "Page" : "Newest"}</span>
        </button>
        <button
          type="button"
          className="anno-list__btn anno-list__btn--icon"
          onClick={() => fileInputRef.current?.click()}
          disabled={importing}
          title="Import highlights and notes from an annotated PDF"
          aria-label="Import from an annotated PDF"
        >
          {importing ? <span className="anno-spinner" aria-hidden="true" /> : <ImportIcon size={14} />}
        </button>
        <AnnoMenu
          label="Export annotations"
          title="Export"
          buttonClassName="anno-list__btn"
          items={[
            { label: "PDF with annotations", hint: "The paper with these marks and notes written in", icon: <DownloadIcon size={15} />, onSelect: () => void downloadPdfWithAnnotations(docId, highlights) },
            { label: "Original PDF", hint: "The file as it was added", icon: <DownloadIcon size={15} />, href: `/api/documents/${docId}/download` },
            { label: "Copy as Markdown", icon: <CopyIcon size={15} />, onSelect: copyAsMarkdown, separated: true },
            { label: "Download CSV", icon: <DownloadIcon size={15} />, onSelect: () => exportFile("csv") },
            { label: "Download JSON", icon: <DownloadIcon size={15} />, onSelect: () => exportFile("json") },
          ]}
        >
          <DownloadIcon size={14} />
          <span>Export</span>
        </AnnoMenu>
      </div>

      {showFilters && (
        <div className="anno-list__filters" role="group" aria-label="Filter annotations">
          <div className="anno-list__filter-group">
            {HIGHLIGHT_COLORS.filter((c) => usedColors.has(c.id)).map((c) => (
              <button
                key={c.id}
                type="button"
                className={`anno-dot anno-dot--sm${filterColor === c.id ? " anno-dot--on" : ""}`}
                style={{ ["--anno-dot-color" as string]: c.accent }}
                onClick={() => setFilterColor(filterColor === c.id ? null : c.id)}
                title={`Only ${c.label.toLowerCase()}`}
                aria-label={`Only ${c.label.toLowerCase()}`}
                aria-pressed={filterColor === c.id}
              >
                <span className="anno-dot__fill" />
              </button>
            ))}
          </div>
          {usedStyles.size > 1 && (
            <div className="anno-list__filter-group">
              {ANNOTATION_STYLES.filter((st) => usedStyles.has(st.id)).map((st) => (
                <button
                  key={st.id}
                  type="button"
                  className={`anno-chip${filterStyle === st.id ? " anno-chip--on" : ""}`}
                  onClick={() => setFilterStyle(filterStyle === st.id ? null : st.id)}
                  title={`Only ${st.label.toLowerCase()}s`}
                  aria-label={`Only ${st.label.toLowerCase()}s`}
                  aria-pressed={filterStyle === st.id}
                >
                  <StyleIcon style={st.id} size={13} />
                </button>
              ))}
            </div>
          )}
          {notedCount > 0 && (
            <button
              type="button"
              className={`anno-chip anno-chip--text${filterHasNote ? " anno-chip--on" : ""}`}
              onClick={() => setFilterHasNote((v) => !v)}
              aria-pressed={filterHasNote}
              title="Only annotations with a note"
            >
              <NoteIcon size={12} />
              Notes <span className="anno-chip__count">{notedCount}</span>
            </button>
          )}
          {authors.length > 1 && (
            <select
              className="anno-list__select"
              value={filterUser ?? ""}
              onChange={(e) => setFilterUser(e.target.value === "" ? null : e.target.value)}
              aria-label="Filter by author"
            >
              <option value="">Everyone</option>
              {authors.map(([uid, name]) => (
                <option key={uid} value={uid}>{name}</option>
              ))}
            </select>
          )}
          {filtersActive && (
            <button
              type="button"
              className="anno-list__clear"
              onClick={() => { setFilterColor(null); setFilterStyle(null); setFilterHasNote(false); setFilterUser(null); setSearchText(""); }}
            >
              Clear
            </button>
          )}
        </div>
      )}

      {selectedIds.size > 0 && (
        <div className="anno-list__bulk" role="toolbar" aria-label="Bulk actions">
          <span className="anno-list__bulk-count">{selectedIds.size} selected</span>
          <div className="anno-list__filter-group">
            {HIGHLIGHT_COLORS.map((c) => (
              <button
                key={c.id}
                type="button"
                className="anno-dot anno-dot--sm"
                style={{ ["--anno-dot-color" as string]: c.accent }}
                title={`Recolor to ${c.label.toLowerCase()}`}
                onClick={() => bulkRecolor(c.id)}
                aria-label={`Recolor selected to ${c.label.toLowerCase()}`}
              >
                <span className="anno-dot__fill" />
              </button>
            ))}
          </div>
          <div className="anno-seg anno-seg--sm">
            {ANNOTATION_STYLES.map((st) => (
              <button
                key={st.id}
                type="button"
                className="anno-seg__btn"
                title={`Restyle as ${st.label.toLowerCase()}`}
                onClick={() => bulkRestyle(st.id)}
                aria-label={`Restyle selected as ${st.label.toLowerCase()}`}
              >
                <StyleIcon style={st.id} size={13} />
              </button>
            ))}
          </div>
          <span className="anno-list__bulk-end">
            <button type="button" className="anno-list__btn anno-list__btn--danger" onClick={bulkDelete}>Delete</button>
            <button type="button" className="anno-list__btn" onClick={clearSelection}>Done</button>
          </span>
        </div>
      )}

      {displayHighlights.length === 0 && (
        <p className="anno-list__none">No annotations match these filters.</p>
      )}

      <ul className="anno-list__items">
        {displayHighlights.map((hl) => {
          const accent = colorDef(hl.color).accent;
          const isOwn = !currentEmail || !hl.user_id || hl.user_id === currentEmail;
          const selected = selectedIds.has(hl.id);
          const date = formatDate(hl.created_at);
          const showContext = hl.selected_text.length < CONTEXT_BELOW_LENGTH && (hl.context_before || hl.context_after);
          return (
            <li
              key={hl.id}
              className={`anno-item${selected ? " anno-item--selected" : ""}${selectedIds.size > 0 ? " anno-item--selecting" : ""}`}
              style={{ ["--anno-accent" as string]: accent }}
            >
              <div className="anno-item__head">
                {isOwn && (
                  <input
                    type="checkbox"
                    className="anno-item__check"
                    checked={selected}
                    onChange={() => toggleSelected(hl.id)}
                    aria-label="Select annotation"
                  />
                )}
                <span className="anno-item__badge" aria-hidden="true">
                  <StyleIcon style={hl.style} size={12} />
                </span>
                <button
                  type="button"
                  className="anno-item__where"
                  onClick={() => onNavigate?.(hl.page_number)}
                  disabled={!onNavigate}
                  title={onNavigate ? `Go to page ${hl.page_number}` : undefined}
                >
                  <span className="anno-item__kind">{styleDef(hl.style).label}</span>
                  <span className="anno-item__meta">
                    p.{hl.page_number}{date ? ` · ${date}` : ""}
                  </span>
                </button>
                {hl.user_name && (
                  <span className="anno-item__user" title={hl.user_name}>
                    {hl.user_avatar ? (
                      <img className="anno-item__avatar" src={avatarSrc(hl.user_avatar)} alt="" />
                    ) : (
                      <span className="anno-item__avatar anno-item__avatar--initial">{hl.user_name.charAt(0).toUpperCase()}</span>
                    )}
                    <span className="anno-item__user-name">{hl.user_name}</span>
                  </span>
                )}
                <div className="anno-item__tools">
                  {isOwn && (
                    <>
                      <div className="anno-item__tool-group" role="group" aria-label="Color">
                        {HIGHLIGHT_COLORS.map((c) => (
                          <button
                            key={c.id}
                            type="button"
                            className={`anno-dot anno-dot--sm${hl.color === c.id ? " anno-dot--on" : ""}`}
                            style={{ ["--anno-dot-color" as string]: c.accent }}
                            title={c.label}
                            onClick={() => handleColorChange(hl, c.id)}
                            aria-label={`Change color to ${c.label.toLowerCase()}`}
                            aria-pressed={hl.color === c.id}
                          >
                            <span className="anno-dot__fill" />
                          </button>
                        ))}
                      </div>
                      <div className="anno-seg anno-seg--sm" role="group" aria-label="Style">
                        {ANNOTATION_STYLES.map((st) => (
                          <button
                            key={st.id}
                            type="button"
                            className={`anno-seg__btn${hl.style === st.id ? " anno-seg__btn--on" : ""}`}
                            title={st.label}
                            aria-pressed={hl.style === st.id}
                            aria-label={`Draw as ${st.label.toLowerCase()}`}
                            onClick={() => handleStyleChange(hl, st.id)}
                          >
                            <StyleIcon style={st.id} size={12} />
                          </button>
                        ))}
                      </div>
                    </>
                  )}
                  <button type="button" className="anno-card__icon-btn" onClick={() => copyQuote(hl)} title="Copy quote" aria-label="Copy quote">
                    <CopyIcon size={13} />
                  </button>
                  {isOwn && (
                    <button
                      type="button"
                      className="anno-card__icon-btn anno-card__icon-btn--danger"
                      onClick={() => handleDelete(hl)}
                      title="Delete. Can be undone"
                      aria-label="Delete annotation"
                    >
                      <TrashIcon size={13} />
                    </button>
                  )}
                </div>
              </div>

              <button
                type="button"
                className="anno-item__quote"
                onClick={() => onNavigate?.(hl.page_number)}
                disabled={!onNavigate}
                title={onNavigate ? `Go to page ${hl.page_number}` : undefined}
              >
                {/* The context is the page text right beside the quote, spaces
                    included: "energy" + "-aware" stays one word. */}
                {showContext && hl.context_before && <span className="anno-item__context">…{hl.context_before.slice(-48)}{joinSpace(hl.context_before, hl.selected_text)}</span>}
                <span className={`anno-item__text anno-item__text--${hl.style}`} style={excerptStyle(hl)}>{hl.selected_text}</span>
                {showContext && hl.context_after && <span className="anno-item__context">{joinSpace(hl.selected_text, hl.context_after)}{hl.context_after.slice(0, 48)}…</span>}
              </button>

              {!isOwn ? (
                hl.note && <p className="anno-item__note anno-item__note--read">{hl.note}</p>
              ) : editingNoteId === hl.id ? (
                <div className="anno-item__note-edit">
                  <textarea
                    className="anno-card__note-field"
                    value={editingNoteText}
                    onChange={(e) => setEditingNoteText(e.target.value)}
                    rows={2}
                    placeholder="Add a note…"
                    aria-label="Note"
                    autoFocus
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) { e.preventDefault(); void saveNote(hl); }
                      if (e.key === "Escape") { e.stopPropagation(); setEditingNoteId(null); }
                    }}
                  />
                  <div className="anno-item__note-actions">
                    <button type="button" className="anno-list__btn" onClick={() => setEditingNoteId(null)}>Cancel</button>
                    <button type="button" className="anno-toolbar__apply" onClick={() => void saveNote(hl)}>
                      <CheckIcon size={13} /> Save
                    </button>
                  </div>
                </div>
              ) : (
                <button
                  type="button"
                  className={`anno-item__note${hl.note ? "" : " anno-item__note--empty"}`}
                  onClick={() => startEditNote(hl)}
                  title={hl.note ? "Edit note" : undefined}
                >
                  {hl.note || "Add a note…"}
                </button>
              )}
            </li>
          );
        })}
      </ul>

      {undoItem && (
        <div className="anno-toast anno-list__undo" role="status" aria-live="polite">
          <span className="anno-toast__text">Annotation deleted</span>
          <button type="button" className="anno-toast__btn" onClick={handleUndo}>Undo</button>
        </div>
      )}
    </div>
  );
}
