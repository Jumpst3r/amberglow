import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  type CitationLocale,
  type CitationMode,
  type CslItem,
  type DocumentStyleId,
  LOCATOR_LABELS,
  type LocatorLabel,
  renderCitedDocument,
  styleKind,
} from "../lib/csl";
import type { CitationApi, SearchHit } from "./api";
import type { DocHost, RefOptions } from "./host";
import { Icon } from "./icons";
import { type LibraryIndex, buildIndex, words } from "./libraryIndex";
import { NoticeTags, NoticeWarnings, type Notices } from "./notices";
import { type CitedPaper, type PreviewContext, citedPapers, insertCitation, previewCitation, previewContext, readCitation, updateCitation } from "./sync";
import { PaneLink } from "./ui";
import { type Run, appUrl, cslMeta, locatorShort, metaLine, noticeSummary, plural, shortCite, shortCiteCsl } from "./ui-helpers";

interface Props {
  host: DocHost;
  api: CitationApi;
  style: DocumentStyleId;
  locale: CitationLocale;
  busy: boolean;
  run: Run;
  fail: (err: unknown) => Promise<void>;
  /** Changes after every document action. */
  revision: number;
  /** An existing citation was opened for editing: the last action's message is stale. */
  onEditStart?: () => void;
  /** Papers the library could not supply at the last refresh. */
  stale: string[];
  /** Retractions and published versions, by document id. */
  notices: Notices;
  /** The document's style, by name, for the chip that opens Preferences. */
  styleLabel: string;
  onStyle: () => void;
}

/** A paper in the citation being written: one bubble in the bar. */
interface Picked {
  id: string;
  title: string;
  meta: string;
  short: string;
}

/** One row of the results under the bar. */
interface Option extends Picked {
  group: "document" | "recent" | "library";
  /** For papers this document already cites. */
  count?: number;
  stale?: boolean;
}

const PAGE = 20;
/** How old the library index may get before the pane reloads it on focus. */
const INDEX_TTL = 60_000;

// Each option is labelled with the citation it writes, rendered for the
// first paper; the words name it for screen readers and tooltips, and stand
// in until the rendering is ready, or where it would not fit (footnotes).
const MODES: { id: CitationMode; label: string; title: string }[] = [
  { id: "normal", label: "Standard", title: "Standard citation" },
  { id: "narrative", label: "In the sentence", title: "In the sentence: the author's name is part of it" },
  { id: "suppress-author", label: "Omit author", title: "Omit author: the sentence already names them" },
];

const GROUP_LABEL: Record<Option["group"], string> = {
  document: "Cited in this document",
  recent: "Recently added",
  library: "Your library",
};

function fromHit(h: SearchHit, group: Option["group"]): Option {
  return {
    id: h.id,
    title: h.description || "Untitled",
    meta: metaLine(h.authors, h.pub_year, h.venue),
    short: shortCite({ authors: h.authors, year: h.pub_year, title: h.description }),
    group,
  };
}

function fromCited(p: CitedPaper, stale: string[]): Option {
  const { title, meta } = cslMeta(p.item);
  return { id: p.id, title, meta, short: shortCiteCsl(p.item), group: "document", count: p.count, stale: stale.includes(p.id) };
}

function matches(o: Option, q: string): boolean {
  const hay = words(`${o.title} ${o.meta}`);
  return words(q).every((t) => hay.some((w) => w.startsWith(t)));
}

/**
 * Add/Edit Citation: the quick-format bar. Type to search, Enter adds the
 * highlighted paper as a bubble, Enter on an empty bar writes the citation.
 * Click a bubble for its page number, prefix and suffix. With the cursor in
 * a citation, the bar holds that citation and edits it.
 */
/** A page range ("12–15") never breaks at its dash. */
function keepRangesWhole(text: string) {
  return text.split(/(\d+[‐-―-]\d+)/).map((part, i) => (i % 2 ? <span key={i} className="cv__nobreak">{part}</span> : part));
}

