import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useSwipeDismiss } from "../../hooks/useSwipeDismiss";
import { authFetch } from "../../lib/authFetch";
import { type CitationStyleId, type CslItem, renderBibliographyText } from "../../lib/csl";
import { downloadText } from "../../lib/download";
import { DATA_EXPORT_FORMATS, STYLED_EXPORT_FORMATS } from "../../lib/exportFormats";
import type { Tag, UserDocument } from "../../types/library";

/**
 * The selection bar's citation, tagging and housekeeping actions.
 *
 * Cite copies or downloads a bibliography of exactly the selected papers —
 * "the .bib for these six" without making a collection for them first. Tag
 * adds or removes a tag across the selection, leaving every paper's other tags
 * alone. The rest are the per-paper actions that are tedious one at a time:
 * the read-later shelf and a metadata refetch.
 *
 * A desktop shows Cite, Tag and an overflow as three buttons. A phone docks the
 * selection actions in a fixed bar along the bottom, where three more buttons
 * do not fit, so it gets one "More" that opens all of it as a sheet.
 */

interface Props {
  selectedIds: string[];
  documents: UserDocument[];
  allTags: Tag[];
  isPhone: boolean;
  onDocumentsChange: () => void;
  onTagsChange: () => void;
}

type Panel = null | "cite" | "tag" | "more" | "sheet";

async function fetchSelection(ids: string[], format: string): Promise<Response> {
  const res = await authFetch(`/api/user/documents/bib?format=${format}`, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ doc_ids: ids }),
  });
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    throw new Error(data.error ?? "Couldn't finish that. Try again.");
  }
  return res;
}

const EXTENSIONS: Record<string, string> = { bibtex: "bib", csl: "json", ris: "ris" };

