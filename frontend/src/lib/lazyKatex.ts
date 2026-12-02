import { useSyncExternalStore } from "react";

/**
 * rehype-katex, loaded only once an answer actually contains math.
 *
 * KaTeX is ~270KB of minified script plus its stylesheet and fonts. Imported
 * statically by the answer renderers, it rode in the conversation page's
 * chunk, which every session preloads at sign-in, so everyone paid for it
 * and few answers use it.
 *
 * `rehypeKatexLazy` stands in for the plugin. Until KaTeX is here it leaves
 * the tree alone (the formula shows as its source for a moment) and starts
 * the download when it sees a math node; components that render answers call
 * `useKatexReady()` so they re-render, and re-run the plugin, once it lands.
 */

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Transformer = (tree: any, file?: any) => unknown;
type Attacher = (this: unknown, options?: unknown) => Transformer | void;

let realPlugin: Attacher | null = null;
let loading: Promise<void> | null = null;
let ready = false;
const listeners = new Set<() => void>();

export function loadKatex(): Promise<void> {
  loading ??= Promise.all([import("rehype-katex"), import("katex/dist/katex.min.css")])
    .then(([mod]) => {
      realPlugin = mod.default as unknown as Attacher;
      ready = true;
      for (const l of listeners) l();
    })
    .catch((err) => {
      loading = null; // a failed chunk load may succeed on the next answer
      throw err;
    });
  return loading;
}

const MATH_CLASSES = ["math-inline", "math-display", "language-math"];

// eslint-disable-next-line @typescript-eslint/no-explicit-any
function hasMathNode(node: any): boolean {
  const cls = node?.properties?.className;
  if (Array.isArray(cls) && cls.some((c: unknown) => typeof c === "string" && MATH_CLASSES.includes(c))) return true;
  return Array.isArray(node?.children) && node.children.some(hasMathNode);
}

export function rehypeKatexLazy(this: unknown, options?: unknown): Transformer {
  if (realPlugin) {
    const t = realPlugin.call(this, options);
    if (t) return t;
  }
  return (tree) => {
    if (realPlugin || !hasMathNode(tree)) return;
    void loadKatex().catch(() => {});
  };
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

/** Re-render once KaTeX has loaded, so answers drawn before it re-render with it. */
export function useKatexReady(): boolean {
  return useSyncExternalStore(subscribe, () => ready, () => ready);
}
