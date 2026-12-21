import { useEffect, useRef, useState } from "react";
import { retractionFact, retractionTitle } from "../../lib/retraction";
import type { Retraction } from "../../types/library";
import { authFetch } from "../../lib/authFetch";
import { downloadText } from "../../lib/download";
import { useBackDismiss } from "../../hooks/useBackDismiss";
import { useIsPhone } from "../../hooks/useMediaQuery";
import {
  type CslItem,
  type DocumentStyleId,
  type RenderedBibliography,
  STYLES,
  type StyleIndex,
  type StyleKind,
  isCitationStyle,
  isDocumentStyle,
  loadStyleIndex,
  loadStyleMeta,
  renderBibliography,
  searchStyles,
  styleMeta,
} from "../../lib/csl";

interface CitePopoverProps {
  // The server-rendered BibTeX, shown as is on the BibTeX tab. It is refetched
  // whenever a citation-relevant field changes, so it also tells the popover
  // when to refetch the CSL-JSON the styled tabs render from.
  bibtex: string;
  loading: boolean;
  bibUrl: string; // /api/user/documents/:id/bib
  /** Saves a new cite key; resolves to an error message, or null on success.
   *  Omitted when the viewer may not edit the paper. */
  onCiteKeySave?: (key: string) => Promise<string | null>;
  onClose: () => void;
  /** The notice on the paper, if it has been retracted or questioned. Citing
   *  it is still allowed; the popover just says so first. */
  retraction?: Retraction | null;
}

/** A style, BibTeX, or "more": the style search, before any style is picked there. */
type Tab = DocumentStyleId | "bibtex" | "more";

// The last style chosen is remembered per browser, so someone writing an IEEE
// paper is not sent back to APA every time. So is the one picked under
// "More" (a journal's style), which keeps a tab of its own.
const STYLE_KEY = "cite-popover-style";
const EXTRA_KEY = "cite-popover-extra-style";

function readStored(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    // Storage blocked: nothing remembered.
    return null;
  }
}

function initialExtra(): DocumentStyleId | null {
  const saved = readStored(EXTRA_KEY);
  return isDocumentStyle(saved) && !isCitationStyle(saved) ? saved : null;
}

function initialTab(extra: DocumentStyleId | null): Tab {
  const saved = readStored(STYLE_KEY);
  if (saved === "bibtex" || isCitationStyle(saved) || (saved !== null && saved === extra)) return saved as Tab;
  return "apa";
}

const KIND_LABEL: Record<StyleKind, string> = { "author-date": "Author-date", numeric: "Numbered", note: "Footnotes" };

/**
 * Every other CSL style: journals, societies, publishers. The list (about
 * 150 KB) is fetched when the search opens.
 */
