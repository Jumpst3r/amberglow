import { lazyWithPreload } from "./lazyWithPreload";

/**
 * Pages that are their own chunk and are reached from the sidebar. Declared
 * here rather than in App.tsx so the sidebar can start fetching one when the
 * pointer heads for its link (preloadOnIntent), and the click lands on code
 * that is already there.
 */
export const AdminConsole = lazyWithPreload(() => import("../components/AdminConsole"));
export const McpServer = lazyWithPreload(() => import("../components/McpServer"));
export const ExtensionPage = lazyWithPreload(() => import("../components/ExtensionPage"));
export const SettingsPage = lazyWithPreload(() => import("../components/settings/SettingsPage"));

/** Props that start fetching a page's code on hover or keyboard focus. */
export function preloadOnIntent(chunk: { preload: () => Promise<unknown> }) {
  const go = () => { void chunk.preload().catch(() => {}); };
  return { onPointerEnter: go, onFocus: go };
}
