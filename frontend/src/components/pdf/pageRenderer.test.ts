import { describe, it, expect } from "vitest";
import { makePageRenderer } from "./pageRenderer";
import type { ItemRanges } from "./textMatching";
import type { AnnotationDraft } from "./types";
import type { Highlight } from "../../lib/highlights";

function makeHighlight(over: Partial<Highlight> = {}): Highlight {
  return {
    id: "h1",
    user_id: "reader@example.com",
    document_id: "d1",
    selected_text: "gradient descent",
    color: "amber",
    style: "highlight",
    note: "",
    page_number: 1,
    context_before: "",
    context_after: "",
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    ...over,
  };
}

function makeDraft(over: Partial<AnnotationDraft> = {}): AnnotationDraft {
  return {
    anchorRect: { top: 0, left: 0, width: 10, height: 10 },
    selectedText: "gradient descent",
    pageNumber: 1,
    contextBefore: "",
    contextAfter: "",
    color: "teal",
    style: "underline",
    note: "",
    noteOpen: false,
    pendingItems: new Map([[0, [0, 1000] as const]]),
    occurrences: 1,
    keepsSelection: false,
    ...over,
  };
}

/** Renderer for page 0 carrying a single saved annotation over item 0. */
function rendererFor(highlights: Highlight[], extra: Partial<Parameters<typeof makePageRenderer>[0]> = {}) {
  const inner = new Map<string, ItemRanges>();
  for (const h of highlights) inner.set(h.id, new Map([[0, [0, 1000] as const]]));
  return makePageRenderer({
    pageIndex: 0,
    highlightMap: new Map(),
    searchHits: [],
    hitIdx: 0,
    searchQuery: "",
    userHighlightMap: new Map([[0, inner]]),
    userHighlights: highlights,
    draft: null,
    ...extra,
  });
}

describe("makePageRenderer — annotation styles", () => {
  it("emits the style as a class and an attribute so CSS and hit-testing agree", () => {
    for (const style of ["highlight", "underline", "strikethrough", "box"] as const) {
      const render = rendererFor([makeHighlight({ style })]);
      const html = render!({ str: "gradient descent", itemIndex: 0 });
      expect(html).toContain(`user-hl--style-${style}`);
      expect(html).toContain(`data-hl-style="${style}"`);
      expect(html).toContain('data-hl-id="h1"');
    }
  });

  it("marks the pinned annotation so it can carry a focus ring", () => {
    const render = rendererFor([makeHighlight()], { activeHighlightId: "h1" });
    expect(render!({ str: "gradient descent", itemIndex: 0 })).toContain("user-hl--active");

    const other = rendererFor([makeHighlight()], { activeHighlightId: "h2" });
    expect(other!({ str: "gradient descent", itemIndex: 0 })).not.toContain("user-hl--active");
  });

  it("tags another user's annotation as shared", () => {
    const render = rendererFor([makeHighlight({ user_id: "someone@else.com" })], {
      currentUserId: "reader@example.com",
    });
    expect(render!({ str: "gradient descent", itemIndex: 0 })).toContain("user-hl--shared");
  });

  it("escapes page text rather than letting it reach the DOM as markup", () => {
    const render = rendererFor([makeHighlight({ selected_text: "a<b>c" })]);
    const html = render!({ str: "a<b>c", itemIndex: 0 });
    expect(html).not.toContain("<b>");
    expect(html).toContain("&lt;b&gt;");
  });
});

