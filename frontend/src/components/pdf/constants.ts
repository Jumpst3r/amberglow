import {
  DEFAULT_ANNOTATION_STYLE,
  DEFAULT_HIGHLIGHT_COLOR,
  isAnnotationStyle,
  isHighlightColor,
  type AnnotationStyle,
  type HighlightColor,
} from "../../lib/highlights";
import { readSyncedPref, writeSyncedPref } from "../../lib/uiPrefs";

/** Minimum selection length (characters) needed to trigger the annotation toolbar. */
export const MIN_HIGHLIGHT_TEXT_LENGTH = 3;

/** Characters of surrounding text captured as context for a new annotation. */
export const HIGHLIGHT_CONTEXT_LENGTH = 80;

/** Delay before a hover preview card appears over an annotation. */
export const HOVER_OPEN_DELAY_MS = 260;

/** Delay before the hover preview card is dismissed after the pointer leaves. */
export const HOVER_CLOSE_DELAY_MS = 140;

/** How long a deleted annotation stays undoable before the server call fires. */
export const UNDO_WINDOW_MS = 6000;

/** LocalStorage keys for remembering the last-used color and style. */
export const HL_COLOR_KEY = "hl-default-color";
export const HL_STYLE_KEY = "hl-default-style";

// Both defaults are read through the sync layer, so the colour and style a
// reader marks up with follow their account to another machine rather than
// resetting to yellow on every new browser.
export function getDefaultColor(): HighlightColor {
  const stored = readSyncedPref(HL_COLOR_KEY);
  if (isHighlightColor(stored)) return stored;
  return DEFAULT_HIGHLIGHT_COLOR;
}

export function saveDefaultColor(color: HighlightColor) {
  writeSyncedPref(HL_COLOR_KEY, color);
}

export function getDefaultStyle(): AnnotationStyle {
  const stored = readSyncedPref(HL_STYLE_KEY);
  if (isAnnotationStyle(stored)) return stored;
  return DEFAULT_ANNOTATION_STYLE;
}

export function saveDefaultStyle(style: AnnotationStyle) {
  writeSyncedPref(HL_STYLE_KEY, style);
}
