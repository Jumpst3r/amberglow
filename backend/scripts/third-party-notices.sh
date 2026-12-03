#!/usr/bin/env bash
# Regenerates backend/THIRD_PARTY_NOTICES.txt: the license and notice files of
# every module linked into the backend binaries, verbatim, plus the Go
# standard library's license. Run from backend/ after changing dependencies.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v go-licenses >/dev/null || go install github.com/google/go-licenses/v2@latest
export GOROOT="$(go env GOROOT)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
"$(go env GOPATH)/bin/go-licenses" save ./cmd/api ./cmd/worker ./cmd/dblpindex ./cmd/pdfchunk \
  --save_path="$tmp/licenses" --ignore github.com/Jumpst3r/amberglow 2>/dev/null
python3 - "$tmp/licenses" "$GOROOT" "$(go env GOVERSION)" <<'PY'
import os, subprocess, sys
src, goroot, gover = sys.argv[1:]
mods = {}
for line in subprocess.check_output(["go", "list", "-m", "-f", "{{.Path}} {{.Version}}", "all"], text=True).splitlines():
    path, *ver = line.split()
    mods[path] = ver[0] if ver else ""
entries = []
for root, _, files in os.walk(src):
    if not files:
        continue
    rel = os.path.relpath(root, src)
    mod = max((m for m in mods if rel == m or rel.startswith(m + "/")), key=len, default=rel)
    texts = [(f, open(os.path.join(root, f), encoding="utf-8", errors="replace").read().strip())
             for f in sorted(files, key=lambda f: (f.lower().startswith("notice"), f))]
    entries.append((rel, mod, mods.get(mod, ""), texts))
entries.sort()
head = """Third-party software in the Amberglow backend binaries

The backend (cmd/api, cmd/worker, cmd/dblpindex, cmd/pdfchunk) is built with
the Go toolchain and links the modules below. Each section gives the license
and notice files the module ships, verbatim. Generated with
github.com/google/go-licenses from the modules' own files; regenerate with
backend/scripts/third-party-notices.sh when dependencies change.
"""
sep = "\n" + "-" * 72 + "\n"
blocks = [f"The Go standard library ({gover})\n\nLICENSE:\n\n" + open(os.path.join(goroot, "LICENSE")).read().strip()]
for rel, mod, ver, texts in entries:
    block = (rel if rel == mod else f"{rel} (module {mod})") + (" " + ver if ver else "")
    for name, text in texts:
        block += f"\n\n{name}:\n\n{text}"
    blocks.append(block)
open("THIRD_PARTY_NOTICES.txt", "w").write(head + sep + sep.join(blocks) + "\n")
print(f"THIRD_PARTY_NOTICES.txt: {len(blocks)} sections")
PY