describe("makePageRenderer — live preview", () => {
  it("draws the draft in its chosen colour and style, and tags it for re-anchoring", () => {
    const render = makePageRenderer({
      pageIndex: 0,
      highlightMap: new Map(),
      searchHits: [],
      hitIdx: 0,
      searchQuery: "",
      userHighlightMap: new Map(),
      userHighlights: [],
      draft: makeDraft(),
    });
    const html = render!({ str: "gradient descent is slow", itemIndex: 0 });
    expect(html).toContain("user-hl--pending");
    expect(html).toContain("user-hl--teal");
    expect(html).toContain("user-hl--style-underline");
    // The toolbar re-measures against this attribute as the page scrolls.
    expect(html).toContain('data-hl-pending="1"');
  });

  it("leaves items outside the selection alone", () => {
    const render = makePageRenderer({
      pageIndex: 0,
      highlightMap: new Map(),
      searchHits: [],
      hitIdx: 0,
      searchQuery: "",
      userHighlightMap: new Map(),
      userHighlights: [],
      draft: makeDraft(),
    });
    expect(render!({ str: "unrelated", itemIndex: 4 })).toBe("unrelated");
  });

  it("does not paint a preview over an item a saved annotation already covers", () => {
    const render = rendererFor([makeHighlight()], { draft: makeDraft() });
    const html = render!({ str: "gradient descent", itemIndex: 0 });
    expect(html).not.toContain("user-hl--pending");
    expect(html).toContain('data-hl-id="h1"');
  });

  it("returns no renderer for a page with nothing to draw", () => {
    const render = makePageRenderer({
      pageIndex: 2,
      highlightMap: new Map(),
      searchHits: [],
      hitIdx: 0,
      searchQuery: "",
      userHighlightMap: new Map(),
      userHighlights: [],
      draft: makeDraft(),
    });
    expect(render).toBeUndefined();
  });
});

describe("makePageRenderer — exact boundaries", () => {
  const base = {
    pageIndex: 0,
    highlightMap: new Map(),
    searchHits: [],
    hitIdx: 0,
    searchQuery: "",
    userHighlights: [makeHighlight()],
    draft: null,
  };

  it("marks only the selected characters of a line, not the whole run", () => {
    const render = makePageRenderer({
      ...base,
      userHighlightMap: new Map([[0, new Map([["h1", new Map([[0, [15, 29] as const]])]])]]),
    });
    const html = render!({ str: "els (chosen at random per trial) and", itemIndex: 0 });
    expect(html).toMatch(/^els \(chosen at <mark[^>]*>random per tri<\/mark>al\) and$/);
  });

  it("previews the draft to the character, too", () => {
    const render = makePageRenderer({
      ...base,
      userHighlights: [],
      userHighlightMap: new Map(),
      draft: makeDraft({ pendingItems: new Map([[0, [0, 8] as const]]) }),
    });
    const html = render!({ str: "uniformly sampled execution", itemIndex: 0 });
    expect(html).toMatch(/^<mark[^>]*data-hl-pending="1"[^>]*>uniforml<\/mark>y sampled execution$/);
  });

  it("paints overlapping annotations that start and stop mid-line", () => {
    const render = makePageRenderer({
      ...base,
      userHighlights: [makeHighlight({ id: "a" }), makeHighlight({ id: "b", color: "teal" })],
      userHighlightMap: new Map([[0, new Map<string, ItemRanges>([
        ["a", new Map([[0, [0, 6] as const]])],
        ["b", new Map([[0, [3, 9] as const]])],
      ])]]),
    });
    const html = render!({ str: "abcdefghij", itemIndex: 0 });
    // Strip tags: the text survives intact and in order.
    expect(html.replace(/<[^>]+>/g, "")).toBe("abcdefghij");
    expect(html.match(/data-hl-id="a"/g)).toHaveLength(2);
    expect(html.match(/data-hl-id="b"/g)).toHaveLength(2);
    expect(html).toContain("user-hl--overlap");
  });

  it("keeps the preview off characters a saved annotation already covers", () => {
    const render = makePageRenderer({
      ...base,
      userHighlightMap: new Map([[0, new Map([["h1", new Map([[0, [0, 4] as const]])]])]]),
      draft: makeDraft({ pendingItems: new Map([[0, [2, 8] as const]]) }),
    });
    const html = render!({ str: "abcdefghij", itemIndex: 0 });
    expect(html).toMatch(/<mark[^>]*data-hl-pending="1"[^>]*>efgh<\/mark>/);
  });
});

describe("makePageRenderer — untrusted PDF text", () => {
  it("escapes the unmarked text items of a page that has a mark", () => {
    // Item 0 carries the annotation; item 7 carries nothing.
    const render = rendererFor([makeHighlight()]);
    const out = render!({ str: '<img src=x onerror="alert(1)"><b>bold</b> & co', itemIndex: 7 });
    expect(out).toBe('&lt;img src=x onerror="alert(1)"&gt;&lt;b&gt;bold&lt;/b&gt; &amp; co');
  });
});
