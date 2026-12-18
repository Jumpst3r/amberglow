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
