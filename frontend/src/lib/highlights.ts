import { authFetch } from "./authFetch";
import { getPrefetchable } from "./prefetch";

/**
 * An annotation on a PDF page: a run of text, how it is marked, and an optional
 * note. "Highlight" is the historical name — the record now also backs
 * underlines, strikethroughs and boxes, which differ only in how they are drawn.
 */
export interface Highlight {
  id: string;
  user_id: string;
  document_id: string;
  selected_text: string;
  color: HighlightColor;
  /** How the annotation is drawn. Absent on records written before styles existed. */
  style: AnnotationStyle;
  note: string;
  page_number: number;
  context_before: string;
  context_after: string;
  user_name?: string;
  user_avatar?: string;
  created_at: string;
  updated_at: string;
}

export type HighlightColor = "amber" | "teal" | "blue" | "purple" | "red" | "green";

export type AnnotationStyle = "highlight" | "underline" | "strikethrough" | "box";

export interface HighlightColorDef {
  id: HighlightColor;
  label: string;
  /** CSS rgba string used for mark background */
  rgba: string;
  /** Stronger color for border/badge accent */
  accent: string;
  /** Number key that applies this color from the annotation toolbar. */
  key: string;
  /**
   * The fill a highlight gets in an exported PDF, as RGB in 0–1. Lighter than
   * `accent`: PDF viewers multiply a highlight into the page, and a saturated
   * ink there would bury the words it marks.
   */
  tint: [number, number, number];
}

export const HIGHLIGHT_COLORS: HighlightColorDef[] = [
  { id: "amber",  label: "Yellow", rgba: "rgba(250,204,21,0.42)",  accent: "#e0a100", key: "1", tint: [1.0, 0.86, 0.36] },
  { id: "green",  label: "Green",  rgba: "rgba(74,222,128,0.38)",  accent: "#16a34a", key: "2", tint: [0.62, 0.90, 0.66] },
  { id: "teal",   label: "Teal",   rgba: "rgba(45,212,191,0.36)",  accent: "#0d9488", key: "3", tint: [0.55, 0.88, 0.84] },
  { id: "blue",   label: "Blue",   rgba: "rgba(96,165,250,0.36)",  accent: "#3b82f6", key: "4", tint: [0.64, 0.79, 1.0] },
  { id: "purple", label: "Purple", rgba: "rgba(167,139,250,0.38)", accent: "#7c3aed", key: "5", tint: [0.81, 0.73, 1.0] },
  { id: "red",    label: "Red",    rgba: "rgba(248,113,113,0.36)", accent: "#dc2626", key: "6", tint: [1.0, 0.68, 0.68] },
];

export interface AnnotationStyleDef {
  id: AnnotationStyle;
  label: string;
  /** Single-key shortcut that selects this style while the toolbar is open. */
  key: string;
  /** Shown under the label in the toolbar tooltip. */
  hint: string;
}

export const ANNOTATION_STYLES: AnnotationStyleDef[] = [
  { id: "highlight",     label: "Highlight",     key: "h", hint: "Fill behind the text" },
  { id: "underline",     label: "Underline",     key: "u", hint: "Rule under the text" },
  { id: "strikethrough", label: "Strikethrough", key: "s", hint: "Line through the text" },
  { id: "box",           label: "Box",           key: "b", hint: "Outline around the text" },
];

export const DEFAULT_HIGHLIGHT_COLOR: HighlightColor = "amber";
export const DEFAULT_ANNOTATION_STYLE: AnnotationStyle = "highlight";

const COLOR_IDS = new Set<string>(HIGHLIGHT_COLORS.map((c) => c.id));
const STYLE_IDS = new Set<string>(ANNOTATION_STYLES.map((s) => s.id));

export function isHighlightColor(value: unknown): value is HighlightColor {
  return typeof value === "string" && COLOR_IDS.has(value);
}

export function isAnnotationStyle(value: unknown): value is AnnotationStyle {
  return typeof value === "string" && STYLE_IDS.has(value);
}

/** A colour's accent as RGB in 0–1, for the strokes of an exported PDF. */
export function accentRgb(color: string): [number, number, number] {
  const hex = colorDef(color).accent.slice(1);
  return [0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255) as [number, number, number];
}

export function colorDef(color: string): HighlightColorDef {
  return HIGHLIGHT_COLORS.find((c) => c.id === color) ?? HIGHLIGHT_COLORS[0];
}

export function styleDef(style: string): AnnotationStyleDef {
  return ANNOTATION_STYLES.find((s) => s.id === style) ?? ANNOTATION_STYLES[0];
}

/**
 * Clamp a record from the server (or from an older client's cache) to values the
 * renderer knows how to draw. Rows written before annotation styles existed
 * carry no `style` at all and must read back as plain fills.
 */
export function normalizeHighlight(h: Highlight): Highlight {
  const color = isHighlightColor(h.color) ? h.color : DEFAULT_HIGHLIGHT_COLOR;
  const style = isAnnotationStyle(h.style) ? h.style : DEFAULT_ANNOTATION_STYLE;
  if (color === h.color && style === h.style) return h;
  return { ...h, color, style };
}

export async function fetchHighlights(documentId: string): Promise<Highlight[]> {
  const res = await getPrefetchable(`/api/user/highlights?document_id=${encodeURIComponent(documentId)}`);
  if (!res.ok) return [];
  const rows: Highlight[] = await res.json();
  return Array.isArray(rows) ? rows.map(normalizeHighlight) : [];
}

export async function createHighlight(payload: {
  document_id: string;
  selected_text: string;
  color: HighlightColor;
  style: AnnotationStyle;
  note: string;
  page_number: number;
  context_before: string;
  context_after: string;
}): Promise<Highlight | null> {
  const res = await authFetch("/api/user/highlights", {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
  if (!res.ok) return null;
  return normalizeHighlight(await res.json());
}

/**
 * Patch an annotation. Omitted fields are left untouched server-side, so a
 * recolor never clobbers a note that is being edited in another pane.
 */
export interface HighlightPatch {
  color?: HighlightColor;
  style?: AnnotationStyle;
  note?: string;
}

export async function updateHighlight(id: string, patch: HighlightPatch): Promise<Highlight | null> {
  const res = await authFetch(`/api/user/highlights/${id}`, {
    method: "PATCH",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(patch),
  });
  if (!res.ok) return null;
  return normalizeHighlight(await res.json());
}

export async function deleteHighlight(id: string): Promise<boolean> {
  const res = await authFetch(`/api/user/highlights/${id}`, {
    method: "DELETE",
    credentials: "include",
  });
  return res.ok;
}

/** Format an annotation as a quotable line, with a BibTeX citation when we have one. */
export function formatQuote(h: Highlight, bibtexKey?: string): string {
  const cite = bibtexKey ? ` [@${bibtexKey}, p.${h.page_number}]` : ` (p.${h.page_number})`;
  const quote = `"${h.selected_text}"${cite}`;
  return h.note.trim() ? `${quote}\n${h.note.trim()}` : quote;
}
