/** The pane's line icons: 16px, drawn with currentColor on a 24px grid. */

const PATHS = {
  search: <><circle cx="11" cy="11" r="6.5" /><path d="m20 20-4.2-4.2" /></>,
  quote: <g fill="currentColor" stroke="none"><path d="M7.2 6.5c-2.3 0-4 1.7-4 4s1.6 3.8 3.7 3.8c.3 0 .5 0 .7-.1-.4 1.6-1.6 2.9-3.3 3.6l.7 1.6c3.6-1.2 6.2-4.3 6.2-8.5 0-2.6-1.6-4.4-4-4.4z" /><path d="M17.2 6.5c-2.3 0-4 1.7-4 4s1.6 3.8 3.7 3.8c.3 0 .5 0 .7-.1-.4 1.6-1.6 2.9-3.3 3.6l.7 1.6c3.6-1.2 6.2-4.3 6.2-8.5 0-2.6-1.6-4.4-4-4.4z" /></g>,
  plus: <path d="M12 5v14M5 12h14" />,
  check: <path d="m5 12.5 4.5 4.5L19 7.5" />,
  close: <path d="M6 6l12 12M18 6 6 18" />,
  chevron: <path d="m7 10 5 5 5-5" />,
  back: <path d="M15 5l-7 7 7 7" />,
  bibliography: <><path d="M5 4.5h10.5a2 2 0 0 1 2 2V19H7a2 2 0 0 1-2-2z" /><path d="M5 17a2 2 0 0 1 2-2h10.5" /><path d="M9 8.5h5M9 11.5h3" /></>,
  refresh: <><path d="M19.5 8.5A8 8 0 0 0 5 9" /><path d="M19.5 4v4.5H15" /><path d="M4.5 15.5A8 8 0 0 0 19 15" /><path d="M4.5 20v-4.5H9" /></>,
  preferences: <><path d="M4 7h9M17 7h3M4 17h3M11 17h9" /><circle cx="15" cy="7" r="2" /><circle cx="9" cy="17" r="2" /></>,
  more: <><circle cx="5.5" cy="12" r="1.2" /><circle cx="12" cy="12" r="1.2" /><circle cx="18.5" cy="12" r="1.2" /></>,
  unlink: <><path d="M9.5 14.5 8 16a3.5 3.5 0 0 1-5-5l1.5-1.5" /><path d="M14.5 9.5 16 8a3.5 3.5 0 0 1 5 5l-1.5 1.5" /><path d="M8 4v2.5M4 8h2.5M16 20v-2.5M20 16h-2.5" /></>,
  copy: <><rect x="8.5" y="8.5" width="11" height="11" rx="2" /><path d="M15.5 8.5V6.5a2 2 0 0 0-2-2h-7a2 2 0 0 0-2 2v7a2 2 0 0 0 2 2h2" /></>,
  help: <><circle cx="12" cy="12" r="8.5" /><path d="M9.6 9.5a2.5 2.5 0 0 1 4.9.6c0 1.7-2.5 2.2-2.5 3.6" /><path d="M12 16.8v.2" /></>,
  signout: <><path d="M14 4.5H7a2 2 0 0 0-2 2v11a2 2 0 0 0 2 2h7" /><path d="M10.5 12H20M16.5 8.5 20 12l-3.5 3.5" /></>,
  external: <><path d="M13.5 4.5h6v6" /><path d="M19.5 4.5 11 13" /><path d="M17.5 14v4a1.5 1.5 0 0 1-1.5 1.5H6A1.5 1.5 0 0 1 4.5 18V8A1.5 1.5 0 0 1 6 6.5h4" /></>,
} as const;

export type IconName = keyof typeof PATHS;

export function Icon({ name, className }: { name: IconName; className?: string }) {
  return (
    <svg
      className={`icon${className ? ` ${className}` : ""}`}
      viewBox="0 0 24 24"
      width="16"
      height="16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      {PATHS[name]}
    </svg>
  );
}
