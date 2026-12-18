import { createPortal } from "react-dom";
import { useEffect, useRef, useState } from "react";
import {
  ANNOTATION_STYLES,
  HIGHLIGHT_COLORS,
  colorDef,
  styleDef,
  type AnnotationStyle,
  type Highlight,
  type HighlightColor,
} from "../../lib/highlights";
import type { AnchorRect, AnnotationCardState } from "./types";
import { useFloatingGeometry, useTrackedAnchor } from "./useFloatingAnchor";
import { CheckIcon, ChevronIcon, CloseIcon, CopyIcon, StyleIcon, TrashIcon } from "./annotationIcons";

interface AnnotationCardProps {
  card: AnnotationCardState;
  highlight: Highlight;
  /** Live position of the annotation's marks; null once it has scrolled out of the rendered pages. */
  measureAnchor: () => AnchorRect | null;
  compact: boolean;
  copied: boolean;
  currentUserId?: string | null;
  bibtexKey?: string;
  onHoverEnter: () => void;
  onHoverLeave: () => void;
  onPin: () => void;
  onClose: () => void;
  onCycle: (delta: number) => void;
  onColorChange: (color: HighlightColor) => void;
  onStyleChange: (style: AnnotationStyle) => void;
  onNoteSave: (note: string) => void;
  onDelete: () => void;
  onCopy: () => void;
  /** The pane the viewer sits in; the surface is kept inside it when it fits. */
  boundsRef?: React.RefObject<HTMLElement | null>;
}

function formatDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const sameYear = d.getFullYear() === new Date().getFullYear();
  return d.toLocaleDateString(undefined, sameYear ? { month: "short", day: "numeric" } : { month: "short", day: "numeric", year: "numeric" });
}

/**
 * The card over an existing annotation.
 *
 * Hovering shows a quiet, read-only preview — enough to remember why you marked
 * the passage, gone the moment you move away. Clicking the mark pins the card
 * open with the controls: it stays put, takes focus, and closes on Esc or an
 * outside click, so editing a note is not a race against the pointer.
 */
