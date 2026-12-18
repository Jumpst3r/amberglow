/**
 * The text of a range over a pdf.js text layer, with its line breaks kept.
 *
 * `Range.toString()` reads only text nodes, and pdf.js ends a line with a
 * `<br>`, not a character, so the last word of one line ran into the first of
 * the next ("SensorsA. Example"). Here a `<br>` reads as a space, except after
 * a hyphen, where the line was broken inside a word ("energy-" / "aware").
 * Runs of whitespace come out as one space.
 */
export function rangeText(range: Range): string {
  const root = range.commonAncestorContainer;
  let out = "";
  if (root.nodeType === Node.TEXT_NODE) {
    out = (root.textContent ?? "").slice(range.startOffset, range.endOffset);
  } else {
    const doc = root.ownerDocument ?? document;
    const walker = doc.createTreeWalker(root, NodeFilter.SHOW_TEXT | NodeFilter.SHOW_ELEMENT);
    for (let n: Node | null = walker.currentNode; n; n = walker.nextNode()) {
      if (n === root || !range.intersectsNode(n)) continue;
      if (n.nodeType === Node.TEXT_NODE) {
        const s = n.textContent ?? "";
        const start = n === range.startContainer ? range.startOffset : 0;
        const end = n === range.endContainer ? range.endOffset : s.length;
        out += s.slice(start, end);
      } else if ((n as Element).tagName === "BR") {
        out += "\n";
      }
    }
  }
  return out.replace(/([-\u00AD])\n/g, "$1").replace(/\s+/g, " ");
}

/**
 * The space to set between a highlight's quote and the context beside it.
 * The context is the page text right next to the quote, so it carries its
 * own space where the page has one. Highlights saved before line breaks were
 * read (see rangeText) can lack one between two words on either side of a
 * line break: those get a space, while "energy" + "-aware" stays one word.
 */
export function joinSpace(left: string, right: string): string {
  if (!left || !right) return "";
  const a = left[left.length - 1];
  const b = right[0];
  return /[\p{L}\p{N}]/u.test(a) && /[\p{L}\p{N}]/u.test(b) ? " " : "";
}