export default function CiteView({ host, api, style, locale, busy, run, fail, revision, stale, notices, styleLabel, onStyle, onEditStart }: Props) {
  const [query, setQuery] = useState("");
  /** The server's answer, for a library too large to index here. */
  const [remote, setRemote] = useState<{ q: string; hits: SearchHit[] }>({ q: "", hits: [] });
  /** The whole library, searched here on every keystroke. */
  const [index, setIndex] = useState<{ index: LibraryIndex; truncated: boolean } | null | undefined>(undefined);
  const [recent, setRecent] = useState<SearchHit[]>([]);
  const [cited, setCited] = useState<CitedPaper[]>([]);
  const [limit, setLimit] = useState(PAGE);
  const [searching, setSearching] = useState(false);
  const [picked, setPicked] = useState<Picked[]>([]);
  const [refs, setRefs] = useState<Record<string, RefOptions>>({});
  const [mode, setMode] = useState<CitationMode>("normal");
  const [open, setOpen] = useState<string | null>(null);
  const [active, setActive] = useState(0);
  /** The citation under the cursor, being edited. */
  const [editing, setEditing] = useState<string | null>(null);
  const editingRef = useRef<string | null>(null);
  useEffect(() => { editingRef.current = editing; }, [editing]);
  const onEditStartRef = useRef(onEditStart);
  useEffect(() => { onEditStartRef.current = onEditStart; }, [onEditStart]);
  const [dirty, setDirty] = useState(false);
  /** Another citation holding the cursor while this one has unsaved edits. */
  const [elsewhere, setElsewhere] = useState<string | null>(null);
  const [preview, setPreview] = useState<string | null>(null);
  /** The first paper rendered in each mode, to label the mode switch. */
  const [modeText, setModeText] = useState<Partial<Record<CitationMode, string>>>({});
  /** Bumped while the user edits the document, so the cited list follows. */
  const [docGen, setDocGen] = useState(0);
  const [announce, setAnnounce] = useState("");
  /** Enter pressed while another change was being written: done after it. */
  const [queued, setQueued] = useState(false);
  const csl = useRef<Record<string, CslItem>>({});
  /** CSL fetched from the library this session, fresh enough to insert with. */
  const fresh = useRef<Record<string, CslItem>>({});
  const fetching = useRef<Record<string, Promise<void>>>({});
  const searchCache = useRef(new Map<string, SearchHit[]>());
  const searchSeq = useRef(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const bubbleRefs = useRef<Record<string, HTMLButtonElement | null>>({});

  const reset = useCallback(() => {
    setPicked([]);
    setRefs({});
    setMode("normal");
    setOpen(null);
    setEditing(null);
    setDirty(false);
    setElsewhere(null);
  }, []);

  // Bumped when the pane comes back into view, so papers added in the web
  // app meanwhile can be found.
  const [indexGen, setIndexGen] = useState(0);
  useEffect(() => {
    let last = Date.now();
    const again = () => {
      if (document.visibilityState === "hidden") return;
      setDocGen((g) => g + 1);
      if (Date.now() - last < INDEX_TTL) return;
      last = Date.now();
      setIndexGen((g) => g + 1);
    };
    window.addEventListener("focus", again);
    document.addEventListener("visibilitychange", again);
    return () => { window.removeEventListener("focus", again); document.removeEventListener("visibilitychange", again); };
  }, []);

  // The library's index: every search after it is local and instant.
  useEffect(() => {
    let live = true;
    searchCache.current.clear();
    api.index().then(
      (r) => {
        if (!live) return;
        setIndex({ index: buildIndex(r.entries), truncated: r.truncated });
        setRecent(r.entries.slice(0, 8));
      },
      () => {
        if (!live) return;
        setIndex(null);
        api.recent(8).then((h) => { if (live) setRecent(h); }, () => {});
      },
    );
    return () => { live = false; };
  }, [api, indexGen]);

  const q = query.trim();
  const local = useMemo(() => (index && q ? index.index.search(q, limit) : []), [index, q, limit]);
  // The server is asked when the index is missing or incomplete, or finds
  // nothing: the paper may have been added since the index was loaded.
  const needRemote = Boolean(q) && index !== undefined && (index === null || index.truncated || local.length === 0);

  useEffect(() => {
    if (!needRemote) { setSearching(false); return; }
    const key = `${limit}|${q}`;
    const cached = searchCache.current.get(key);
    if (cached) { setRemote({ q, hits: cached }); setSearching(false); return; }
    const seq = ++searchSeq.current;
    setSearching(true);
    const timer = setTimeout(() => {
      api.search(q, limit).then(
        (h) => {
          searchCache.current.set(key, h);
          if (seq === searchSeq.current) { setRemote({ q, hits: h }); setSearching(false); }
        },
        (err) => { if (seq === searchSeq.current) setSearching(false); void fail(err); },
      );
    }, 120);
    return () => clearTimeout(timer);
  }, [api, q, limit, needRemote, fail]);

  const hits = useMemo(() => {
    if (!needRemote) return local;
    // Local matches at once; the server's extras join them when they come.
    const seen = new Set(local.map((h) => h.id));
    return [...local, ...(remote.q === q ? remote.hits.filter((h) => !seen.has(h.id)) : [])];
  }, [needRemote, local, remote, q]);

  useEffect(() => { setLimit(PAGE); setActive(0); }, [query]);

  // This document's papers, offered first.
  useEffect(() => {
    let live = true;
    citedPapers(host).then((p) => { if (live) setCited(p); }, () => { if (live) setCited([]); });
    host.loadData().then((d) => { if (d) Object.assign(csl.current, d.items); }, () => {});
    return () => { live = false; };
  }, [host, revision, docGen]);

  /** Starts fetching papers' CSL as they are picked, for the preview and
   *  so inserting needs no round trip of its own. */
  const prefetch = useCallback((ids: string[]): Promise<void> => {
    const need = ids.filter((id) => !fresh.current[id] && !fetching.current[id]);
    if (need.length) {
      const p = api.fetchCsl(need).then(
        (r) => { Object.assign(fresh.current, r.items); Object.assign(csl.current, r.items); },
        () => {},
      ).finally(() => { for (const id of need) delete fetching.current[id]; });
      for (const id of need) fetching.current[id] = p;
    }
    return Promise.all(ids.map((id) => fetching.current[id])).then(() => {});
  }, [api]);

  /** Loads a citation in the document into the bar, to edit it. */
  const loadCitation = useCallback(async (id: string) => {
    const c = await readCitation(host, id).catch(() => null);
    if (!c) return;
    Object.assign(csl.current, c.items);
    // Another citation than the one just changed: the message about that one is stale.
    if (editingRef.current !== id) onEditStartRef.current?.();
    editingRef.current = id;
    setEditing(id);
    setDirty(false);
    setElsewhere(null);
    setPicked(c.docIds.map((docId) => ({ id: docId, ...cslMeta(c.items[docId]), short: shortCiteCsl(c.items[docId]) })));
    setRefs(c.refs ?? {});
    setMode(c.mode ?? "normal");
    setOpen(null);
  }, [host]);

  // Follow the cursor: inside a citation, the bar edits that citation.
  const checkCursor = useCallback(async () => {
    if (!host.citationAtCursor) return;
    const id = await host.citationAtCursor().catch(() => null);
    if (id === editing || !id) {
      setElsewhere(null);
      if (!id && editing && !dirty) reset();
      return;
    }
    // Unsaved changes are kept; the bar says it still edits the first one.
    if (dirty) {
      setElsewhere(editing ? id : null);
      return;
    }
    await loadCitation(id);
  }, [host, editing, dirty, reset, loadCitation]);

  // The listener stays put; it always calls the latest check.
  const checkRef = useRef(checkCursor);
  checkRef.current = checkCursor;
  useEffect(() => {
    void checkRef.current();
    if (!host.onSelectionChange) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    // Citations typed over or deleted by hand leave the list without any
    // action of ours: read it again once the editing pauses.
    let listTimer: ReturnType<typeof setTimeout> | undefined;
    const off = host.onSelectionChange(() => {
      clearTimeout(timer);
      timer = setTimeout(() => void checkRef.current(), 200);
      clearTimeout(listTimer);
      listTimer = setTimeout(() => setDocGen((g) => g + 1), 1000);
    });
    return () => { clearTimeout(timer); clearTimeout(listTimer); off(); };
  }, [host]);

  // The document's citations, read once per edit (and after each change the
  // pane makes), so the preview numbers the citation where it stands.
  const previewDoc = useRef<{ key: string; context: Promise<PreviewContext | null> } | null>(null);

  // A live preview of the citation in the document's style.
  useEffect(() => {
    if (picked.length === 0) { setPreview(null); return; }
    let live = true;
    const timer = setTimeout(async () => {
      try {
        await prefetch(picked.map((p) => p.id).filter((id) => !csl.current[id]));
        const ids = picked.map((p) => p.id).filter((id) => csl.current[id]);
        if (!ids.length) { if (live) setPreview(null); return; }
        const key = `${editing ?? ""}:${revision}`;
        if (previewDoc.current?.key !== key) previewDoc.current = { key, context: previewContext(host).catch(() => null) };
        const context = await previewDoc.current.context;
        const items = Object.fromEntries(ids.map((id) => [id, { ...csl.current[id], id }]));
        const input = { docIds: ids, mode, refs: Object.fromEntries(ids.map((id) => [id, refs[id] ?? {}])) };
        let text: string | null;
        if (context) {
          text = await previewCitation(context, editing, input, items, style, locale);
        } else {
          const r = await renderCitedDocument(
            Object.values(items),
            [{ id: "preview", mode, items: ids.map((id) => ({ id, ...refs[id] })), noteIndex: styleKind(style) === "note" ? 1 : undefined }],
            style,
            { locale },
          );
          text = r.citations.preview ?? null;
        }
        if (live) setPreview(text);
      } catch {
        if (live) setPreview(null);
      }
    }, 60);
    return () => { live = false; clearTimeout(timer); };
  }, [host, prefetch, picked, refs, mode, style, locale, editing, revision]);

  // The mode switch's labels: the first paper as each mode writes it.
  const firstId = picked[0]?.id;
  const [firstReady, setFirstReady] = useState(false);
  useEffect(() => { setFirstReady(Boolean(firstId && csl.current[firstId])); }, [firstId, preview]);
  useEffect(() => {
    setModeText({});
    if (!firstId || !firstReady || styleKind(style) === "note") return;
    let live = true;
    const item = { ...csl.current[firstId], id: firstId };
    Promise.all(MODES.map((m) =>
      renderCitedDocument([item], [{ id: "m", mode: m.id, items: [{ id: firstId }] }], style, { locale })
        .then((r) => [m.id, r.citations.m ?? ""] as const),
    )).then(
      (all) => { if (live) setModeText(Object.fromEntries(all.filter(([, t]) => t))); },
      () => {},
    );
    return () => { live = false; };
  }, [firstId, firstReady, style, locale]);

  const options: Option[] = useMemo(() => {
    const doc = cited.map((p) => fromCited(p, stale)).filter((o) => !q || matches(o, q));
    const inDoc = new Set(doc.map((o) => o.id));
    const rest = (q ? hits.map((h) => fromHit(h, "library")) : recent.map((h) => fromHit(h, "recent"))).filter((o) => !inDoc.has(o.id));
    return [...(q ? doc : doc.slice(0, 5)), ...rest];
  }, [q, cited, stale, hits, recent]);

  useEffect(() => { if (active >= options.length) setActive(Math.max(0, options.length - 1)); }, [options.length, active]);

  const add = (o: Picked) => {
    if (picked.some((x) => x.id === o.id)) {
      setAnnounce(`${o.short} is already in this citation.`);
      return;
    }
    const next = [...picked, { id: o.id, title: o.title, meta: o.meta, short: o.short }];
    setPicked(next);
    setDirty(true);
    setQuery("");
    void prefetch([o.id]);
    setAnnounce(`Added ${o.short}. ${plural(next.length, "paper")} in this citation.`);
    inputRef.current?.focus();
  };

  const remove = (id: string) => {
    const p = picked.find((x) => x.id === id);
    const next = picked.filter((x) => x.id !== id);
    setPicked(next);
    setDirty(true);
    if (open === id) setOpen(null);
    setAnnounce(`Removed ${p?.short ?? "paper"}. ${plural(next.length, "paper")} in this citation.`);
    inputRef.current?.focus();
  };

  const setRef = (id: string, patch: RefOptions) => {
    setDirty(true);
    setRefs((cur) => ({ ...cur, [id]: { ...cur[id], ...patch } }));
  };

  const input = () => ({ docIds: picked.map((p) => p.id), mode, refs });

  const commit = () => {
    if (picked.length === 0) return;
    if (busy) {
      setQueued(true);
      setAnnounce("This citation goes in as soon as the current change is written.");
      return;
    }
    setQueued(false);
    if (editing) {
      void run("Updating the citation…", async () => {
        await updateCitation(host, api, editing, input());
        setDirty(false);
        setOpen(null);
        return "Citation updated.";
      });
    } else {
      // The bar clears at once, ready for the next citation, while Word
      // writes this one; it comes back should the insert fail.
      const was = { picked, refs, mode };
      const docIds = picked.map((p) => p.id);
      reset();
      setQuery("");
      inputRef.current?.focus();
      void run("Inserting…", async () => {
        try {
          await prefetch(docIds);
          const r = await insertCitation(host, api, { docIds, mode: was.mode, refs: was.refs }, fresh.current);
          // Where Word can, the insert handed the keyboard back to the
          // document; elsewhere the pane keeps it, so say where to click.
          const next = r.caretInside
            ? " Press → in the document to step out of the citation before typing."
            : host.returnsFocus ? "" : " Click in the document to keep writing.";
          return `Citation added (${r.citations} in the document).${next}${noticeSummary(docIds, notices)}`;
        } catch (err) {
          setPicked(was.picked);
          setRefs(was.refs);
          setMode(was.mode);
          setDirty(true);
          throw err;
        }
      });
    }
  };

  // The queued commit runs once the action ahead of it is done.
  const commitRef = useRef(commit);
  commitRef.current = commit;
  useEffect(() => {
    if (queued && !busy) commitRef.current();
  }, [queued, busy]);

  const cancel = () => {
    setQueued(false);
    reset();
    setQuery("");
    inputRef.current?.focus();
  };

  const onInputKey = (e: React.KeyboardEvent<HTMLInputElement>) => {
    const empty = e.currentTarget.value === "";
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive((a) => Math.min(a + 1, options.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((a) => Math.max(a - 1, 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (!empty && options[active]) add(options[active]);
      else if (empty) commit();
    } else if (e.key === "Backspace" && empty && picked.length) {
      e.preventDefault();
      bubbleRefs.current[picked[picked.length - 1].id]?.focus();
    } else if (e.key === "ArrowLeft" && empty && picked.length && e.currentTarget.selectionStart === 0) {
      bubbleRefs.current[picked[picked.length - 1].id]?.focus();
    } else if (e.key === "Escape") {
      if (open) setOpen(null);
      else setQuery("");
    }
  };

  const onBubbleKey = (e: React.KeyboardEvent, i: number) => {
    const id = picked[i].id;
    if (e.key === "ArrowLeft" && i > 0) bubbleRefs.current[picked[i - 1].id]?.focus();
    else if (e.key === "ArrowRight") {
      if (i < picked.length - 1) bubbleRefs.current[picked[i + 1].id]?.focus();
      else inputRef.current?.focus();
    } else if (e.key === "Backspace" || e.key === "Delete") {
      e.preventDefault();
      remove(id);
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      setOpen(id);
    } else if (e.key === "Escape") {
      setOpen(null);
      inputRef.current?.focus();
    }
  };

  // Where leaving out the author changes nothing ([1] either way), the
  // option is dropped rather than offered as a no-op.
  const modes = MODES.filter((m) =>
    !(m.id === "suppress-author" && mode !== m.id && modeText.normal && modeText.normal === modeText["suppress-author"]));
  const openPaper = picked.find((p) => p.id === open);
  const openCited = cited.find((c) => c.id === open);
  const pickedIds = new Set(picked.map((p) => p.id));
  const activeId = options[active] ? `opt-${options[active].id}` : undefined;

  return (
    <div className="cv">
      <div className="cv__compose">
        <div className="cv__eyebrow">
          <h1 className="cv__heading">{editing ? "Edit citation" : "Add citation"}</h1>
          <button
            type="button"
            className="pill"
            onClick={onStyle}
            title="Change the citation style"
            aria-label={`Citation style: ${styleLabel}. Change in Document Preferences`}
          >
            <span className="pill__text">{styleLabel}</span>
            <Icon name="chevron" className="pill__chev" />
          </button>
        </div>

        {elsewhere && (
          <div className="cv__notice" role="status">
            <span>The cursor is in another citation. This one has unsaved changes.</span>
            <button type="button" className="cv__textbtn" onClick={() => void loadCitation(elsewhere)}>Edit that one</button>
          </div>
        )}

        {/* The quick-format bar: bubbles and the search box share one field. */}
        <div
          className={`qf${picked.length ? " qf--filled" : ""}${editing ? " qf--editing" : ""}`}
          onMouseDown={(e) => { if (e.target === e.currentTarget) { e.preventDefault(); inputRef.current?.focus(); } }}
        >
          <span className="qf__icon" aria-hidden="true"><Icon name="search" /></span>
          <ul className="qf__bubbles" aria-label="Papers in this citation">
            {picked.map((p, i) => {
              const r = refs[p.id] ?? {};
              const loc = locatorShort(r.label, r.locator);
              const extra = Boolean(r.prefix || r.suffix);
              return (
                <li key={p.id}>
                  <button
                    ref={(el) => { bubbleRefs.current[p.id] = el; }}
                    type="button"
                    className={`qf__bubble${open === p.id ? " qf__bubble--open" : ""}`}
                    aria-expanded={open === p.id}
                    aria-controls="qf-detail"
                    aria-label={`${p.short}${loc ? `, ${loc}` : ""}. Press Down for page and wording, Backspace to remove.`}
                    title={p.title}
                    onClick={() => setOpen((o) => (o === p.id ? null : p.id))}
                    onKeyDown={(e) => onBubbleKey(e, i)}
                  >
                    {r.prefix && <span className="qf__affix">{r.prefix}</span>}
                    <span className="qf__short">{p.short}</span>
                    {loc && <span className="qf__loc">{loc}</span>}
                    {extra && !r.prefix && <span className="qf__affix">…</span>}
                    <Icon name="chevron" className="qf__chev" />
                  </button>
                </li>
              );
            })}
          </ul>
          <input
            ref={inputRef}
            className="qf__input"
            type="text"
            role="combobox"
            aria-expanded={options.length > 0}
            aria-controls="qf-results"
            aria-activedescendant={activeId}
            aria-autocomplete="list"
            aria-label={picked.length ? "Add another paper, or press Enter to finish" : "Search your library to cite a paper"}
            placeholder={picked.length ? (editing ? "Add a paper…" : "Add another…") : "Title, author, year…"}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={onInputKey}
            autoFocus
          />
          {searching && <span className="qf__spin" aria-hidden="true" />}
        </div>

        <NoticeWarnings host={host} papers={picked} notices={notices} />

        {/* One paper: its page right here. Several: each bubble has its own. */}
        {picked.length === 1 && !openPaper && (() => {
          const p = picked[0];
          const label = refs[p.id]?.label ?? "page";
          return (
            <div className="qf-loc">
              <select
                className="ctl qf-loc__label"
                aria-label={`Locator type for ${p.short}`}
                value={label}
                onChange={(e) => setRef(p.id, { label: e.target.value as LocatorLabel })}
              >
                {LOCATOR_LABELS.map((l) => <option key={l.id} value={l.id}>{l.label}</option>)}
              </select>
              <input
                className="ctl qf-loc__value"
                placeholder="e.g. 12-15"
                aria-label={`${LOCATOR_LABELS.find((l) => l.id === label)?.label} for ${p.short}`}
                value={refs[p.id]?.locator ?? ""}
                onChange={(e) => setRef(p.id, { locator: e.target.value })}
                onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); commit(); } }}
              />
              <button type="button" className="cv__textbtn" onClick={() => setOpen(p.id)}>Prefix, suffix…</button>
            </div>
          );
        })()}
        {picked.length > 1 && !openPaper && (
          <p className="qf-hint">Click a paper above to add its page.</p>
        )}

        {openPaper && (
          <div id="qf-detail" className="qf-detail" role="group" aria-label={`Page and wording for ${openPaper.short}`}>
            <div className="qf-detail__head">
              <div className="qf-detail__paper">
                <span className="qf-detail__title">{openPaper.title}</span>
                {openPaper.meta && <span className="qf-detail__meta">{openPaper.meta}</span>}
              </div>
              <button type="button" className="iconbtn" aria-label="Close" onClick={() => { setOpen(null); bubbleRefs.current[openPaper.id]?.focus(); }}>
                <Icon name="close" />
              </button>
            </div>
            <div className="qf-detail__grid">
              <label className="fld fld--label">
                <span className="fld__name">Locator</span>
                <select
                  className="ctl"
                  value={refs[openPaper.id]?.label ?? "page"}
                  onChange={(e) => setRef(openPaper.id, { label: e.target.value as LocatorLabel })}
                >
                  {LOCATOR_LABELS.map((l) => <option key={l.id} value={l.id}>{l.label}</option>)}
                </select>
              </label>
              <label className="fld">
                <span className="fld__name fld__name--ghost" aria-hidden="true">&nbsp;</span>
                <input
                  className="ctl"
                  placeholder="12-15"
                  aria-label={`${LOCATOR_LABELS.find((l) => l.id === (refs[openPaper.id]?.label ?? "page"))?.label} for ${openPaper.short}`}
                  value={refs[openPaper.id]?.locator ?? ""}
                  onChange={(e) => setRef(openPaper.id, { locator: e.target.value })}
                  onKeyDown={(e) => { if (e.key === "Enter") { setOpen(null); inputRef.current?.focus(); } }}
                  autoFocus
                />
              </label>
              <label className="fld">
                <span className="fld__name">Prefix</span>
                <input
                  className="ctl"
                  placeholder="see"
                  value={refs[openPaper.id]?.prefix ?? ""}
                  onChange={(e) => setRef(openPaper.id, { prefix: e.target.value })}
                />
              </label>
              <label className="fld">
                <span className="fld__name">Suffix</span>
                <input
                  className="ctl"
                  placeholder="for a review"
                  value={refs[openPaper.id]?.suffix ?? ""}
                  onChange={(e) => setRef(openPaper.id, { suffix: e.target.value })}
                />
              </label>
            </div>
            <div className="qf-detail__foot">
              {!stale.includes(openPaper.id) && (
                <PaneLink host={host} href={appUrl(`/library/doc/${encodeURIComponent(openPaper.id)}`)}>Open in library</PaneLink>
              )}
              {openCited && host.selectCitation && (
                <button type="button" className="cv__textbtn" onClick={() => void host.selectCitation!(openCited.firstCluster)}>
                  First citation
                </button>
              )}
              <button type="button" className="cv__textbtn cv__textbtn--danger" onClick={() => remove(openPaper.id)}>Remove</button>
            </div>
          </div>
        )}

        {picked.length > 0 && (
          <>
            <div className="seg" role="radiogroup" aria-label="How the citation reads">
              {modes.map((m) => {
                const text = modeText[m.id];
                return (
                  <button
                    key={m.id}
                    type="button"
                    role="radio"
                    aria-checked={mode === m.id}
                    aria-label={text ? `${m.label}: ${text}` : m.label}
                    className={`seg__opt${mode === m.id ? " seg__opt--on" : ""}${text ? " seg__opt--cite" : ""}`}
                    title={text ? `${m.title}: ${text}` : m.title}
                    onClick={() => { setMode(m.id); setDirty(true); }}
                  >
                    {text || m.label}
                  </button>
                );
              })}
            </div>
            <div className="cv__preview" aria-live="polite">
              <span className="cv__preview-k">Preview</span>
              <span className="cv__preview-v">{preview ? keepRangesWhole(preview) : "…"}</span>
            </div>
            <div className="cv__actions">
              <button
                type="button"
                className="btn btn--primary"
                disabled={queued || (editing !== null && !dirty)}
                onClick={commit}
              >
                {queued ? "Waiting…" : editing ? "Update citation" : "Insert citation"}
                <kbd className="btn__kbd" aria-hidden="true">↵</kbd>
              </button>
              <button type="button" className="btn btn--ghost" onClick={cancel}>
                {editing ? "Done" : "Clear"}
              </button>
            </div>
            {editing && host.selectCitation && (
              <button type="button" className="cv__textbtn cv__show" onClick={() => void host.selectCitation!(editing)}>Show in document</button>
            )}
          </>
        )}
      </div>

      <p className="sr-only" aria-live="polite">{announce}</p>

      <ul id="qf-results" className="results" role="listbox" aria-label={q ? "Search results" : "Suggestions"}>
        {options.map((o, i) => {
          const showHead = i === 0 || options[i - 1].group !== o.group;
          const on = pickedIds.has(o.id);
          return (
            <li key={`${o.group}-${o.id}`} role="presentation">
              {showHead && (
                <div className="results__head" role="presentation">
                  <span>{GROUP_LABEL[o.group]}</span>
                  {o.group === "document" && <span className="results__count">{cited.length}</span>}
                </div>
              )}
              <div
                id={`opt-${o.id}`}
                role="option"
                aria-selected={i === active}
                className={`hit${i === active ? " hit--active" : ""}${on ? " hit--on" : ""}`}
                onMouseDown={(e) => e.preventDefault()}
                onMouseEnter={() => setActive(i)}
                onClick={() => (on ? remove(o.id) : add(o))}
              >
                <span className="hit__mark" aria-hidden="true">
                  <Icon name={on ? "check" : "plus"} />
                </span>
                <span className="hit__body">
                  <span className="hit__title" title={o.title}>{o.title}</span>
                  <span className="hit__meta">
                    {o.meta}
                    {o.count && o.count > 1 ? <span className="hit__times"> · cited {o.count}×</span> : null}
                  </span>
                  {o.stale && (
                    <span className="tag" title="Your library could not supply this paper; the details saved in the document are used.">
                      Not in your library
                    </span>
                  )}
                  <NoticeTags notice={notices[o.id]} />
                </span>
              </div>
            </li>
          );
        })}
        {q && !searching && options.length === 0 && (
          <li className="results__empty" role="presentation">No papers match “{q}”.</li>
        )}
        {!q && options.length === 0 && (
          <li className="results__empty" role="presentation">Search by title, author, venue or year.</li>
        )}
      </ul>
      {q && hits.length >= limit && (
        <button type="button" className="cv__more" onClick={() => setLimit((l) => l + PAGE * 2)}>Show more results</button>
      )}

      {!picked.length && !q && (
        <p className="cv__tips">
          <span><kbd>↑</kbd> <kbd>↓</kbd> choose</span>
          <span><kbd>↵</kbd> add</span>
          <span><kbd>↵</kbd> again to insert</span>
          <span>Click a paper's bubble for pages</span>
        </p>
      )}
    </div>
  );
}
