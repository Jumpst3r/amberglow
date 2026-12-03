// Keep the extension chips visually identical to the web app's collection
// chips. Run with: node extension/collection-colors.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const frontend = readFileSync(new URL("../frontend/src/lib/collectionColors.ts", import.meta.url), "utf8");
const popup = readFileSync(new URL("./popup.js", import.meta.url), "utf8");
const fields = ["light", "dark", "lightMuted", "darkMuted"];
const pattern = new RegExp(`(?:${fields.join("|")})\\s*:\\s*(["'][^"']+["'])`, "g");
const palette = (source) => [...source.matchAll(pattern)].map((match) => match[1]);

assert.deepEqual(palette(popup), palette(frontend), "extension collection palette has drifted from frontend/src/lib/collectionColors.ts");
console.log("Collection palettes are in sync.");
