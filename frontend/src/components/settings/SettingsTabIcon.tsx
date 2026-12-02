import type { ReactNode } from "react";
import type { SettingsTabId } from "./tabs";

/**
 * The glyph beside each section in the navigation.
 *
 * Drawn to the sidebar's own recipe (24px grid, 2px round strokes, no fill)
 * so the settings list reads as part of the same chrome rather than a second
 * icon set.
 */
function Glyph({ children }: { children: ReactNode }) {
  return (
    <svg
      className="settings-glyph"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {children}
    </svg>
  );
}

const ICONS: Record<SettingsTabId, ReactNode> = {
  account: (
    <Glyph>
      <path d="M12 3l7 3v5c0 4.5-3 8.2-7 10-4-1.8-7-5.5-7-10V6z" />
      <path d="M9.5 12l2 2 3.5-4" />
    </Glyph>
  ),
  profile: (
    <Glyph>
      <circle cx="12" cy="8" r="4" />
      <path d="M4 21c0-4.4 3.6-7 8-7s8 2.6 8 7" />
    </Glyph>
  ),
  appearance: (
    <Glyph>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 3v18" />
      <path d="M12 7.500l6.8-2" />
      <path d="M12 12h9" />
      <path d="M12 16.500l6.8 2" />
    </Glyph>
  ),
  integrations: (
    <Glyph>
      <path d="M12 3v12" />
      <polyline points="7 10 12 15 17 10" />
      <path d="M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2" />
    </Glyph>
  ),
  mcp: (
    <Glyph>
      <polyline points="5 8 9 12 5 16" />
      <line x1="12" y1="16" x2="19" y2="16" />
      <rect x="2" y="3" width="20" height="18" rx="2.5" />
    </Glyph>
  ),
  extension: (
    <Glyph>
      <path d="M10 4a2 2 0 1 1 4 0v2h4a1 1 0 0 1 1 1v4h-2a2 2 0 1 0 0 4h2v4a1 1 0 0 1-1 1h-4v-2a2 2 0 1 0-4 0v2H6a1 1 0 0 1-1-1v-4H4a2 2 0 1 1 0-4h1V7a1 1 0 0 1 1-1h4z" />
    </Glyph>
  ),
  citations: (
    <Glyph>
      <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
      <polyline points="14 3 14 8 19 8" />
      <line x1="9" y1="13" x2="15" y2="13" />
      <line x1="9" y1="17" x2="13" y2="17" />
    </Glyph>
  ),
  data: (
    <Glyph>
      <ellipse cx="12" cy="5.5" rx="8" ry="3" />
      <path d="M4 5.500v6c0 1.7 3.6 3 8 3s8-1.3 8-3v-6" />
      <path d="M4 11.500v6c0 1.7 3.6 3 8 3s8-1.3 8-3v-6" />
    </Glyph>
  ),
};

export default function SettingsTabIcon({ id }: { id: SettingsTabId }) {
  return ICONS[id];
}
