#!/usr/bin/env bash
# Build the agent binaries that ship inside the app: sweet, and Pi as a
# single Bun-compiled binary. mygo copies resources/darwin-<arch> into the
# bundle's Contents/Resources and signs the programs in it, so the output
# lands under resources/darwin-<arch>/bin.
set -euo pipefail
cd "$(dirname "$0")/.."

arch=$(uname -m)
[ "$arch" = "aarch64" ] && arch=arm64
root=$(pwd)
out="$root/resources/darwin-$arch/bin"
mkdir -p "$out"

# --- Pi ---
pi_root="${PI_MANAGED_INSTALL_ROOT:-$HOME/.pi/agent/install}"
ver=$(cat "$pi_root/current-version" 2>/dev/null || true)
pkg="$pi_root/releases/$ver/node_modules/@earendil-works/pi-coding-agent"
if [ -z "$ver" ] || [ ! -d "$pkg/dist" ]; then
  echo "build-agents: Pi package not found under $pi_root (set PI_MANAGED_INSTALL_ROOT)" >&2
  exit 1
fi
if ! command -v bun >/dev/null; then
  echo "build-agents: bun is needed to compile Pi into a single binary" >&2
  exit 1
fi

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/package/src/extensions/codemode" "$stage/package/src/utils"
cp -R "$pkg/dist" "$stage/package/dist"
cp "$pkg/package.json" "$stage/package/package.json"
ln -s "$pi_root/releases/$ver/node_modules" "$stage/node_modules"
# The compiled binary cannot read package.json from disk, so VERSION would be
# 0.0.0; put the installed version in the config it is built from.
python3 - "$stage/package/dist/config.js" "$pkg/package.json" <<'PY'
import json, sys
cfg, pkg = sys.argv[1], sys.argv[2]
ver = json.load(open(pkg))["version"]
s = open(cfg).read()
old = 'export const VERSION = pkg.version || "0.0.0";'
if old not in s:
    raise SystemExit("build-agents: VERSION line moved in Pi's config.js")
open(cfg, "w").write(s.replace(old, f'export const VERSION = "{ver}";'))
PY
# Pi resolves these two worker entrypoints by their source paths inside the
# compiled binary.
printf 'import "@earendil-works/pi-codemode/worker";\n' > "$stage/package/src/extensions/codemode/worker.ts"
printf 'import "../../dist/utils/image-resize-worker.js";\n' > "$stage/package/src/utils/image-resize-worker.ts"
( cd "$stage/package" && bun build --compile \
    --outfile "$out/pi" \
    dist/bun/cli.js \
    src/utils/image-resize-worker.ts \
    src/extensions/codemode/worker.ts )
chmod +x "$out/pi"

# --- sweet ---
go build -o "$out/sweet" ./cmd/sweet
chmod +x "$out/sweet"

echo "build-agents: $(du -h "$out/pi" | cut -f1) pi, $(du -h "$out/sweet" | cut -f1) sweet -> $out"