export default function AnnotationCard({
  card,
  highlight,
  measureAnchor,
  compact,
  copied,
  currentUserId,
  bibtexKey,
  onHoverEnter,
  onHoverLeave,
  onPin,
  onClose,
  onCycle,
  onColorChange,
  onStyleChange,
  onNoteSave,
  onDelete,
  onCopy,
  boundsRef,
}: AnnotationCardProps) {
  const pinned = card.mode === "pinned";
  const elRef = useRef<HTMLDivElement | null>(null);
  const noteRef = useRef<HTMLTextAreaElement | null>(null);
  const [noteDraft, setNoteDraft] = useState(highlight.note);
  const [noteSaved, setNoteSaved] = useState(false);
  const savedTimerRef = useRef<number | null>(null);
  const sheet = compact && pinned;

  const { rect, onScreen } = useTrackedAnchor(measureAnchor, card.anchorRect, !sheet);
  const geometry = useFloatingGeometry(elRef, rect, !sheet, `${pinned}|${highlight.id}|${noteDraft.length}`, boundsRef);

  const isOwn = !currentUserId || !highlight.user_id || highlight.user_id === currentUserId;
  const accent = colorDef(highlight.color).accent;
  const date = formatDate(highlight.created_at);

  // A different annotation means a different note; never carry a draft across.
  // Keyed on the id alone: re-syncing from `highlight.note` would also fire on
  // the optimistic update this card's own save produces, wiping the "Saved"
  // acknowledgement the moment it appeared.
  const syncedIdRef = useRef(highlight.id);
  useEffect(() => {
    if (syncedIdRef.current === highlight.id) return;
    syncedIdRef.current = highlight.id;
    setNoteDraft(highlight.note);
    setNoteSaved(false);
  }, [highlight.id, highlight.note]);

  useEffect(() => () => { if (savedTimerRef.current) window.clearTimeout(savedTimerRef.current); }, []);

  // Move focus to the card itself when it is pinned, so Esc and Tab land
  // somewhere sensible — focusing the note field instead would throw up the
  // on-screen keyboard every time a phone reader taps a mark.
  useEffect(() => {
    if (!pinned) return;
    elRef.current?.focus({ preventScroll: true });
  }, [pinned, highlight.id]);

  useEffect(() => {
    const ta = noteRef.current;
    if (!ta) return;
    ta.style.height = "auto";
    ta.style.height = `${Math.min(160, Math.max(34, ta.scrollHeight))}px`;
  }, [noteDraft, pinned]);

  // The note saves when the field loses focus; a card closed with Esc never
  // blurs it, so whatever is unsaved goes out as the card unmounts.
  const pendingNoteRef = useRef({ draft: noteDraft, saved: highlight.note, save: onNoteSave, editable: pinned && isOwn });
  pendingNoteRef.current = { draft: noteDraft, saved: highlight.note, save: onNoteSave, editable: pinned && isOwn };
  const committedRef = useRef<string | null>(null);
  useEffect(() => () => {
    const { draft, saved, save, editable } = pendingNoteRef.current;
    if (editable && draft !== saved && committedRef.current !== draft) save(draft);
  }, []);

  function commitNote() {
    if (noteDraft === highlight.note) return;
    committedRef.current = noteDraft;
    onNoteSave(noteDraft);
    setNoteSaved(true);
    if (savedTimerRef.current) window.clearTimeout(savedTimerRef.current);
    savedTimerRef.current = window.setTimeout(() => setNoteSaved(false), 1400);
  }

  const hidden = !sheet && (geometry === null || !onScreen);

  const body = (
    <div
      ref={elRef}
      className={[
        "anno-card",
        pinned ? "anno-card--pinned" : "anno-card--hover",
        sheet ? "anno-card--sheet" : "anno-card--floating",
        geometry?.flipped ? "anno-card--flipped" : "",
      ].filter(Boolean).join(" ")}
      role={pinned ? "dialog" : undefined}
      aria-label={pinned ? "Annotation" : undefined}
      tabIndex={pinned ? -1 : undefined}
      style={{
        ["--anno-accent" as string]: accent,
        ...(sheet ? {} : {
          left: geometry?.left ?? rect.left,
          top: geometry?.top ?? rect.top,
          visibility: hidden ? "hidden" : "visible",
          pointerEvents: hidden ? "none" : "auto",
          ["--anno-arrow-x" as string]: `${geometry?.arrowX ?? 20}px`,
        }),
      }}
      onMouseEnter={onHoverEnter}
      onMouseLeave={onHoverLeave}
      onKeyDown={(e) => {
        if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); onClose(); }
      }}
    >
      <div className="anno-card__head">
        <span className="anno-card__badge" aria-hidden="true">
          <StyleIcon style={highlight.style} size={12} />
        </span>
        <span className="anno-card__title">
          <span className="anno-card__kind">{styleDef(highlight.style).label}</span>
          <span className="anno-card__meta">
            p.{highlight.page_number}
            {highlight.user_name && !isOwn ? ` · ${highlight.user_name}` : ""}
            {pinned && date ? ` · ${date}` : ""}
          </span>
        </span>
        {card.stack.length > 1 && (
          <span className="anno-card__stack">
            <button type="button" className="anno-card__icon-btn" onClick={() => onCycle(-1)} aria-label="Previous annotation here">
              <ChevronIcon dir="left" />
            </button>
            <span className="anno-card__stack-count">{card.stackIndex + 1}/{card.stack.length}</span>
            <button type="button" className="anno-card__icon-btn" onClick={() => onCycle(1)} aria-label="Next annotation here">
              <ChevronIcon dir="right" />
            </button>
          </span>
        )}
        {pinned && (
          <span className="anno-card__actions">
            <button
              type="button"
              className="anno-card__icon-btn"
              onClick={onCopy}
              title={copied ? "Copied" : bibtexKey ? "Copy quote with citation (C)" : "Copy quote with page number (C)"}
              aria-label="Copy quote with citation"
            >
              {copied ? <CheckIcon size={13} /> : <CopyIcon size={13} />}
            </button>
            {isOwn && (
              <button
                type="button"
                className="anno-card__icon-btn anno-card__icon-btn--danger"
                onClick={onDelete}
                title="Delete (⌫). Can be undone"
                aria-label="Delete annotation"
              >
                <TrashIcon size={13} />
              </button>
            )}
            <button type="button" className="anno-card__icon-btn" onClick={onClose} title="Close (Esc)" aria-label="Close">
              <CloseIcon size={13} />
            </button>
          </span>
        )}
      </div>

      <blockquote className="anno-card__quote">
        {highlight.selected_text}
      </blockquote>

      {!pinned ? (
        <>
          {highlight.note && <p className="anno-card__note-read">{highlight.note}</p>}
          <button type="button" className="anno-card__hint" onClick={onPin}>
            {isOwn ? "Click to edit" : "Click to open"}
          </button>
        </>
      ) : isOwn ? (
        <>
          <div className="anno-card__note-wrap">
            <textarea
              ref={noteRef}
              className="anno-card__note-field"
              value={noteDraft}
              placeholder="Add a note…"
              aria-label="Note"
              onChange={(e) => setNoteDraft(e.target.value)}
              onBlur={commitNote}
              onKeyDown={(e) => {
                if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) { e.preventDefault(); commitNote(); }
              }}
              rows={1}
            />
            {noteSaved && (
              <span className="anno-card__note-saved" role="status">
                <CheckIcon size={11} /> Saved
              </span>
            )}
          </div>

          <div className="anno-card__controls">
            <div className="anno-card__group anno-card__group--colors" role="group" aria-label="Annotation color">
              {HIGHLIGHT_COLORS.map((c) => (
                <button
                  key={c.id}
                  type="button"
                  className={`anno-dot anno-dot--sm anno-dot--${c.id}${highlight.color === c.id ? " anno-dot--on" : ""}`}
                  style={{ ["--anno-dot-color" as string]: c.accent }}
                  title={`${c.label} (${c.key})`}
                  aria-label={`Change color to ${c.label}`}
                  aria-pressed={highlight.color === c.id}
                  onClick={() => onColorChange(c.id)}
                >
                  <span className="anno-dot__fill" />
                </button>
              ))}
            </div>
            <div className="anno-seg anno-seg--sm" role="group" aria-label="Annotation style">
              {ANNOTATION_STYLES.map((s) => (
                <button
                  key={s.id}
                  type="button"
                  className={`anno-seg__btn${highlight.style === s.id ? " anno-seg__btn--on" : ""}`}
                  aria-pressed={highlight.style === s.id}
                  aria-label={s.label}
                  title={`${s.label} (${s.key.toUpperCase()})`}
                  onClick={() => onStyleChange(s.id)}
                >
                  <StyleIcon style={s.id} size={13} />
                </button>
              ))}
            </div>
          </div>
        </>
      ) : (
        highlight.note && <p className="anno-card__note-read">{highlight.note}</p>
      )}
    </div>
  );

  return createPortal(
    sheet ? <div className="anno-sheet-layer">{body}</div> : body,
    document.body,
  );
}