export default function BulkSelectionActions({ selectedIds, documents, allTags, isPhone, onDocumentsChange, onTagsChange }: Props) {
  const [panel, setPanel] = useState<Panel>(null);
  const [status, setStatus] = useState<{ text: string; error?: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const [newTag, setNewTag] = useState("");
  const wrapRef = useRef<HTMLDivElement>(null);
  // The phone sheet is portalled to <body>, outside wrapRef.
  const sheetRef = useRef<HTMLDivElement | null>(null);
  // The sheet closes like every other one: pushed down, or by the back gesture.
  const closeSheet = useCallback(() => setPanel(null), []);
  const swipeRef = useSwipeDismiss<HTMLDivElement>({ onDismiss: closeSheet, enabled: isPhone && panel === "sheet" });
  const count = selectedIds.length;

  // Close on a click outside, or Escape — the selection itself stays.
  useEffect(() => {
    if (!panel) return;
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node;
      if (wrapRef.current?.contains(t) || sheetRef.current?.contains(t)) return;
      setPanel(null);
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") { e.stopPropagation(); setPanel(null); } };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey, true);
    return () => { document.removeEventListener("mousedown", onDown); document.removeEventListener("keydown", onKey, true); };
  }, [panel]);

  const selectedDocs = useMemo(() => {
    const ids = new Set(selectedIds);
    return documents.filter((d) => ids.has(d.id));
  }, [documents, selectedIds]);

  // How many of the selected papers carry each tag: all, some or none.
  const tagCounts = useMemo(() => {
    const m = new Map<string, number>();
    for (const d of selectedDocs) for (const t of d.tags ?? []) m.set(t.id, (m.get(t.id) ?? 0) + 1);
    return m;
  }, [selectedDocs]);

  const allReadLater = selectedDocs.length > 0 && selectedDocs.every((d) => d.read_later);

  const run = async (label: string, fn: () => Promise<string | void>) => {
    if (busy) return;
    setBusy(true);
    setStatus({ text: label });
    try {
      const done = await fn();
      setStatus(done ? { text: done } : null);
    } catch (err) {
      setStatus({ text: err instanceof Error ? err.message : "Couldn't finish that. Try again.", error: true });
    } finally {
      setBusy(false);
    }
  };

  const copyBibtex = () => run("Copying…", async () => {
    const res = await fetchSelection(selectedIds, "bibtex");
    await navigator.clipboard.writeText(await res.text());
    return `Copied BibTeX for ${count} paper${count === 1 ? "" : "s"}.`;
  });

  const downloadData = (format: string) => run("Preparing…", async () => {
    const res = await fetchSelection(selectedIds, format);
    downloadText(await res.text(), `selection.${EXTENSIONS[format] ?? "txt"}`);
    return "Downloaded.";
  });

  const styled = (style: CitationStyleId, mode: "copy" | "download") => run("Formatting…", async () => {
    const res = await fetchSelection(selectedIds, "csl");
    const entries = await renderBibliographyText((await res.json()) as CslItem[], style);
    const text = entries.join("\n") + "\n";
    if (mode === "copy") {
      await navigator.clipboard.writeText(text);
      return "Copied.";
    }
    downloadText(text, `selection-${style}.txt`);
    return "Downloaded.";
  });

  const updateTags = (add: string[], remove: string[]) => run("Updating tags…", async () => {
    const res = await authFetch("/api/user/documents/tags/bulk", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ doc_ids: selectedIds, add, remove }),
    });
    if (!res.ok) throw new Error("Couldn't update tags.");
    onDocumentsChange();
  });

  const createTag = () => {
    const name = newTag.trim();
    if (!name) return;
    void run("Creating tag…", async () => {
      const res = await authFetch("/api/user/tags", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name, color: "" }),
      });
      if (!res.ok) throw new Error("Couldn't create that tag.");
      const tag: Tag = await res.json();
      const add = await authFetch("/api/user/documents/tags/bulk", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ doc_ids: selectedIds, add: [tag.id] }),
      });
      if (!add.ok) throw new Error("Couldn't apply the new tag.");
      setNewTag("");
      onTagsChange();
      onDocumentsChange();
    });
  };

  const setReadLater = (on: boolean) => run("Updating…", async () => {
    const res = await authFetch("/api/user/documents/read-later/bulk", {
      method: "PUT",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ doc_ids: selectedIds, read_later: on }),
    });
    if (!res.ok) throw new Error("Couldn't update read later.");
    onDocumentsChange();
    return on ? "Added to read later." : "Removed from read later.";
  });

  // One paper at a time, through the same endpoint the paper's own menu uses,
  // so its per-paper 24-hour throttle and rate limit apply unchanged.
  const refetch = () => run("Refetching…", async () => {
    let done = 0;
    let refreshed = 0;
    for (const id of selectedIds) {
      setStatus({ text: `Refetching ${done + 1} of ${count}…` });
      const res = await authFetch(`/api/user/documents/${encodeURIComponent(id)}/refetch-metadata`, {
        method: "POST", credentials: "include",
      });
      const text = res.ok ? await res.text() : "";
      if (/"refreshed":\s*true/.test(text)) refreshed++;
      done++;
    }
    onDocumentsChange();
    const skipped = count - refreshed;
    return `Updated ${refreshed} of ${count}${skipped > 0 ? ` (${skipped} unchanged, without a DOI, or refreshed in the last 24 h)` : ""}.`;
  });

  const disabled = count === 0;

  const citeSection = (
    <div className="bulk-actions__section" role="group" aria-label="Cite">
      <div className="bulk-actions__heading">Cite {count} paper{count === 1 ? "" : "s"}</div>
      <button type="button" className="bulk-actions__item" onClick={copyBibtex} disabled={busy}>
        <span className="bulk-actions__label">Copy BibTeX</span>
        <span className="bulk-actions__hint">For LaTeX</span>
      </button>
      {STYLED_EXPORT_FORMATS.map((f) => (
        <div key={f.id} className="bulk-actions__row">
          <button type="button" className="bulk-actions__item" onClick={() => styled(f.id, "copy")} disabled={busy}>
            <span className="bulk-actions__label">Copy {f.label}</span>
          </button>
          <button type="button" className="bulk-actions__aside" onClick={() => styled(f.id, "download")} disabled={busy} title={`Download as ${f.label} (.txt)`} aria-label={`Download as ${f.label}`}>
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" /><polyline points="7 10 12 15 17 10" /><line x1="12" y1="15" x2="12" y2="3" /></svg>
          </button>
        </div>
      ))}
      <div className="bulk-actions__divider" role="separator" />
      {DATA_EXPORT_FORMATS.map((f) => (
        <button key={f.id} type="button" className="bulk-actions__item" onClick={() => downloadData(f.id)} disabled={busy}>
          <span className="bulk-actions__label">Download {f.label}</span>
          <span className="bulk-actions__hint">{f.hint}</span>
        </button>
      ))}
    </div>
  );

  const tagSection = (
    <div className="bulk-actions__section" role="group" aria-label="Tags">
      <div className="bulk-actions__heading">Tag {count} paper{count === 1 ? "" : "s"}</div>
      {allTags.length === 0 && <p className="bulk-actions__empty">No tags yet. Create one below.</p>}
      <div className="bulk-actions__tags">
        {allTags.map((t) => {
          const n = tagCounts.get(t.id) ?? 0;
          const state = n === 0 ? "none" : n >= selectedDocs.length ? "all" : "some";
          return (
            <button
              key={t.id}
              type="button"
              role="menuitemcheckbox"
              aria-checked={state === "all" ? true : state === "some" ? "mixed" : false}
              className={`bulk-actions__tag bulk-actions__tag--${state}`}
              disabled={busy}
              onClick={() => (state === "all" ? updateTags([], [t.id]) : updateTags([t.id], []))}
              title={state === "all" ? `Remove "${t.name}" from all selected` : `Add "${t.name}" to all selected`}
            >
              <span className="bulk-actions__tag-check" aria-hidden="true">{state === "all" ? "✓" : state === "some" ? "–" : ""}</span>
              <span className="bulk-actions__tag-dot" style={{ background: t.color || "var(--text-tertiary)" }} aria-hidden="true" />
              <span className="bulk-actions__label">{t.name}</span>
            </button>
          );
        })}
      </div>
      <form className="bulk-actions__new-tag" onSubmit={(e) => { e.preventDefault(); createTag(); }}>
        <input
          type="text"
          value={newTag}
          onChange={(e) => setNewTag(e.target.value)}
          placeholder="New tag"
          aria-label="New tag name"
          maxLength={60}
        />
        <button type="submit" disabled={busy || !newTag.trim()}>Add</button>
      </form>
    </div>
  );

  const moreSection = (
    <div className="bulk-actions__section" role="group" aria-label="More">
      <button type="button" className="bulk-actions__item" onClick={() => setReadLater(!allReadLater)} disabled={busy}>
        <span className="bulk-actions__label">{allReadLater ? "Remove from read later" : "Add to read later"}</span>
      </button>
      <button type="button" className="bulk-actions__item" onClick={refetch} disabled={busy}>
        <span className="bulk-actions__label">Refetch metadata</span>
        <span className="bulk-actions__hint">References, citations</span>
      </button>
    </div>
  );

  const statusLine = status && (
    <p className={`bulk-actions__status${status.error ? " bulk-actions__status--error" : ""}`} role="status">{status.text}</p>
  );

  const toggle = (p: Panel) => {
    setStatus(null);
    setPanel((cur) => (cur === p ? null : p));
  };

  if (isPhone) {
    return (
      <div ref={wrapRef} className="bulk-actions bulk-actions--phone">
        <button className="lib-bulk-bar__btn" disabled={disabled} onClick={() => toggle("sheet")} aria-expanded={panel === "sheet"} title="Cite, tag and more">
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="5" cy="12" r="1" /><circle cx="12" cy="12" r="1" /><circle cx="19" cy="12" r="1" /></svg>
          <span className="lib-bulk-bar__label">More</span>
        </button>
        {/* Portalled to <body> like the dock it opens from, so no ancestor
            can become the containing block that pins a fixed sheet. */}
        {panel === "sheet" && createPortal(
          <>
            <div className="bulk-actions__backdrop" onClick={() => setPanel(null)} aria-hidden="true" />
            <div ref={(node) => { sheetRef.current = node; swipeRef.current = node; }} className="bulk-actions__panel bulk-actions__panel--sheet" role="menu">
              <div className="sheet-grab" data-sheet-handle aria-hidden="true" />
              <div className="ctree-menu__title bulk-actions__sheet-title">{selectedIds.length} selected</div>
              {statusLine}
              {citeSection}
              {tagSection}
              {moreSection}
            </div>
          </>,
          document.body,
        )}
      </div>
    );
  }

  return (
    <div ref={wrapRef} className="bulk-actions">
      <button className={`lib-bulk-bar__btn${panel === "cite" ? " lib-bulk-bar__btn--active" : ""}`} disabled={disabled} onClick={() => toggle("cite")} aria-expanded={panel === "cite"} aria-haspopup="menu" title="Copy or download a bibliography of the selected papers">
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M3 21c3-3 3-6 3-9V5h6v7c0 3 0 6-3 9" /><path d="M13 21c3-3 3-6 3-9V5h6v7c0 3 0 6-3 9" /></svg>
        <span className="lib-bulk-bar__label">Cite</span>
      </button>
      <button className={`lib-bulk-bar__btn${panel === "tag" ? " lib-bulk-bar__btn--active" : ""}`} disabled={disabled} onClick={() => toggle("tag")} aria-expanded={panel === "tag"} aria-haspopup="menu" title="Add or remove tags on the selected papers">
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M20.59 13.41l-7.17 7.17a2 2 0 0 1-2.83 0L2 12V2h10l8.59 8.59a2 2 0 0 1 0 2.82z" /><line x1="7" y1="7" x2="7.01" y2="7" /></svg>
        <span className="lib-bulk-bar__label">Tag</span>
      </button>
      <button className={`lib-bulk-bar__btn${panel === "more" ? " lib-bulk-bar__btn--active" : ""}`} disabled={disabled} onClick={() => toggle("more")} aria-expanded={panel === "more"} aria-haspopup="menu" title="More actions" aria-label="More actions">
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="5" cy="12" r="1" /><circle cx="12" cy="12" r="1" /><circle cx="19" cy="12" r="1" /></svg>
      </button>
      {panel && panel !== "sheet" && (
        <div className={`bulk-actions__panel bulk-actions__panel--${panel}`} role="menu">
          {panel === "cite" ? citeSection : panel === "tag" ? tagSection : moreSection}
          {statusLine}
        </div>
      )}
    </div>
  );
}
