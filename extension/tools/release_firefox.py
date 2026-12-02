#!/usr/bin/env python3
"""Publish a Mozilla-signed build of the extension on amberglow.app (self-distribution).

Takes the signed .xpi that AMO returns for an "On your own" (unlisted) upload and:
  - copies it to frontend/src/hosted/public/downloads/firefox/amberglow-importer-<version>.xpi
    (the URL Firefox's updater downloads) and amberglow-importer.xpi (stable
    "latest" link for first installs);
  - adds the version to updates.json, the file the manifest's update_url points at.
Deploying the frontend then ships the update to every installed copy.

Usage: python3 extension/tools/release_firefox.py path/to/signed.xpi
"""
import hashlib
import json
import pathlib
import shutil
import sys
import zipfile

ROOT = pathlib.Path(__file__).resolve().parents[2]
SITE_DIR = ROOT / "frontend/src/hosted/public/downloads/firefox"
UPDATES = SITE_DIR / "updates.json"
BASE_URL = "https://amberglow.app/downloads/firefox"


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    xpi = pathlib.Path(sys.argv[1])
    with zipfile.ZipFile(xpi) as z:
        names = set(z.namelist())
        manifest = json.loads(z.read("manifest.json"))
    if not {"META-INF/mozilla.rsa", "META-INF/cose.sig"} & names:
        sys.exit(f"{xpi} is not signed by Mozilla: upload the zip to AMO (On your own) and pass the .xpi it returns.")

    gecko = manifest["browser_specific_settings"]["gecko"]
    version = manifest["version"]
    updates = json.loads(UPDATES.read_text())
    if gecko["id"] not in updates["addons"]:
        sys.exit(f"Add-on ID {gecko['id']} is not in {UPDATES}.")
    entries = updates["addons"][gecko["id"]]["updates"]
    if any(e["version"] == version for e in entries):
        sys.exit(f"Version {version} is already released; bump the version in extension/manifest.json.")

    name = f"amberglow-importer-{version}.xpi"
    shutil.copyfile(xpi, SITE_DIR / name)
    shutil.copyfile(xpi, SITE_DIR / "amberglow-importer.xpi")
    entries.append({
        "version": version,
        "update_link": f"{BASE_URL}/{name}",
        "update_hash": "sha256:" + hashlib.sha256(xpi.read_bytes()).hexdigest(),
        "browser_specific_settings": {"gecko": {"strict_min_version": gecko["strict_min_version"]}},
    })
    UPDATES.write_text(json.dumps(updates, indent=2) + "\n")
    print(f"Released {version}: {SITE_DIR / name}\nCommit frontend/src/hosted/public/downloads/firefox/ and deploy the frontend.")


if __name__ == "__main__":
    main()
