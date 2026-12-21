#!/usr/bin/env python3
"""Build the Chrome Web Store upload: dist/techno-rag-importer-chrome-<version>.zip.

Ships only the runtime files and strips the Firefox-only manifest keys
(browser_specific_settings, background.scripts) that Chrome warns about.
Usage: python3 extension/tools/pack_chrome.py
"""
import json
import pathlib
import zipfile

ROOT = pathlib.Path(__file__).resolve().parent.parent
RUNTIME_FILES = [
    "background.js", "shared.js", "oauth.js", "popup.html", "popup.js",
    "options.html", "options.js", "tokens.css",
    "icons/icon16.png", "icons/icon48.png", "icons/icon128.png",
    # Bundled faces (SIL OFL 1.1, licences alongside), so the popup makes no
    # font request and matches the Word add-in's type.
    "fonts/dm-sans-latin-opsz-normal.woff2", "fonts/dm-sans-latin-ext-opsz-normal.woff2",
    "fonts/jetbrains-mono-latin-wght-normal.woff2", "fonts/jetbrains-mono-latin-ext-wght-normal.woff2",
    "fonts/source-serif-4-latin-opsz-normal.woff2", "fonts/source-serif-4-latin-ext-opsz-normal.woff2",
    "fonts/OFL-dm-sans.txt", "fonts/OFL-jetbrains-mono.txt", "fonts/OFL-source-serif-4.txt",
]

def main():
    manifest = json.loads((ROOT / "manifest.json").read_text())
    manifest.pop("browser_specific_settings", None)
    manifest["background"] = {"service_worker": manifest["background"]["service_worker"]}

    out_dir = ROOT / "dist"
    out_dir.mkdir(exist_ok=True)
    out = out_dir / f"techno-rag-importer-chrome-{manifest['version']}.zip"
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("manifest.json", json.dumps(manifest, indent=2) + "\n")
        for rel in RUNTIME_FILES:
            z.write(ROOT / rel, rel)
    print(out)


if __name__ == "__main__":
    main()
