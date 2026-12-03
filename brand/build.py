#!/usr/bin/env python3
"""Builds every Amberglow brand asset from the geometry in this file.

    pip install cairosvg pillow fonttools brotli
    python3 brand/build.py [--font path/to/dm-sans-latin-wght-normal.woff2]

The mark is a bookmark (a reference you kept) with the amber glow set into it:
a stone ribbon, a round window cut through it, and the amber disc inside the
window. The window is a real hole, so the gap round the glow shows whatever the
mark sits on.

Writes the SVG masters to brand/svg/ and the icons the app, the PWA, the
browser extension, the Word add-in and the email use to their places in the
repo. The PWA icons carry a version in their file names (ICON_VERSION): Chrome
only offers an installed app a new icon when an icon URL in the manifest
changes, never when the picture at an old URL does. Bump ICON_VERSION and the
names in frontend/public/manifest.json and frontend/index.html together.
"""
import argparse
import io
import os
import pathlib

import cairosvg
from PIL import Image

ROOT = pathlib.Path(__file__).resolve().parent.parent
BRAND = ROOT / "brand"
ICON_VERSION = "v2"

INK = "#1c1917"       # stone 900: the ribbon on light grounds, and the tile
PAPER = "#fafaf9"     # stone 50: the ribbon on the tile and on dark grounds
AMBER = "#f59e0b"     # amber 500: the glow


# ---------------------------------------------------------------- geometry
def circle(cx, cy, r):
    return f"M{cx - r:g} {cy:g}A{r:g} {r:g} 0 1 0 {cx + r:g} {cy:g}A{r:g} {r:g} 0 1 0 {cx - r:g} {cy:g}Z"


# Main drawing, 256 grid. Ribbon 128 x 188 (top corners r24, softened tips),
# window r42 at (128,104), glow r26: a 16-unit clear ring.
RIBBON = ("M88 32H168A24 24 0 0 1 192 56V214A8 8 0 0 1 179.3 220.5L132.7 186.4A8 8 0 0 0 123.3 186.4"
          "L76.7 220.5A8 8 0 0 1 64 214V56A24 24 0 0 1 88 32Z")
WINDOW = circle(128, 104, 42)
GLOW = circle(128, 104, 26)

# Small cut, 16 grid, for 16-32 px: wider ribbon, shallower notch, a ring a
# whole pixel wide at 16 px and walls at least 1.5 px.
S_RIBBON = ("M5 1.5H11A2 2 0 0 1 13 3.5V14.4A.6.6 0 0 1 12.05 14.9L8.35 12.2A.6.6 0 0 0 7.65 12.2"
            "L3.95 14.9A.6.6 0 0 1 3 14.4V3.5A2 2 0 0 1 5 1.5Z")
S_WINDOW = circle(8, 6.6, 3.4)
S_GLOW = circle(8, 6.6, 2.3)

# The square crop the app draws the mark in (BrandMark.tsx viewBox): the
# ribbon fills ~90 % of the box height, as the old page-and-glow glyph did.
APP_VIEWBOX = (24, 24, 208, 208)


def mark_paths(ribbon=INK, glow=AMBER, small=False):
    r, w, g = (S_RIBBON, S_WINDOW, S_GLOW) if small else (RIBBON, WINDOW, GLOW)
    return (f'<path fill="{ribbon}" fill-rule="evenodd" d="{r}{w}"/>'
            f'<path fill="{glow}" d="{g}"/>')


def svg(body, w, h, title="Amberglow"):
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w:g} {h:g}" width="{w:g}" height="{h:g}">'
            f"<title>{title}</title>{body}</svg>\n")


def tile(size, mark_scale, full_bleed=False, radius=0.22, small=False):
    """Stone tile with the paper ribbon on it. mark_scale = ribbon height / tile."""
    grid, rib_h, rib_cy = (16, 13.4, 8.2) if small else (256, 188.5, 126.2)
    s = size * mark_scale / rib_h
    tx, ty = size / 2 - s * grid / 2, size / 2 - s * rib_cy
    bg = (f'<rect width="{size}" height="{size}" fill="{INK}"/>' if full_bleed else
          f'<rect width="{size}" height="{size}" rx="{size * radius:g}" fill="{INK}"/>')
    return svg(bg + f'<g transform="translate({tx:.3f} {ty:.3f}) scale({s:.5f})">'
               + mark_paths(PAPER, AMBER, small) + "</g>", size, size, "Amberglow")


# ---------------------------------------------------------------- wordmark
def outline(font_path, text, font_size, wght=650, tracking=-0.035):
    """Text set in DM Sans and outlined to one SVG path: (d, advance width, x-height)."""
    from fontTools.pens.svgPathPen import SVGPathPen
    from fontTools.pens.transformPen import TransformPen
    from fontTools.ttLib import TTFont
    from fontTools.varLib import instancer

    f = TTFont(font_path)
    if "fvar" in f:
        f = instancer.instantiateVariableFont(f, {"wght": wght})
    gs, cmap, upm = f.getGlyphSet(), f.getBestCmap(), f["head"].unitsPerEm
    s = font_size / upm
    pen, x = SVGPathPen(gs), 0.0
    for i, ch in enumerate(text):
        g = cmap[ord(ch)]
        gs[g].draw(TransformPen(pen, (s, 0, 0, -s, x, 0)))
        x += f["hmtx"][g][0] * s + (tracking * font_size if i < len(text) - 1 else 0)
    return pen.getCommands(), x, f["OS/2"].sxHeight * s


