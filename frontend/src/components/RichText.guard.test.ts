import { describe, expect, it } from "vitest";

// Text the model wrote or a source supplied is drawn only through RichText
// (components/RichText.tsx), so math, markdown and LaTeX read the same
// everywhere. This reads the app's source to keep it that way: a new display
// path that renders such text raw, or a second markdown pipeline, fails here.
// Deployment code under hosted/ renders its own content and is not read.

const SOURCES = import.meta.glob<string>(["/src/**/*.{ts,tsx}", "!/src/**/*.test.{ts,tsx}", "!/src/hosted/**"], {
  query: "?raw",
  import: "default",
  eager: true,
});

const files = Object.entries(SOURCES).map(([path, src]) => ({ path: path.replace(/^\/src\//, ""), src }));

/** Fields that hold model- or source-written text. */
const FIELDS = ["abstract", "quote", "verbatimQuote", "passage", "tldr", "summary", "rationale", "answer"];

// A field drawn as a JSX child: `>{work.abstract}<`, `“{quote}”`.
const RAW_CHILD = new RegExp(String.raw`[>“‘]\s*\{\s*((?:[\w$]+[?!]?\.)*(?:${FIELDS.join("|")}))\s*\}`, "g");

/** Raw children that are not model or source text, by file. */
const ALLOWED_RAW: Record<string, string[]> = {
  // Summary lines the app composes itself (counts, stages, a heading).
  "components/conversation/ResearchTrail.tsx": ["summary"],
  "components/library/ImportingTray.tsx": ["summary"],
  "components/admin/ui.tsx": ["summary"],
  "components/settings/ui.tsx": ["summary"],
  // The server tools' own descriptions.
  "components/McpServer.tsx": ["t.summary"],
};

describe("model and source text goes through RichText", () => {
  it("reads the app's source", () => {
    expect(files.length).toBeGreaterThan(50);
    expect(files.some((f) => f.path === "components/RichText.tsx")).toBe(true);
  });

  it("only RichText uses react-markdown", () => {
    const users = files
      .filter((f) => /^\s*import\s+(?!type\b)[^;]*from\s+["']react-markdown["']/m.test(f.src))
      .map((f) => f.path);
    expect(users).toEqual(["components/RichText.tsx"]);
  });

  it("no component draws such text as a raw JSX child", () => {
    const found: string[] = [];
    for (const { path, src } of files) {
      if (!path.endsWith(".tsx")) continue;
      for (const m of src.matchAll(RAW_CHILD)) {
        if (ALLOWED_RAW[path]?.includes(m[1])) continue;
        found.push(`${path}: {${m[1]}}`);
      }
    }
    expect(found).toEqual([]);
  });

  it("the check finds a raw abstract", () => {
    const sample = '<p className="x">{work.abstract}</p> <p>“{card.quote}”</p> title={abstract}';
    expect([...sample.matchAll(RAW_CHILD)].map((m) => m[1])).toEqual(["work.abstract", "card.quote"]);
  });
});
