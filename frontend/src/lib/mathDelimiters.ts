/**
 * Model text sometimes writes math in LaTeX's own delimiters, `\(…\)` and
 * `\[…\]`. Markdown reads `\(` as an escaped bracket, so "\(\tau = 0.2\)"
 * shows as "(\tau = 0.2)". remark-math reads `$…$` and `$$…$$`: this rewrites
 * the one into the other, leaving code spans and fenced code untouched.
 */
export function normalizeMathDelimiters(markdown: string): string {
  return markdown.replace(
    /(`+)[\s\S]*?\1|\\\[([\s\S]+?)\\\]|\\\(([\s\S]+?)\\\)/g,
    (match, _ticks: string | undefined, display: string | undefined, inline: string | undefined) => {
      if (display !== undefined) return `$$${display.trim()}$$`;
      if (inline !== undefined) return `$${inline.trim()}$`;
      return match;
    },
  );
}