def wordmark(font_path, font_size):
    """'amberglow' in DM Sans 650 at -0.035em, as the app's .lp-brand sets it, outlined."""
    return outline(font_path, "amberglow", font_size)


def lockups(font_path):
    # The app's top bar: a 28 px glyph, a 17 px word, an 8 px gap. Here the
    # symbol box is 256, so the word is 256 * 17/28 and the gap 256 * 8/28.
    fs = 256 * 17 / 28
    d, ww, xh = wordmark(font_path, fs)
    gap = 256 * 8 / 28
    base = 128 + xh / 2
    out = {}
    for name, ink, paper in (("", INK, INK), ("-reversed", PAPER, PAPER)):
        # The app draws the glyph from APP_VIEWBOX (BrandMark.tsx) into a
        # square box the height of the symbol; the word follows after the gap.
        # The file is cropped to the ink: ribbon left edge to word end.
        vx, vy, vs, _ = APP_VIEWBOX
        k = 256 / vs
        left, top, bottom = (64 - vx) * k, (32 - vy) * k, (220.5 - vy) * k
        x_word = 256 + gap
        w = x_word + ww - left
        out[f"amberglow-lockup{name}.svg"] = svg(
            f'<g transform="translate({-left:.2f} {-top:.2f})">'
            f'<g transform="scale({k:.5f}) translate({-vx} {-vy})">{mark_paths(ink)}</g>'
            f'<path fill="{paper}" transform="translate({x_word:.2f} {base:.2f})" d="{d}"/></g>',
            round(w, 1), round(bottom - top, 1), "Amberglow")
        # Stacked: the symbol at 1.6x, the word centred under it. The ribbon's
        # drawn box is y 32-220.5 of 256, so the canvas starts at its top.
        k = 1.6
        sym_top, sym_bot = 32 * k, 220.5 * k
        word_top = sym_bot - sym_top + fs * 0.45            # a window's height of air
        W = max(ww, 256 * k)
        H = word_top + xh + fs * 0.32                         # room for the g's descender
        out[f"amberglow-lockup-stacked{name}.svg"] = svg(
            f'<g transform="translate({(W - 256 * k) / 2:.2f} {-sym_top:.2f}) scale({k})">{mark_paths(ink)}</g>'
            f'<path fill="{paper}" transform="translate({(W - ww) / 2:.2f} {word_top + xh:.2f})" d="{d}"/>',
            round(W, 1), round(H, 1), "Amberglow")
    return out



# ---------------------------------------------------------------- social card
CARD_SHOT = "frontend/src/hosted/public/screenshots/home/compare-dark.webp"
CARD_OUT = "frontend/src/hosted/public/og/amberglow-card.png"
CARD_HEADLINE = ["Answers from", "your papers, cited", "to the passage."]   # the About page's h1
CARD_CREDIT = "Paper shown: Jin et al., Memory Based Video Scene Parsing, arXiv:2109.00373, CC BY 4.0"


def social_card(font_path, out):
    """The 1200x630 link preview (og:image): the reversed lockup, the About
    page's headline, and the cited answer beside the PDF open at its passage."""
    W, H, bg, muted = 1200, 630, "#1a1715", "#a89f96"
    parts = []
    # Lockup, 40 px tall at the top left.
    lock = lockups(font_path)["amberglow-lockup-reversed.svg"]
    lw, lh = (float(v) for v in lock.split('viewBox="0 0 ')[1].split('"')[0].split())
    k = 40 / lh
    inner = lock.split("</title>", 1)[1].rsplit("</svg>", 1)[0]
    parts.append(f'<g transform="translate(64 60) scale({k:.5f})">{inner}</g>')
    # Headline, DM Sans 600 at -0.018em like the page's h1.
    fs, lead, y = 54, 62, 236
    for line in CARD_HEADLINE:
        d, _, _ = outline(font_path, line, fs, wght=600, tracking=-0.018)
        parts.append(f'<path fill="{PAPER}" transform="translate(64 {y})" d="{d}"/>')
        y += lead
    d, _, _ = outline(font_path, CARD_CREDIT, 12, wght=400, tracking=0)
    parts.append(f'<path fill="{muted}" transform="translate(64 590)" d="{d}"/>')
    text = cairosvg.svg2png(bytestring=svg(f'<rect width="{W}" height="{H}" fill="{bg}"/>' + "".join(parts), W, H).encode())
    card = Image.open(io.BytesIO(text)).convert("RGBA")

    # The answer column and the PDF, from the About page's dark screenshot,
    # bleeding off the right edge with a rounded corner and a hairline frame.
    shot = Image.open(ROOT / CARD_SHOT).convert("RGBA").crop((560, 142, 2240, 1262))
    sw = 640
    shot = shot.resize((sw, round(shot.height * sw / shot.width)), Image.LANCZOS)
    frame = Image.new("RGBA", (shot.width + 2, shot.height + 2), "#383230")
    mask = Image.new("L", frame.size, 0)
    from PIL import ImageDraw
    ImageDraw.Draw(mask).rounded_rectangle((0, 0, frame.width - 1, frame.height - 1), 14, fill=255)
    frame.alpha_composite(shot, (1, 1))
    frame.putalpha(mask)
    card.alpha_composite(frame, (600, 150))
    out.parent.mkdir(parents=True, exist_ok=True)
    card.convert("RGB").save(out, optimize=True)


