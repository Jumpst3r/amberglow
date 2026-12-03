import type { AnnotationStyle } from "../../lib/highlights";

/**
 * Glyphs for the annotation surfaces.
 *
 * The four style icons are the ones a reader already knows from a text editor:
 * a marker for a fill, an underlined U, a struck-through S, a framed letter.
 * They stay distinct at 14px, where four variations on "two lines of text" do not.
 */

const svgProps = {
  viewBox: "0 0 24 24",
  fill: "none",
  stroke: "currentColor",
  strokeWidth: 2,
  strokeLinecap: "round",
  strokeLinejoin: "round",
  "aria-hidden": true,
} as const;

export function StyleIcon({ style, size = 15 }: { style: AnnotationStyle; size?: number }) {
  switch (style) {
    case "underline":
      return (
        <svg {...svgProps} width={size} height={size}>
          <path d="M7 4v6a5 5 0 0 0 10 0V4" />
          <line x1="5" y1="20" x2="19" y2="20" />
        </svg>
      );
    case "strikethrough":
      return (
        <svg {...svgProps} width={size} height={size}>
          <path d="M16.5 7.5C16 5.5 14.3 4.5 12 4.5c-2.6 0-4.5 1.3-4.5 3.4 0 1 .4 1.7 1 2.3" />
          <path d="M7.2 16.3c.5 2 2.3 3.2 4.8 3.2 2.8 0 4.7-1.4 4.7-3.6 0-.7-.2-1.3-.5-1.8" />
          <line x1="4" y1="12" x2="20" y2="12" />
        </svg>
      );
    case "box":
      return (
        <svg {...svgProps} width={size} height={size}>
          <rect x="3.5" y="3.5" width="17" height="17" rx="3" strokeWidth="1.75" />
          <path d="M8.5 16.5 12 7.5l3.5 9" />
          <line x1="9.7" y1="13.7" x2="14.3" y2="13.7" />
        </svg>
      );
    case "highlight":
    default:
      return (
        <svg {...svgProps} width={size} height={size}>
          <path d="m9 11-6 6v3h9l3-3" />
          <path d="m22 12-4.6 4.6a2 2 0 0 1-2.8 0l-5.2-5.2a2 2 0 0 1 0-2.8L14 4" />
        </svg>
      );
  }
}

export function NoteIcon({ size = 15 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <path d="M21 15a2 2 0 0 1-2 2H8l-4 4V5a2 2 0 0 1 2-2h13a2 2 0 0 1 2 2z" />
    </svg>
  );
}

export function CopyIcon({ size = 14 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <rect x="9" y="9" width="12" height="12" rx="2" />
      <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
    </svg>
  );
}

export function CheckIcon({ size = 14 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <polyline points="20 6 9 17 4 12" />
    </svg>
  );
}

export function TrashIcon({ size = 14 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <path d="M3 6h18" />
      <path d="M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2" />
      <path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" />
    </svg>
  );
}

export function CloseIcon({ size = 13 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <line x1="18" y1="6" x2="6" y2="18" />
      <line x1="6" y1="6" x2="18" y2="18" />
    </svg>
  );
}

export function ChevronIcon({ dir, size = 12 }: { dir: "left" | "right"; size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <polyline points={dir === "left" ? "15 18 9 12 15 6" : "9 18 15 12 9 6"} />
    </svg>
  );
}

export function SelectAllIcon({ size = 14 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <path d="M4 7V5a1 1 0 0 1 1-1h2M17 4h2a1 1 0 0 1 1 1v2M20 17v2a1 1 0 0 1-1 1h-2M7 20H5a1 1 0 0 1-1-1v-2" />
      <line x1="8" y1="10" x2="16" y2="10" />
      <line x1="8" y1="14" x2="13" y2="14" />
    </svg>
  );
}

export function DownloadIcon({ size = 14 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
      <polyline points="7 10 12 15 17 10" />
      <line x1="12" y1="15" x2="12" y2="3" />
    </svg>
  );
}

export function ImportIcon({ size = 14 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
      <polyline points="17 8 12 3 7 8" />
      <line x1="12" y1="3" x2="12" y2="15" />
    </svg>
  );
}

export function SearchIcon({ size = 14 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <circle cx="11" cy="11" r="7" />
      <line x1="21" y1="21" x2="16.5" y2="16.5" />
    </svg>
  );
}

export function SortIcon({ size = 14 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <path d="M7 4v16" />
      <path d="m3 8 4-4 4 4" />
      <path d="M17 20V4" />
      <path d="m21 16-4 4-4-4" />
    </svg>
  );
}

/** "Show me where": a crosshair over the spot on the page. */
export function LocateIcon({ size = 14 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <circle cx="12" cy="12" r="7" />
      <circle cx="12" cy="12" r="2" />
      <line x1="12" y1="1.5" x2="12" y2="5" />
      <line x1="12" y1="19" x2="12" y2="22.5" />
      <line x1="1.5" y1="12" x2="5" y2="12" />
      <line x1="19" y1="12" x2="22.5" y2="12" />
    </svg>
  );
}

export function ExternalIcon({ size = 14 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
      <polyline points="15 3 21 3 21 9" />
      <line x1="10" y1="14" x2="21" y2="3" />
    </svg>
  );
}

export function BackIcon({ size = 14 }: { size?: number }) {
  return (
    <svg {...svgProps} width={size} height={size}>
      <polyline points="9 14 4 9 9 4" />
      <path d="M20 20v-7a4 4 0 0 0-4-4H4" />
    </svg>
  );
}
