import { createPortal } from "react-dom";
import { useEffect, useRef } from "react";
import {
  ANNOTATION_STYLES,
  HIGHLIGHT_COLORS,
  styleDef,
  type AnnotationStyle,
  type HighlightColor,
} from "../../lib/highlights";
import type { AnchorRect, AnnotationDraft } from "./types";
import { useFloatingGeometry, useTrackedAnchor } from "./useFloatingAnchor";
import { CheckIcon, CloseIcon, CopyIcon, NoteIcon, SelectAllIcon, StyleIcon } from "./annotationIcons";

interface AnnotationToolbarProps {
  draft: AnnotationDraft;
  saving: boolean;
  error: string | null;
  /** Live position of the selection; null once it has scrolled out of the rendered pages. */
  measureAnchor: () => AnchorRect | null;
  /** Phone layout: the toolbar becomes a bottom sheet instead of a floating bubble. */
  compact: boolean;
  copied: boolean;
  onStyleChange: (style: AnnotationStyle) => void;
  onColorPick: (color: HighlightColor) => void;
  onNoteToggle: () => void;
  onNoteChange: (note: string) => void;
  onCommit: () => void;
  onCancel: () => void;
  onCopy: () => void;
  onAnnotateAll?: () => void;
  /** The pane the viewer sits in; the surface is kept inside it when it fits. */
  boundsRef?: React.RefObject<HTMLElement | null>;
}

/**
 * The toolbar that appears over a fresh selection.
 *
 * One gesture: pick a colour and the passage is marked. The style buttons
 * change what that mark will be, and the page underneath already shows it, so
 * there is nothing to confirm. Only a note needs a second step, because a note
 * is the one thing here that takes time to write; opening it turns the colours
 * into a choice and adds the Save that commits both.
 */
