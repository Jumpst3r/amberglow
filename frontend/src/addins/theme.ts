/// <reference types="office-js" />

/** Whether a #rrggbb colour is dark enough to call for light text. */
export function isDark(hex: string | undefined): boolean | null {
  const m = /^#?([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex ?? "");
  if (!m) return null;
  const [r, g, b] = m.slice(1).map((x) => parseInt(x, 16) / 255);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b < 0.5;
}

/**
 * Follows Word's own theme rather than the system's: Word can be dark on a
 * light system and the other way round. Where Office reports no theme (some
 * Mac builds, Word on the web without one), the system's preference stands.
 */
export function followOfficeTheme(root: HTMLElement = document.documentElement): void {
  const apply = () => {
    let dark: boolean | null = null;
    try {
      dark = isDark(Office.context.officeTheme?.bodyBackgroundColor);
    } catch {
      dark = null;
    }
    if (dark === null) root.removeAttribute("data-theme");
    else root.setAttribute("data-theme", dark ? "dark" : "light");
  };
  apply();
  try {
    Office.context.document.addHandlerAsync(Office.EventType.OfficeThemeChanged, apply);
  } catch {
    // Not every host raises it; the theme is read again when the pane reopens.
  }
}
