import DOMPurify from "dompurify";

/**
 * Strict SVG allowlist for rendered Mermaid output.
 *
 * Mermaid source reaching this app is not written by the reader. It is written
 * by the model, from the text of PDFs the reader imported — so a diagram is a
 * document-driven injection surface, not a trusted template. `sanitizeMermaidCode`
 * in `mermaidUtils.ts` is a *syntax* repair pass; it deliberately inserts HTML
 * (`<br/>`) and is not a security boundary.
 *
 * The rendered SVG is assigned with `innerHTML`, so it gets the same treatment
 * answer Markdown already gets from `rehype-sanitize`: nothing renders that is
 * not on the list.
 *
 * What is excluded and why:
 * - `script`, and every `on*` handler attribute — DOMPurify drops both by
 *   default; listed here as intent, not as the only line of defence.
 * - `foreignObject` — the escape hatch back into arbitrary HTML inside an SVG.
 *   Mermaid only emits it for HTML labels, which are off (`htmlLabels:
 *   false`), so forbidding it costs nothing.
 * - `a` — Mermaid's `click` directives are already inert under
 *   `securityLevel: "strict"`, and a link a document can put in front of a
 *   reader inside what looks like our own UI is the deceptive-content case
 *   even when the scheme is harmless.
 * - `use` with a remote `href`, `image`, `iframe`, `embed`, `object` — anything
 *   that pulls a second resource in, which would leak a view and can smuggle
 *   markup of its own.
 */
const FORBIDDEN_TAGS = [
  "script",
  "foreignObject",
  "a",
  "iframe",
  "embed",
  "object",
  "image",
  "use",
  "set",
  "animate",
  "animateTransform",
  "animateMotion",
  "handler",
  "listener",
];

const FORBIDDEN_ATTRS = [
  "href",
  "xlink:href",
  "xlink:show",
  "xlink:actuate",
  "formaction",
  "action",
  "ping",
  "target",
];

/**
 * Schemes that must not appear in any attribute value.
 *
 * DOMPurify checks these on the attributes it knows to be URIs (`href`, `src`,
 * …). SVG has others that take a URL without being URI attributes — a paint
 * attribute like `fill="url(…)"`, `clip-path`, `filter`, `marker-start`. Those
 * are funcIRI references and browsers do not execute a script scheme through
 * them, but "no browser does this today" is not the same as "this is not a
 * script URL in our markup", so they are removed as well.
 */
const DANGEROUS_SCHEME = /(?:javascript|vbscript|data|blob|file)\s*:/i;

/**
 * Sanitizes a Mermaid-rendered SVG string, returning markup safe to assign via
 * `innerHTML`. Returns an empty string when the input is not an SVG document at
 * all, so a container is never filled with something we did not recognize.
 */
export function sanitizeMermaidSvg(svg: string): string {
  const fragment = DOMPurify.sanitize(svg, {
    USE_PROFILES: { svg: true, svgFilters: true },
    FORBID_TAGS: FORBIDDEN_TAGS,
    FORBID_ATTR: FORBIDDEN_ATTRS,
    // A fragment rather than a string, so the scheme sweep below can work on
    // real attributes instead of pattern-matching serialized markup.
    RETURN_DOM_FRAGMENT: true,
  });
  // DOMPurify's types allow no fragment at all (3.5.1 on); nothing to show.
  if (!fragment) return "";

  for (const el of fragment.querySelectorAll("*")) {
    for (const attr of Array.from(el.attributes)) {
      if (DANGEROUS_SCHEME.test(attr.value)) {
        el.removeAttribute(attr.name);
      }
    }
  }

  const holder = document.createElement("div");
  holder.appendChild(fragment);
  const cleaned = holder.innerHTML;

  // Mermaid always produces a root <svg>. Anything else means the render
  // returned something we do not understand, and guessing is not a safe
  // failure mode.
  if (!/^\s*<svg[\s>]/i.test(cleaned)) return "";
  return cleaned;
}
