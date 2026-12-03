# Amberglow brand

The mark is a **bookmark with the glow set into it**: a reference you kept, with the amber glow in a round window cut through the ribbon. One idea, two colours, and it holds at 16 px.

Everything here, plus every icon in the app, the PWA, the extension, the Word add-in and the email header, comes from [`build.py`](build.py). Change the geometry or colours there, then run it:

```sh
pip install cairosvg pillow fonttools brotli
(cd frontend && npm ci)          # for the DM Sans file the lockups are outlined from
python3 brand/build.py
```

`frontend/src/components/BrandMark.tsx` and the inline copies in `backend/email/unsubscribe.go` and `extension/popup.html` hold the same paths. Update them by hand if the geometry changes.

## Files (`svg/`)

| File | Use |
|---|---|
| `amberglow-mark.svg` | The mark on light grounds: stone ribbon, amber glow |
| `amberglow-mark-reversed.svg` | On dark grounds: paper ribbon, amber glow |
| `amberglow-mark-black.svg` / `-white.svg` | One-colour (print, stamps, embroidery); the glow takes the ribbon's colour |
| `amberglow-mark-small.svg` | Small-size cut for 16–32 px: wider ribbon, bigger window, shallower notch |
| `amberglow-icon.svg` / `amberglow-icon-small.svg` | App icon: the paper ribbon on the stone tile |
| `amberglow-lockup.svg` / `-reversed.svg` | Horizontal lockup, spaced like the app's top bar |
| `amberglow-lockup-stacked.svg` / `-reversed.svg` | Stacked lockup |

`build.py` also writes the hosted site's 1200×630 link-preview card (`og:image`) to `CARD_OUT`, composed from a headline and the screenshot named by `CARD_SHOT`, so rebuild it when either one changes. Without that screenshot (as in the open-source repository) it skips the card.

## Colours

| | HEX | RGB | Role |
|---|---|---|---|
| Stone 900 | `#1c1917` | 28 25 23 | Ribbon on light, the tile |
| Stone 50 | `#fafaf9` | 250 250 249 | Ribbon on dark and on the tile |
| Amber 500 | `#f59e0b` | 245 158 11 | The glow, and only the glow |

The ring around the glow is a real hole, not a white fill. It always shows the background, which is what keeps the amber legible on both themes.

## Rules

- **Clear space:** keep at least the window's diameter (a third of the ribbon's width) free on every side.
- **Minimum size:** the full mark down to 24 px tall. Below that, use the small cut, which goes down to 16 px.
- **Wordmark:** "amberglow", all lowercase, DM Sans 650, tracking −0.035 em. In the app it's live text. Use the outlined lockups anywhere fonts can't be relied on.
- **The bookmark shape is the brand's.** The app's interface doesn't use a bookmark icon for anything ("Read later" is a clock, `IconReadLater`), so the shape always means Amberglow.
- **Don't:** recolour the glow, fill the ring, add a stroke or shadow, rotate the ribbon, put the mark on busy photos without the tile, or stretch it.

## In the app

- **Where the brand appears:** the mark at the top of the sidebar rail (the link home), the wordmark beside it when the panel is open, the boot screen's rail, and the small cut on the library's "end of library" line. Nowhere else in the app's chrome: the product carries the brand through its amber, not through repeated logos.
- **One amber, solid or not at all.** `--accent` in `frontend/src/index.css` is `--brand-amber` (`#f59e0b`), the glow's colour, in both themes; the Word add-in, the extension and the email button use the same value. In the library it appears only as a solid: the mark's glow, the one primary button (Add, a ready-to-send Ask) and small "needs you" dots. In an answer it marks the source: the rule on the "In short" summary, the citation whose passage is open (matching the amber highlight in the PDF), and the breathing dot on the step being worked on while an answer is written. There are no pale amber washes: selections, the active rail icon, tags and disabled buttons are neutral ink (`--accent-muted` is an ink tint). Discovery is teal and Watching is violet; they re-scope `--accent` and its tints to their own hue.
- **Amber is a fill, not an ink, on light.** On the cream canvas `#f59e0b` is 2.1:1, so text uses `--accent-text` (`#9a4a07`) and keyboard focus uses `--focus` (`#b45309`). On dark both are the brand amber itself.

## Icon versions

PWA icon file names carry `ICON_VERSION` (`icon-192.v2.png` …). Chrome only offers an installed app a new icon when an icon URL in the manifest changes, so when the icons change, bump the version in `build.py`, `frontend/public/manifest.json` and `frontend/index.html` together. The manifest `id` must not change. iOS never refreshes a home-screen icon after the app has been added.
