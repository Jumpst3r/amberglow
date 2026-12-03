import { useCallback, useEffect, useRef, useState } from "react";
import { downloadPdfWithAnnotations } from "../../lib/pdfAnnotations/download";
import { createPortal } from "react-dom";
import { useIsPhone } from "../../hooks/useMediaQuery";
import { useSwipeDismiss } from "../../hooks/useSwipeDismiss";
import { authFetch } from "../../lib/authFetch";
import type { UserDocument } from "../../types/library";
import { IconDownload, IconTrash, IconFolder, IconReadLater } from "./icons";
import { paperShareUrl } from "../../lib/paperLink";
import { discoveryMapUrl } from "../../lib/discovery";
import { rememberLibraryView } from "../../lib/libraryReturn";
import { useNavigate } from "react-router-dom";
import { isWebPage, kindOf } from "../../lib/workKind";

interface CardContextMenuProps {
  position: { x: number; y: number };
  doc: UserDocument;
  isOwnDoc: boolean;
  onClose: () => void;
  onView: (docId: string) => void;
  onChatWithPaper: (doc: { id: string; title: string }) => void;
  onDelete: (id: string) => void;
  onMoveToCollection: (docId: string) => void;
  onToggleReadLater?: (docId: string, on: boolean) => void;
}

export default function CardContextMenu({
  position, doc,
  isOwnDoc, onClose, onView, onChatWithPaper, onDelete, onMoveToCollection, onToggleReadLater,
}: CardContextMenuProps) {
  const ref = useRef<HTMLDivElement | null>(null);
  const [copied, setCopied] = useState<"bibtex" | "key" | "link" | null>(null);
  // On a phone this is a sheet at the bottom of the screen, not a box beside
  // the finger — so it carries no coordinates at all, and the stylesheet is
  // free to anchor it (inline styles would otherwise win over every rule).
  const isPhone = useIsPhone();
  const navigate = useNavigate();
  const sheetRef = useSwipeDismiss<HTMLDivElement>({ onDismiss: onClose, enabled: isPhone });

  // Close on outside press/scroll/Escape. Arm after the opening gesture so
  // the click that created the portal cannot immediately dismiss it.
  useEffect(() => {
    let live = false;
    const arm = requestAnimationFrame(() => { live = true; });
    const onDown = (e: MouseEvent) => {
      if (!live || ref.current?.contains(e.target as Node)) return;
      onClose();
    };
    const onScroll = (e: Event) => {
      if (ref.current && e.target instanceof Node && ref.current.contains(e.target)) return;
      onClose();
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") onClose(); };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("scroll", onScroll, true);
    document.addEventListener("keydown", onKey);
    return () => {
      cancelAnimationFrame(arm);
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("scroll", onScroll, true);
      document.removeEventListener("keydown", onKey);
    };
  }, [onClose]);

  // Adjust position if off-screen. A sheet is already on screen by
  // construction.
  useEffect(() => {
    if (isPhone || !ref.current) return;
    const el = ref.current;
    const rect = el.getBoundingClientRect();
    let { x, y } = position;
    if (rect.right > window.innerWidth) x = window.innerWidth - rect.width - 8;
    if (rect.bottom > window.innerHeight) y = window.innerHeight - rect.height - 8;
    if (x !== position.x || y !== position.y) {
      el.style.left = `${x}px`;
      el.style.top = `${y}px`;
    }
  }, [position, isPhone]);

  // A paper's BibTeX waits for its DBLP match; anything else is written from
  // its own fields (bibgen), so it can be copied straight away.
  const hasDblp = !!doc.dblp_rec || kindOf(doc) !== "paper";

  const copyBibtex = useCallback(() => {
    authFetch(`/api/user/documents/${doc.id}/bib`, { credentials: "include" })
      .then((r) => r.ok ? r.text() : "")
      .then((text) => {
        if (text) {
          navigator.clipboard.writeText(text);
          setCopied("bibtex");
          setTimeout(() => setCopied(null), 2000);
        }
      });
  }, [doc.id]);

  const copyBibtexKey = useCallback(() => {
    authFetch(`/api/user/documents/${doc.id}/bib`, { credentials: "include" })
      .then((r) => r.ok ? r.text() : "")
      .then((text) => {
        const match = text.match(/^@\w+\{(.+?),/);
        if (match) {
          navigator.clipboard.writeText(match[1]);
          setCopied("key");
          setTimeout(() => setCopied(null), 2000);
        }
      });
  }, [doc.id]);

  // The phone's own share sheet, with the paper's DOI link where it has one
  // and the app's link to it otherwise. Where the browser has no share sheet,
  // the link goes to the clipboard instead.
  const sharePaper = useCallback(() => {
    const title = doc.description || doc.file_name || "Paper";
    const url = paperShareUrl({ id: doc.id, doi: doc.doi });
    if (typeof navigator.share === "function") {
      navigator.share({ title, url }).catch(() => {}).finally(onClose);
      return;
    }
    navigator.clipboard?.writeText(url).then(() => {
      setCopied("link");
      setTimeout(onClose, 900);
    }).catch(() => onClose());
  }, [doc.description, doc.file_name, doc.doi, doc.id, onClose]);

  return createPortal(
    <>
    {isPhone && <div className="ctx-menu__backdrop" onClick={onClose} aria-hidden="true" />}
    <div
      ref={(node) => { ref.current = node; sheetRef.current = node; }}
      className={`lib-tab-menu lib-tab-menu--portal paper-context-menu ctree-menu${isPhone ? " ctree-menu--sheet" : ""}`}
      role="menu"
      aria-label={`Actions for ${doc.description || doc.file_name || "Document"}`}
      data-paper-menu
      style={isPhone ? undefined : { top: position.y, left: position.x }}
      onClick={(e) => e.stopPropagation()}
    >
      <div className="ctree-menu__title" title={doc.description || doc.file_name}>{doc.description || doc.file_name || "Document"}</div>
      <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={() => { onClose(); onView(doc.id); }}>
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z"/><circle cx="12" cy="12" r="3"/></svg>
        View
        {/* The menu's one key, hinted the way the collection menu hints F2. */}
        <kbd className="ctree-menu__kbd">Enter</kbd>
      </button>
      {doc.has_pdf !== false && (
      <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={() => { onClose(); onChatWithPaper({ id: doc.id, title: doc.description || doc.file_name || "Document" }); }}>
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/></svg>
        {kindOf(doc) === "paper" ? "Chat with paper" : isWebPage(doc) ? "Chat with page" : "Chat with document"}
      </button>
      )}
      {/* The discovery map is desktop-only, and has no place for a web page. */}
      {!isPhone && !isWebPage(doc) && (
      <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={() => { onClose(); rememberLibraryView(); navigate(discoveryMapUrl(doc.id)); }}>
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><circle cx="12" cy="12" r="10"/><polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76"/></svg>
        Show on discovery map
      </button>
      )}
      <div className="paper-context-menu__sep" />
      {/* A greyed-out row explains itself by tooltip, which a touchscreen
          has no way to show — so a phone leaves out what cannot be done. */}
      {(hasDblp || !isPhone) && (<>
      <button type="button" role="menuitem" className={`lib-tab-menu__item${!hasDblp ? " paper-context-menu__item--disabled" : ""}`} disabled={!hasDblp} title={!hasDblp ? "No DBLP record yet. BibTeX is available once metadata is matched." : undefined} onClick={copyBibtex}>
        {copied === "bibtex" ? (
          <svg className="check-draw" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round"><polyline points="20 6 9 17 4 12"/></svg>
        ) : (
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><rect x="9" y="9" width="13" height="13" rx="2" ry="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
        )}
        {copied === "bibtex" ? "Copied" : "Copy BibTeX"}
      </button>
      <button type="button" role="menuitem" className={`lib-tab-menu__item${!hasDblp ? " paper-context-menu__item--disabled" : ""}`} disabled={!hasDblp} title={!hasDblp ? "No DBLP record yet. BibTeX is available once metadata is matched." : undefined} onClick={copyBibtexKey}>
        {copied === "key" ? (
          <svg className="check-draw" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round"><polyline points="20 6 9 17 4 12"/></svg>
        ) : (
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><circle cx="7.5" cy="15.5" r="5.5"/><path d="m21 2-9.6 9.6"/><path d="m15.5 7.5 3 3L22 7l-3-3"/></svg>
        )}
        {copied === "key" ? "Copied" : "Copy BibTeX key"}
      </button>
      </>)}
      {doc.has_pdf !== false && (
      <a className="lib-tab-menu__item" href={`/api/documents/${doc.id}/download`} onClick={onClose} role="menuitem">
        <IconDownload />
        Download PDF
      </a>
      )}
      {doc.has_pdf !== false && (
      <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={() => { onClose(); void downloadPdfWithAnnotations(doc.id); }}>
        <IconDownload />
        Download with annotations
      </button>
      )}
      {isPhone && (
        <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={sharePaper}>
          {copied === "link" ? (
            <svg className="check-draw" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12"/></svg>
          ) : (
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8"/><polyline points="16 6 12 2 8 6"/><line x1="12" y1="2" x2="12" y2="15"/></svg>
          )}
          {copied === "link" ? "Link copied" : "Share…"}
        </button>
      )}
      {onToggleReadLater && (
        <>
          <div className="paper-context-menu__sep" />
          <button
            type="button" role="menuitem" className="lib-tab-menu__item"
            onClick={() => { onClose(); onToggleReadLater(doc.id, !doc.read_later); }}
          >
            <IconReadLater size={14} />
            {doc.read_later ? "Remove from read later" : "Add to read later"}
          </button>
        </>
      )}
      {isOwnDoc && (
        <>
          {!onToggleReadLater && <div className="paper-context-menu__sep" />}
          <button type="button" role="menuitem" className="lib-tab-menu__item" onClick={() => { onClose(); onMoveToCollection(doc.id); }}>
            <IconFolder />
            Add to collections…
          </button>
        </>
      )}
      <div className="paper-context-menu__sep" />
      <button type="button" role="menuitem" className="lib-tab-menu__item lib-tab-menu__item--danger" onClick={() => { onClose(); onDelete(doc.id); }}>
        <IconTrash />
        Delete
      </button>
    </div>
    </>,
    document.body
  );
}
