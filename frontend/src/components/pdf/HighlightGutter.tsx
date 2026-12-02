import { useMemo } from "react";
import { colorDef, styleDef, type Highlight } from "../../lib/highlights";

interface Props {
  /** All annotations for the document. */
  highlights: Highlight[];
  /** Total number of pages. Used to map an annotation's page → vertical offset on the strip. */
  numPages: number;
  /** Click handler — receives the annotation to focus. */
  onJump: (hl: Highlight) => void;
  /** The annotation whose card is open, drawn larger so the strip tracks where you are. */
  activeId?: string | null;
}

/**
 * Vertical marker strip for annotations: a colored bar per annotation, placed
 * along the strip by page, so the whole document's markup is legible at a
 * glance and any of it is one click away.
 *
 * Annotations that land on the same page are fanned out rather than stacked on
 * one pixel — otherwise a page you worked over reads as a single mark.
 */
export default function HighlightGutter({ highlights, numPages, onJump, activeId }: Props) {
  const markers = useMemo(() => {
    const byPage = new Map<number, Highlight[]>();
    for (const h of highlights) {
      const bucket = byPage.get(h.page_number);
      if (bucket) bucket.push(h); else byPage.set(h.page_number, [h]);
    }
    const out: Array<{ hl: Highlight; top: number }> = [];
    const span = Math.max(1, numPages - 1);
    for (const [page, group] of byPage) {
      const base = ((page - 1) / span) * 100;
      group.sort((a, b) => a.created_at.localeCompare(b.created_at));
      for (let i = 0; i < group.length; i++) {
        // Fan within the page's own slice of the strip, never past the next page.
        const spread = Math.min(i * 0.9, 100 / span * 0.8);
        out.push({ hl: group[i], top: Math.min(99, base + spread) });
      }
    }
    return out;
  }, [highlights, numPages]);

  if (numPages <= 0 || markers.length === 0) return null;

  return (
    <div className="pdf-hl-gutter" aria-label="Annotation markers">
      {markers.map(({ hl, top }) => (
        <button
          key={hl.id}
          type="button"
          className={`pdf-hl-gutter__marker pdf-hl-gutter__marker--${hl.style}${hl.id === activeId ? " pdf-hl-gutter__marker--active" : ""}`}
          style={{ top: `${top}%`, ["--anno-accent" as string]: colorDef(hl.color).accent }}
          title={`p.${hl.page_number} · ${styleDef(hl.style).label}\n${hl.selected_text.slice(0, 80)}${hl.note ? `\nNote: ${hl.note.slice(0, 60)}` : ""}`}
          onClick={() => onJump(hl)}
          aria-label={`Jump to ${styleDef(hl.style).label.toLowerCase()} on page ${hl.page_number}`}
        />
      ))}
    </div>
  );
}