export default function AnnotationToolbar({
  draft,
  saving,
  error,
  measureAnchor,
  compact,
  copied,
  onStyleChange,
  onColorPick,
  onNoteToggle,
  onNoteChange,
  onCommit,
  onCancel,
  onCopy,
  onAnnotateAll,
  boundsRef,
}: AnnotationToolbarProps) {
  const elRef = useRef<HTMLDivElement | null>(null);
  const noteRef = useRef<HTMLTextAreaElement | null>(null);

  const { rect, onScreen } = useTrackedAnchor(measureAnchor, draft.anchorRect, !compact);
  const geometry = useFloatingGeometry(elRef, rect, !compact, `${draft.noteOpen}|${error}|${saving}`, boundsRef);

  const locateError = draft.pendingItems.size === 0;
  const message = error ?? (locateError ? "Couldn't locate this selection on the page. Try selecting again." : null);
  const styleLabel = styleDef(draft.style).label.toLowerCase();
  const showAll = !!onAnnotateAll && !locateError && draft.occurrences > 1;

  // Grow the note field with its content, up to a scrollable ceiling.
  useEffect(() => {
    const ta = noteRef.current;
    if (!ta) return;
    ta.style.height = "auto";
    ta.style.height = `${Math.min(180, ta.scrollHeight)}px`;
  }, [draft.note, draft.noteOpen]);

  // Roving arrow-key movement across the toolbar, the convention for a
  // role="toolbar": one tab stop in, then arrows between the controls.
  function handleArrowKeys(e: React.KeyboardEvent<HTMLDivElement>) {
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    if ((e.target as HTMLElement).tagName === "TEXTAREA") return;
    const root = elRef.current;
    if (!root) return;
    const controls = Array.from(root.querySelectorAll<HTMLButtonElement>("button:not([disabled])"));
    const idx = controls.indexOf(document.activeElement as HTMLButtonElement);
    if (idx === -1) return;
    e.preventDefault();
    const next = (idx + (e.key === "ArrowRight" ? 1 : -1) + controls.length) % controls.length;
    controls[next]?.focus();
  }

  const hidden = !compact && (geometry === null || !onScreen);
  const iconSize = compact ? 18 : 15;

  const colors = (
    <div className="anno-toolbar__group anno-toolbar__group--colors" role="group" aria-label={draft.noteOpen ? "Color" : "Mark in a color"}>
      {HIGHLIGHT_COLORS.map((c) => (
        <button
          key={c.id}
          type="button"
          className={`anno-dot anno-dot--${c.id}${draft.color === c.id ? " anno-dot--on" : ""}`}
          style={{ ["--anno-dot-color" as string]: c.accent }}
          title={draft.noteOpen ? `${c.label} (${c.key})` : `${c.label} ${styleLabel} (${c.key})`}
          aria-label={draft.noteOpen ? `Use ${c.label}` : `Mark in ${c.label}`}
          aria-pressed={draft.color === c.id}
          disabled={saving || locateError}
          onClick={() => onColorPick(c.id)}
        >
          <span className="anno-dot__fill" />
        </button>
      ))}
    </div>
  );

  const styles = (
    <div className="anno-toolbar__group anno-seg" role="group" aria-label="Annotation style">
      {ANNOTATION_STYLES.map((s) => (
        <button
          key={s.id}
          type="button"
          className={`anno-seg__btn${draft.style === s.id ? " anno-seg__btn--on" : ""}`}
          aria-pressed={draft.style === s.id}
          aria-label={s.label}
          title={`${s.label} (${s.key.toUpperCase()})`}
          onClick={() => onStyleChange(s.id)}
        >
          <StyleIcon style={s.id} size={iconSize} />
          {compact && <span className="anno-seg__label">{s.label}</span>}
        </button>
      ))}
    </div>
  );

  const actions = (
    <div className="anno-toolbar__group anno-toolbar__group--actions">
      <button
        type="button"
        className={`anno-tool${draft.noteOpen ? " anno-tool--on" : ""}`}
        aria-pressed={draft.noteOpen}
        aria-label="Add a note"
        title="Add a note (N)"
        onClick={onNoteToggle}
      >
        <NoteIcon size={iconSize} />
        {compact && <span className="anno-tool__label">Note</span>}
      </button>
      <button
        type="button"
        className="anno-tool"
        title={copied ? "Copied" : "Copy the quote with its citation (C)"}
        aria-label="Copy quote with citation"
        onClick={onCopy}
      >
        {copied ? <CheckIcon size={iconSize - 1} /> : <CopyIcon size={iconSize - 1} />}
        {compact && <span className="anno-tool__label">{copied ? "Copied" : "Copy"}</span>}
      </button>
      {showAll && (
        <button
          type="button"
          className="anno-tool anno-tool--count"
          title={`Mark all ${draft.occurrences} occurrences on this page`}
          aria-label={`Mark all ${draft.occurrences} occurrences on this page`}
          disabled={saving}
          onClick={onAnnotateAll}
        >
          <SelectAllIcon size={iconSize - 1} />
          <span className="anno-tool__count">{compact ? `All ${draft.occurrences}` : `×${draft.occurrences}`}</span>
        </button>
      )}
    </div>
  );

  const body = (
    <div
      ref={elRef}
      className={[
        "anno-toolbar",
        compact ? "anno-toolbar--sheet" : "anno-toolbar--floating",
        geometry?.flipped ? "anno-toolbar--flipped" : "",
        draft.noteOpen ? "anno-toolbar--with-note" : "",
      ].filter(Boolean).join(" ")}
      role="toolbar"
      aria-label="Annotation tools"
      style={compact ? undefined : {
        left: geometry?.left ?? rect.left,
        top: geometry?.top ?? rect.top,
        visibility: hidden ? "hidden" : "visible",
        pointerEvents: hidden ? "none" : "auto",
        ["--anno-arrow-x" as string]: `${geometry?.arrowX ?? 20}px`,
      }}
      onMouseDown={(e) => {
        // Let form controls take focus; swallow the rest so a click on the
        // toolbar's own chrome doesn't collapse the selection underneath it.
        if ((e.target as HTMLElement).closest("textarea, button, input, label, select")) return;
        e.preventDefault();
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); onCancel(); return; }
        if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) { e.preventDefault(); onCommit(); return; }
        handleArrowKeys(e);
      }}
    >
      {compact && (
        <div className="anno-sheet-head">
          <span className="anno-sheet-head__title">Annotate</span>
          <span className="anno-sheet-head__hint">{draft.noteOpen ? "Write a note, then save" : "Tap a color to mark"}</span>
          <button type="button" className="anno-sheet-head__close" onClick={onCancel} aria-label="Cancel">
            <CloseIcon size={15} />
          </button>
        </div>
      )}

      <div className="anno-toolbar__row">
        {colors}
        <span className="anno-toolbar__sep" aria-hidden="true" />
        {styles}
        <span className="anno-toolbar__sep" aria-hidden="true" />
        {actions}
      </div>

      {message && (
        <div className="anno-toolbar__error" role="alert">{message}</div>
      )}

      {draft.noteOpen && (
        <div className="anno-toolbar__note">
          <textarea
            ref={noteRef}
            className="anno-toolbar__note-field"
            value={draft.note}
            onChange={(e) => onNoteChange(e.target.value)}
            placeholder="Why does this matter?"
            aria-label="Note"
            rows={1}
            autoFocus
          />
          <div className="anno-toolbar__note-foot">
            {!compact && (
              <span className="anno-toolbar__note-hint">
                <span className="anno-key">⌘</span><span className="anno-key">⏎</span>
              </span>
            )}
            <button
              type="button"
              className="anno-toolbar__apply"
              disabled={saving || locateError}
              onClick={onCommit}
            >
              {saving ? <span className="anno-spinner" aria-hidden="true" /> : <CheckIcon size={13} />}
              <span>{saving ? "Saving" : "Save"}</span>
            </button>
          </div>
        </div>
      )}
    </div>
  );

  return createPortal(
    compact ? <div className="anno-sheet-layer">{body}</div> : body,
    document.body,
  );
}
