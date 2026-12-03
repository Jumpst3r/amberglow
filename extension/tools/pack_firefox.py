#!/usr/bin/env python3
"""Build the Firefox zip to upload to AMO for signing (unlisted): dist/amberglow-importer-firefox-<version>.zip.

Ships the same runtime files as the Chrome build. Keeps browser_specific_settings
(add-on ID, data collection permissions) and drops background.service_worker,
which Firefox does not use (it runs background.scripts) and AMO's linter flags.
Chrome-only keys are dropped too.
Usage: python3 extension/tools/pack_firefox.py
"""
import json
import zipfile

from pack_chrome import ROOT, RUNTIME_FILES


def main():
    manifest = json.loads((ROOT / "manifest.json").read_text())
    manifest.pop("minimum_chrome_version", None)
    manifest["background"] = {"scripts": manifest["background"]["scripts"]}

    out_dir = ROOT / "dist"
    out_dir.mkdir(exist_ok=True)
    out = out_dir / f"amberglow-importer-firefox-{manifest['version']}.zip"
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("manifest.json", json.dumps(manifest, indent=2) + "\n")
        for rel in RUNTIME_FILES:
            z.write(ROOT / rel, rel)
    print(out)


if __name__ == "__main__":
    main()