# ---------------------------------------------------------------- output
def png(svg_text, size, path, rgb=False):
    data = cairosvg.svg2png(bytestring=svg_text.encode(), output_width=size, output_height=size)
    im = Image.open(io.BytesIO(data)).convert("RGBA")
    if rgb:
        im = im.convert("RGB")
    path.parent.mkdir(parents=True, exist_ok=True)
    im.save(path, optimize=True)


def padded(svg_text, size, pad, path):
    """A square icon drawn inside a transparent margin (the Chrome Web Store's 128 px icon)."""
    inner = cairosvg.svg2png(bytestring=svg_text.encode(), output_width=size - 2 * pad, output_height=size - 2 * pad)
    im = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    im.alpha_composite(Image.open(io.BytesIO(inner)).convert("RGBA"), (pad, pad))
    im.save(path, optimize=True)


def write(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--font", default=str(ROOT / "frontend/node_modules/@fontsource-variable/dm-sans/files/"
                                               "dm-sans-latin-wght-normal.woff2"))
    a = ap.parse_args()

    # SVG masters
    m = BRAND / "svg"
    write(m / "amberglow-mark.svg", svg(mark_paths(INK), 256, 256))
    write(m / "amberglow-mark-reversed.svg", svg(mark_paths(PAPER), 256, 256))
    write(m / "amberglow-mark-black.svg", svg(mark_paths("#000", "#000"), 256, 256))
    write(m / "amberglow-mark-white.svg", svg(mark_paths("#fff", "#fff"), 256, 256))
    write(m / "amberglow-mark-small.svg", svg(mark_paths(INK, AMBER, True), 16, 16))
    write(m / "amberglow-icon.svg", tile(256, 0.62))
    write(m / "amberglow-icon-small.svg", tile(32, 0.84, radius=0.22, small=True))
    if os.path.exists(a.font):
        for name, text in lockups(a.font).items():
            write(m / name, text)
        # The card is the hosted site's: it needs that site's screenshot.
        if (ROOT / CARD_SHOT).exists():
            social_card(a.font, ROOT / CARD_OUT)
        else:
            print(f"! no {CARD_SHOT}: the social card not rebuilt")
    else:
        print(f"! no DM Sans at {a.font}: lockups and the social card not rebuilt (npm ci in frontend/ first)")

    big = tile(512, 0.62)                       # tile icons from 48 px up
    small = tile(32, 0.84, small=True)          # tile icons at 16-32 px
    pub = ROOT / "frontend/public"

    # Browser tab
    write(pub / "favicon.svg", small)

    # PWA (versioned names, see the docstring) and iOS home screen
    v = ICON_VERSION
    write(pub / f"icons/icon.{v}.svg", tile(512, 0.62))
    png(big, 192, pub / f"icons/icon-192.{v}.png")
    png(big, 512, pub / f"icons/icon-512.{v}.png")
    # Maskable: full bleed; the ribbon stays inside the 80 % safe circle.
    png(tile(512, 0.5, full_bleed=True), 512, pub / f"icons/icon-maskable-512.{v}.png", rgb=True)
    # iOS rounds the corners itself and shows black through transparency.
    png(tile(180, 0.6, full_bleed=True), 180, pub / f"icons/apple-touch-icon.{v}.png", rgb=True)

    # Email header mark (shown at 24 px; old emails keep pointing at this URL)
    png(big, 48, pub / "icons/email-mark.png")

    # Word add-in (manifest.xml points at these URLs; same names)
    for s in (16, 32):
        png(small, s, pub / f"addins/icon-{s}.png")
    for s in (64, 80, 128, 300):
        png(big, s, pub / f"addins/icon-{s}.png")

    # Browser extension
    ext = ROOT / "extension"
    write(ext / "icons/icon.svg", tile(128, 0.62))
    png(small, 16, ext / "icons/icon16.png")
    png(big, 48, ext / "icons/icon48.png")
    png(big, 128, ext / "icons/icon128.png")
    padded(big, 128, 16, ext / "store-assets/icon128.png")
    print("brand assets written")


if __name__ == "__main__":
    main()
