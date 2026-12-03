import { describe, it, expect } from "vitest";
import {
  ANNOTATION_STYLES,
  DEFAULT_ANNOTATION_STYLE,
  DEFAULT_HIGHLIGHT_COLOR,
  HIGHLIGHT_COLORS,
  colorDef,
  formatQuote,
  isAnnotationStyle,
  isHighlightColor,
  normalizeHighlight,
  styleDef,
  type Highlight,
} from "./highlights";

function makeHighlight(over: Partial<Highlight> = {}): Highlight {
  return {
    id: "h1",
    user_id: "reader@example.com",
    document_id: "d1",
    selected_text: "attention is all you need",
    color: "amber",
    style: "highlight",
    note: "",
    page_number: 3,
    context_before: "",
    context_after: "",
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    ...over,
  };
}

describe("colour and style tables", () => {
  it("gives every colour and style a unique shortcut key", () => {
    const colorKeys = HIGHLIGHT_COLORS.map((c) => c.key);
    const styleKeys = ANNOTATION_STYLES.map((s) => s.key);
    expect(new Set(colorKeys).size).toBe(colorKeys.length);
    expect(new Set(styleKeys).size).toBe(styleKeys.length);
    // Colour keys are digits and style keys are letters, so the toolbar can
    // dispatch a keystroke without the two tables colliding.
    expect(colorKeys.every((k) => /^[0-9]$/.test(k))).toBe(true);
    expect(styleKeys.every((k) => /^[a-z]$/.test(k))).toBe(true);
    expect(colorKeys.some((k) => styleKeys.includes(k))).toBe(false);
  });

  it("falls back to the first entry for values it doesn't know", () => {
    expect(colorDef("chartreuse").id).toBe(DEFAULT_HIGHLIGHT_COLOR);
    expect(styleDef("squiggle").id).toBe(DEFAULT_ANNOTATION_STYLE);
    expect(colorDef("teal").accent).toBe("#0d9488");
    expect(styleDef("box").label).toBe("Box");
  });
});

describe("guards", () => {
  it("accepts only known colours and styles", () => {
    expect(isHighlightColor("purple")).toBe(true);
    expect(isHighlightColor("mauve")).toBe(false);
    expect(isHighlightColor(null)).toBe(false);
    expect(isAnnotationStyle("strikethrough")).toBe(true);
    expect(isAnnotationStyle("")).toBe(false);
    expect(isAnnotationStyle(undefined)).toBe(false);
  });
});

describe("normalizeHighlight", () => {
  it("reads a record written before styles existed as a plain fill", () => {
    const legacy = makeHighlight({ style: undefined as unknown as Highlight["style"] });
    expect(normalizeHighlight(legacy).style).toBe("highlight");
  });

  it("clamps an unknown colour rather than rendering nothing", () => {
    const odd = makeHighlight({ color: "neon" as unknown as Highlight["color"] });
    expect(normalizeHighlight(odd).color).toBe("amber");
  });

  it("returns the same object when nothing needs clamping", () => {
    const ok = makeHighlight({ color: "blue", style: "underline" });
    expect(normalizeHighlight(ok)).toBe(ok);
  });
});

describe("formatQuote", () => {
  it("cites the BibTeX key and page when one is known", () => {
    expect(formatQuote(makeHighlight(), "vaswani2017")).toBe(
      '"attention is all you need" [@vaswani2017, p.3]',
    );
  });

  it("falls back to the page alone", () => {
    expect(formatQuote(makeHighlight())).toBe('"attention is all you need" (p.3)');
  });

  it("carries the note on its own line", () => {
    expect(formatQuote(makeHighlight({ note: "  the whole paper  " }))).toBe(
      '"attention is all you need" (p.3)\nthe whole paper',
    );
  });
});
