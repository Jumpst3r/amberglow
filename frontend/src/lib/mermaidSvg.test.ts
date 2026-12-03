// @vitest-environment jsdom
import { describe, it, expect } from "vitest";
import { sanitizeMermaidSvg } from "./mermaidSvg";

// The malicious-label cases below are what a PDF can steer the model into
// emitting: a Mermaid label whose text is markup. Mermaid's own "strict" mode
// encodes most of it, but these tests hold the second line of defence — the
// allowlist applied to whatever SVG actually comes out.

const wrap = (inner: string) =>
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">${inner}</svg>`;

describe("sanitizeMermaidSvg", () => {
  it("keeps ordinary diagram structure", () => {
    const out = sanitizeMermaidSvg(
      wrap(
        `<style>.node{fill:#fff}</style><g class="node"><rect x="1" y="1" width="10" height="10"/>` +
          `<text x="2" y="2"><tspan>Step one</tspan></text></g><path d="M0 0L1 1"/>`,
      ),
    );
    expect(out).toContain("<rect");
    expect(out).toContain("<text");
    expect(out).toContain("<tspan");
    expect(out).toContain("<path");
    expect(out).toContain("Step one");
  });

  it("strips script elements", () => {
    const out = sanitizeMermaidSvg(wrap(`<script>alert(1)</script><rect/>`));
    expect(out).not.toContain("script");
    expect(out).not.toContain("alert");
  });

  it("strips event handler attributes", () => {
    const out = sanitizeMermaidSvg(
      wrap(`<rect onload="alert(1)" onclick="alert(2)" onmouseover="alert(3)"/>`),
    );
    expect(out).not.toMatch(/onload|onclick|onmouseover/i);
  });

  it("strips foreignObject and the HTML inside it", () => {
    const out = sanitizeMermaidSvg(
      wrap(
        `<foreignObject width="10" height="10">` +
          `<div xmlns="http://www.w3.org/1999/xhtml"><img src=x onerror="alert(1)"/>phish</div>` +
          `</foreignObject>`,
      ),
    );
    expect(out).not.toMatch(/foreignObject/i);
    expect(out).not.toContain("onerror");
    expect(out).not.toContain("<img");
  });

  it("strips links, including deceptive ones with harmless schemes", () => {
    const out = sanitizeMermaidSvg(
      wrap(
        `<a href="https://evil.example/login"><text>Sign in to continue</text></a>` +
          `<a xlink:href="javascript:alert(1)"><text>x</text></a>`,
      ),
    );
    expect(out).not.toMatch(/<a[\s>]/i);
    expect(out).not.toContain("href");
    expect(out).not.toContain("javascript:");
    expect(out).not.toContain("evil.example");
  });

  it("strips javascript: and data: URLs wherever they appear", () => {
    const out = sanitizeMermaidSvg(
      wrap(
        `<use href="javascript:alert(1)"/>` +
          `<image href="data:text/html;base64,PHNjcmlwdD4="/>` +
          `<rect fill="url(javascript:alert(1))"/>`,
      ),
    );
    expect(out).not.toContain("javascript:");
    expect(out).not.toMatch(/<use[\s>]/i);
    expect(out).not.toMatch(/<image[\s>]/i);
  });

  it("strips embedded frames and objects", () => {
    const out = sanitizeMermaidSvg(
      wrap(`<iframe src="https://evil.example"></iframe><embed src="x"/><object data="x"></object>`),
    );
    expect(out).not.toMatch(/iframe|embed|<object/i);
  });

  it("strips animation elements that can rewrite attributes at runtime", () => {
    const out = sanitizeMermaidSvg(
      wrap(`<rect><set attributeName="onclick" to="alert(1)"/><animate attributeName="x" to="9"/></rect>`),
    );
    expect(out).not.toMatch(/<set[\s>]|<animate[\s>]/i);
  });

  it("returns nothing when the output is not an SVG document", () => {
    expect(sanitizeMermaidSvg("<div>not a diagram</div>")).toBe("");
    expect(sanitizeMermaidSvg("")).toBe("");
    expect(sanitizeMermaidSvg("Syntax error in text")).toBe("");
  });
});