function StyleSearch({ current, onPick, onCancel }: { current: DocumentStyleId | null; onPick: (id: DocumentStyleId) => void; onCancel?: () => void }) {
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState<StyleIndex | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    let live = true;
    loadStyleIndex().then(
      (i) => { if (live) setIndex(i); },
      (err: unknown) => { if (live) setError(err instanceof Error ? err.message : "Couldn't load the list of styles."); },
    );
    return () => { live = false; };
  }, []);

  const results = index && query.trim().length >= 2 ? searchStyles(index, query, 40) : [];

  return (
    <div className="cite-styles">
      <input
        className="cite-styles__input"
        type="search"
        placeholder="Journal or style, e.g. Journal of Neuroscience"
        aria-label="Find a citation style or journal"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => {
          // Escape leaves the search, not the whole popover.
          if (e.key === "Escape" && onCancel) {
            e.stopPropagation();
            onCancel();
          }
          if (e.key === "Enter" && results[0]) onPick(results[0].id);
        }}
        autoFocus
      />
      {error ? (
        <p className="cite-styles__note" role="alert">{error}</p>
      ) : !index ? (
        <p className="cite-styles__note">Loading styles…</p>
      ) : query.trim().length < 2 ? (
        <p className="cite-styles__note">Search {index.list.length.toLocaleString("en")} journal, society and publisher styles.</p>
      ) : results.length === 0 ? (
        <p className="cite-styles__note">No style matches “{query.trim()}”.</p>
      ) : (
        <ul className="cite-styles__list" role="listbox" aria-label="Citation styles">
          {results.map((r) => (
            <li key={r.id} role="option" aria-selected={r.id === current}>
              <button type="button" className="cite-styles__item" onClick={() => onPick(r.id)}>
                <span className="cite-styles__name">{r.label}</span>
                <span className="cite-styles__detail">
                  {r.short ? `${r.short} · ` : ""}
                  {KIND_LABEL[r.kind]}
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// Mirrors bibgen.ValidCitationKey, so an obviously bad key is caught before
// the round trip.
const VALID_KEY = /^[A-Za-z0-9_:.+/-]{1,100}$/;

function citeKeyOf(bibtex: string): string {
  return /^\s*@\w+\s*\{\s*([^,\s]+)/.exec(bibtex)?.[1] ?? "";
}

function CiteKeyRow({ bibtex, onSave }: { bibtex: string; onSave?: (key: string) => Promise<string | null> }) {
  const current = citeKeyOf(bibtex);
  const [draft, setDraft] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  if (!current) return null;

  const save = async () => {
    if (draft === null || !onSave) return;
    const next = draft.trim();
    if (next === current) {
      setDraft(null);
      return;
    }
    if (next !== "" && !VALID_KEY.test(next)) {
      setError("Use letters, digits and _ : . + / - only");
      return;
    }
    setSaving(true);
    const err = await onSave(next);
    setSaving(false);
    if (err) {
      setError(err);
    } else {
      setDraft(null);
      setError("");
    }
  };

  return (
    <div className="cite-popover__key">
      <span className="cite-popover__key-label">Cite key</span>
      {draft === null ? (
        <>
          <code className="cite-popover__key-value">{current}</code>
          {onSave && (
            <button type="button" className="cite-popover__key-edit" onClick={() => setDraft(current)}>
              Edit
            </button>
          )}
        </>
      ) : (
        <form
          className="cite-popover__key-form"
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <input
            className="cite-popover__key-input"
            value={draft}
            onChange={(e) => {
              setDraft(e.target.value);
              setError("");
            }}
            onKeyDown={(e) => {
              // Escape cancels the edit, not the whole popover.
              if (e.key === "Escape") {
                e.stopPropagation();
                setDraft(null);
                setError("");
              }
            }}
            aria-label="Cite key"
            aria-invalid={error !== ""}
            spellCheck={false}
            autoFocus
            disabled={saving}
          />
          <button type="submit" className="cite-popover__key-edit" disabled={saving}>
            {saving ? "Saving…" : "Save"}
          </button>
        </form>
      )}
      {error && (
        <p className="cite-popover__key-error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

// Copies a formatted citation as rich text, so italics survive a paste into a
// word processor, with plain text alongside for everything else.
async function copyRich(html: string, text: string) {
  if (typeof ClipboardItem !== "undefined" && navigator.clipboard.write) {
    try {
      await navigator.clipboard.write([
        new ClipboardItem({
          "text/html": new Blob([html], { type: "text/html" }),
          "text/plain": new Blob([text], { type: "text/plain" }),
        }),
      ]);
      return;
    } catch {
      // Some browsers refuse rich clipboard writes; plain text still works.
    }
  }
  await navigator.clipboard.writeText(text);
}

export default function CitePopover({ bibtex, loading, bibUrl, onCiteKeySave, onClose, retraction }: CitePopoverProps) {
  // On a phone this is a sheet, and a phone's back gesture closes sheets.
  useBackDismiss(useIsPhone() ? 1 : 0, onClose);
  const [extra, setExtra] = useState<DocumentStyleId | null>(initialExtra);
  const [tab, setTab] = useState<Tab>(() => initialTab(extra));
  // Choosing another style under the extra tab.
  const [picking, setPicking] = useState(false);
  const [extraLabel, setExtraLabel] = useState("");
  const [copied, setCopied] = useState<"entry" | "intext" | null>(null);
  const popoverRef = useRef<HTMLDivElement | null>(null);

  const [items, setItems] = useState<CslItem[] | null>(null);
  // What the citation rests on (bibgen.Basis). "extracted" means only what was
  // read off the PDF: no DBLP or Crossref record, no names typed by hand.
  const [basis, setBasis] = useState<string | null>(null);
  const [itemsFailed, setItemsFailed] = useState(false);
  // Keyed by the items and style it was rendered from, so a stale render is
  // never shown for a newer choice.
  const [rendered, setRendered] = useState<{ items: CslItem[]; style: DocumentStyleId; out: RenderedBibliography } | null>(null);
  const [renderFailed, setRenderFailed] = useState(false);

  useEffect(() => {
    if (!bibtex) return;
    let cancelled = false;
    setItemsFailed(false);
    authFetch(`${bibUrl}?format=csl`, { credentials: "include" })
      .then((res) => {
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        if (!cancelled) setBasis(res.headers.get("X-Citation-Basis"));
        return res.json() as Promise<CslItem[]>;
      })
      .then((list) => {
        if (!cancelled) setItems(list);
      })
      .catch(() => {
        if (!cancelled) setItemsFailed(true);
      });
    return () => {
      cancelled = true;
    };
  }, [bibUrl, bibtex]);

  // The extra tab shows the style's short name, once the style list says it.
  useEffect(() => {
    if (!extra) return;
    let live = true;
    const name = (m: { label: string; short?: string }) => m.short ?? m.label;
    const known = styleMeta(extra);
    setExtraLabel(known ? name(known) : extra.slice(4));
    if (!known) loadStyleMeta(extra).then((m) => { if (live) setExtraLabel(name(m)); }, () => {});
    return () => { live = false; };
  }, [extra]);

  useEffect(() => {
    if (tab === "bibtex" || tab === "more" || !items) return;
    let cancelled = false;
    setRenderFailed(false);
    renderBibliography(items, tab)
      .then((out) => {
        if (!cancelled) setRendered({ items, style: tab, out });
      })
      .catch((err) => {
        console.error("citation render failed", err);
        if (!cancelled) setRenderFailed(true);
      });
    return () => {
      cancelled = true;
    };
  }, [items, tab]);

  useEffect(() => {
    setCopied(null);
    if (tab === "more") return;
    try {
      localStorage.setItem(STYLE_KEY, tab);
    } catch {
      // Remembering the style is a convenience; losing it is harmless.
    }
  }, [tab]);

  useEffect(() => {
    const handler = (e: MouseEvent) => {
      if (popoverRef.current && !popoverRef.current.contains(e.target as Node)) onClose();
    };
    // Escape closes this popover and nothing under it. The pane and the
    // library page listen for Escape on `document` too and would close the
    // paper, so this runs in the capture phase and stops the key there. A key
    // pressed inside the popover is left to its own fields first (Escape in
    // the style search or the cite-key edit only leaves that field); the
    // root's onKeyDown below closes the popover when none of them took it.
    const keyHandler = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (popoverRef.current?.contains(e.target as Node)) return;
      e.stopPropagation();
      e.preventDefault();
      onClose();
    };
    document.addEventListener("mousedown", handler);
    document.addEventListener("keydown", keyHandler, true);
    return () => {
      document.removeEventListener("mousedown", handler);
      document.removeEventListener("keydown", keyHandler, true);
    };
  }, [onClose]);

  const styled = tab !== "bibtex" && tab !== "more";
  const searchOpen = tab === "more" || (picking && tab === extra);
  const current = styled && !searchOpen && rendered && rendered.items === items && rendered.style === tab ? rendered.out : null;

  const pickExtra = (id: DocumentStyleId) => {
    setPicking(false);
    // A popover style picked from the search is just its own tab.
    if (isCitationStyle(id)) {
      setTab(id);
      return;
    }
    setExtra(id);
    setTab(id);
    try {
      localStorage.setItem(EXTRA_KEY, id);
    } catch {
      // Remembering the style is a convenience; losing it is harmless.
    }
  };

  const tabs: { id: Tab; label: string; title?: string }[] = [
    ...STYLES,
    extra
      ? { id: extra, label: extraLabel || "…", title: `${styleMeta(extra)?.label ?? extraLabel}. Click again to choose another style.` }
      : { id: "more", label: "More…", title: "Any journal's or society's style" },
    { id: "bibtex", label: "BibTeX" },
  ];
  const entryText = current?.text.join("\n") ?? "";
  const citeKey = items?.[0]?.["citation-key"] ?? items?.[0]?.id ?? "citation";

  const flashCopied = (what: "entry" | "intext") => {
    setCopied(what);
    setTimeout(() => setCopied(null), 2000);
  };

  const handleCopy = () => {
    if (tab === "bibtex") {
      if (bibtex) navigator.clipboard.writeText(bibtex).then(() => flashCopied("entry"));
      return;
    }
    if (!current) return;
    const html = current.html.join("\n");
    copyRich(html, entryText).then(() => flashCopied("entry"));
  };

  const handleCopyInText = () => {
    if (current?.inText) navigator.clipboard.writeText(current.inText).then(() => flashCopied("intext"));
  };

  const canCopy = tab === "bibtex" ? Boolean(bibtex) && !loading : current !== null;
  const fileStyle = String(tab).replace(/^csl:/, "");

  let body;
  if (loading) {
    body = (
      <div className="cite-popover__loading">
        <span className="spinner spinner--sm" /> Loading…
      </div>
    );
  } else if (!bibtex) {
    body = <p className="cite-popover__empty">Couldn't load this citation. Close and reopen the paper to retry.</p>;
  } else if (searchOpen) {
    body = <StyleSearch current={extra} onPick={pickExtra} onCancel={extra ? () => setPicking(false) : undefined} />;
  } else if (tab === "bibtex") {
    body = (
      <>
        <CiteKeyRow bibtex={bibtex} onSave={onCiteKeySave} />
        <pre className="cite-popover__bibtex">
          <code>{bibtex}</code>
        </pre>
      </>
    );
  } else if (itemsFailed || renderFailed) {
    body = <p className="cite-popover__empty">Couldn't format this citation. The BibTeX tab still has it.</p>;
  } else if (!current) {
    body = (
      <div className="cite-popover__loading">
        <span className="spinner spinner--sm" /> Formatting…
      </div>
    );
  } else {
    body = (
      <>
        {tab === extra && (
          <p className="cite-styles__current">
            <span>{styleMeta(extra)?.label ?? extraLabel}</span>
            <button type="button" className="cite-styles__change" onClick={() => setPicking(true)}>
              Change style
            </button>
          </p>
        )}
        <div
          className={`cite-popover__csl${current.hangingIndent ? " cite-popover__csl--hanging" : ""}`}
          // Sanitised in lib/csl/engine: citeproc-js's own markup only.
          dangerouslySetInnerHTML={{ __html: current.html.join("") }}
        />
        {current.inText && (
          <p className="cite-popover__intext">
            <span className="cite-popover__intext-label">In text</span> {current.inText}
          </p>
        )}
      </>
    );
  }

  const copyIcon = (
    <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
      <rect x="9" y="9" width="13" height="13" rx="2" ry="2" />
      <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
    </svg>
  );
  const checkIcon = (
    <svg className="check-draw" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
      <polyline points="20 6 9 17 4 12" />
    </svg>
  );
  const downloadIcon = (
    <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
      <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
      <polyline points="7 10 12 15 17 10" />
      <line x1="12" y1="15" x2="12" y2="3" />
    </svg>
  );

  return (
    <div
      ref={popoverRef}
      className="cite-popover"
      role="dialog"
      aria-label="Cite this document"
      onKeyDown={(e) => {
        if (e.key !== "Escape") return;
        e.stopPropagation();
        e.preventDefault();
        onClose();
      }}
    >
      {retraction && (
        <p className="cite-popover__retraction" title={retractionTitle(retraction)}>
          {retractionFact(retraction)}
          {retraction.notice_doi && <> · <a href={`https://doi.org/${retraction.notice_doi}`} target="_blank" rel="noopener noreferrer">notice</a></>}
        </p>
      )}
      <div className="cite-popover__tabs" role="tablist">
        {tabs.map((t) => (
          <button
            key={t.id}
            role="tab"
            aria-selected={tab === t.id}
            className={`cite-popover__tab${tab === t.id ? " cite-popover__tab--active" : ""}${t.id === extra || t.id === "more" ? " cite-popover__tab--extra" : ""}`}
            title={t.title}
            onClick={() => {
              // The extra tab, already open, opens the search for another style.
              if (t.id === tab && t.id === extra) setPicking((p) => !p);
              else setPicking(false);
              setTab(t.id);
            }}
          >
            {t.label}
          </button>
        ))}
      </div>

      {basis === "extracted" && !loading && bibtex && (
        <p className="cite-popover__warning" role="note">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
            <line x1="12" y1="9" x2="12" y2="13" />
            <line x1="12" y1="17" x2="12.01" y2="17" />
          </svg>
          <span>
            Unmatched: details were read from the PDF and may be wrong. Add a DOI to fix.
          </span>
        </p>
      )}

      <div className={`cite-popover__body${tab === "bibtex" ? " cite-popover__body--mono" : ""}`}>{body}</div>

      <div className="cite-popover__footer">
        <button className="cite-popover__action" onClick={handleCopy} disabled={!canCopy}>
          {copied === "entry" ? <>{checkIcon} Copied</> : <>{copyIcon} Copy</>}
        </button>
        {styled && (
          <button
            className="cite-popover__action cite-popover__action--secondary"
            onClick={handleCopyInText}
            disabled={!current?.inText}
            title="Copy the in-text citation"
          >
            {copied === "intext" ? <>{checkIcon} Copied</> : <>{copyIcon} In-text</>}
          </button>
        )}
        {tab === "bibtex" ? (
          <a
            className="cite-popover__action cite-popover__action--secondary"
            href={`${bibUrl}?format=bibtex`}
            title="Download this citation as .bib"
          >
            {downloadIcon} .bib
          </a>
        ) : (
          <button
            className="cite-popover__action cite-popover__action--secondary"
            onClick={() => downloadText(entryText + "\n", `${citeKey}-${fileStyle}.txt`)}
            disabled={!current}
            title="Download this citation as .txt"
          >
            {downloadIcon} .txt
          </button>
        )}
      </div>
      {tab !== "bibtex" && (
        <p className="cite-popover__credit">
          Formatted by{" "}
          <a href="https://github.com/Juris-M/citeproc-js" target="_blank" rel="noopener noreferrer">
            citeproc-js
          </a>{" "}
          with{" "}
          <a href="https://citationstyles.org/" target="_blank" rel="noopener noreferrer">
            CSL styles
          </a>{" "}
          (
          <a href="https://creativecommons.org/licenses/by-sa/3.0/" target="_blank" rel="noopener noreferrer">
            CC BY-SA 3.0
          </a>
          )
        </p>
      )}
    </div>
  );
}
