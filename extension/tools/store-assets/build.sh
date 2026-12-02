#!/bin/sh
# Regenerates extension/store-assets/ (Chrome Web Store images) in Docker.
# Needs Docker and frontend/node_modules (for the DM Sans font file).
set -e
REPO=$(cd "$(dirname "$0")/../../.." && pwd)
OUT="$REPO/extension/store-assets"
mkdir -p "$OUT"
docker run --rm --ipc=host -v "$REPO":/repo:ro -v "$OUT":/out \
  mcr.microsoft.com/playwright:v1.56.0-noble sh -c '
    set -e; mkdir -p /tmp/w && cd /tmp/w
    npm i playwright@1.56.0 --no-save >/dev/null 2>&1
    node /repo/extension/tools/store-assets/shoot.mjs
    chown -R '"$(id -u):$(id -g)"' /out'
# The store rejects screenshots and promo tiles with an alpha channel.
python3 - "$OUT" <<'PY'
import pathlib, sys
from PIL import Image
for p in pathlib.Path(sys.argv[1]).glob("*.png"):
    if p.name.startswith(("screenshot-", "promo-")):
        Image.open(p).convert("RGB").save(p)
PY
# The icons (store-assets/icon128.png and icons/) come from brand/build.py.
ls -la "$OUT"
