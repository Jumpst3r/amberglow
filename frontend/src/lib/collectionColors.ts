interface ColorEntry {
  light: string;
  dark: string;
  lightMuted: string;
  darkMuted: string;
}

// Categorical colours for collections: muted, low-chroma hues that stay
// clear of the reserved signal colours (amber for interaction, teal for
// citations, red for danger, green for success) and of the saturated
// violet/pink band. Each is used as text on its own 10-14% tint, so each
// clears WCAG AA (4.5:1) there in both themes; keep that when adding one.
// Order interleaves warm and cool so neighbouring collections differ.
const COLLECTION_COLORS: ColorEntry[] = [
  { light: "#3b5b8c", dark: "#9db5d9", lightMuted: "rgba(59,91,140,0.1)", darkMuted: "rgba(157,181,217,0.14)" },  // steel
  { light: "#9a4a23", dark: "#e0a07c", lightMuted: "rgba(154,74,35,0.1)", darkMuted: "rgba(224,160,124,0.14)" },  // clay
  { light: "#5c6421", dark: "#bfc78a", lightMuted: "rgba(92,100,33,0.1)", darkMuted: "rgba(191,199,138,0.14)" },  // olive
  { light: "#7a3e6f", dark: "#d6a3cc", lightMuted: "rgba(122,62,111,0.1)", darkMuted: "rgba(214,163,204,0.14)" },  // plum
  { light: "#2f6271", dark: "#8fc0cc", lightMuted: "rgba(47,98,113,0.1)", darkMuted: "rgba(143,192,204,0.14)" },  // petrol
  { light: "#6f5130", dark: "#cdb18f", lightMuted: "rgba(111,81,48,0.1)", darkMuted: "rgba(205,177,143,0.14)" },  // brown
  { light: "#4b5563", dark: "#a8b0bd", lightMuted: "rgba(75,85,99,0.1)", darkMuted: "rgba(168,176,189,0.14)" },  // slate
  { light: "#6b5876", dark: "#bfaecb", lightMuted: "rgba(107,88,118,0.1)", darkMuted: "rgba(191,174,203,0.14)" },  // mauve
];

function isDark(): boolean {
  return document.documentElement.classList.contains("theme-dark");
}

export function getCollectionColor(
  collectionName: string,
  allCollections: string[]
): { solid: string; muted: string } {
  if (!collectionName || collectionName === "__uncategorized") {
    const style = getComputedStyle(document.documentElement);
    return {
      solid: style.getPropertyValue("--text-tertiary").trim() || "#6b7280",
      muted: style.getPropertyValue("--border").trim() || "#374151",
    };
  }

  const sorted = [...allCollections].filter((c) => c && c !== "__uncategorized").sort();
  const idx = sorted.indexOf(collectionName);
  const entry = COLLECTION_COLORS[(idx >= 0 ? idx : 0) % COLLECTION_COLORS.length];
  const dark = isDark();
  return {
    solid: dark ? entry.dark : entry.light,
    muted: dark ? entry.darkMuted : entry.lightMuted,
  };
}

/** Stable per-collection color derived from a hash of the name, for contexts
 *  (e.g. the public share landing page) where the full collection list isn't
 *  available to index by. Theme-aware, drawn from the same palette. */
export function getCollectionColorByHash(
  collectionName: string
): { solid: string; muted: string } {
  let h = 0;
  for (let i = 0; i < collectionName.length; i++) {
    h = (h * 31 + collectionName.charCodeAt(i)) >>> 0;
  }
  const entry = COLLECTION_COLORS[h % COLLECTION_COLORS.length];
  const dark = isDark();
  return {
    solid: dark ? entry.dark : entry.light,
    muted: dark ? entry.darkMuted : entry.lightMuted,
  };
}

/** Get the solid color for a collection — useful for canvas rendering. */
export function getCollectionSolid(
  collectionName: string,
  allCollections: string[]
): string {
  return getCollectionColor(collectionName, allCollections).solid;
}
