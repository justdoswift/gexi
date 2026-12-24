#!/usr/bin/env bash
# Build libvtshim.dylib from Blood + the VT patch, and install it in mygo's
# native cache where internal/terminal/mygo-plugin.json finds it.
#
# Requirements: the Blood 0.0.21 toolchain (BLOOD, default: blood on PATH)
# and a Blood source checkout at commit 37e4954 (BLOOD_SRC). When BLOOD_SRC
# is unset, a checkout is cloned into ~/.cache/gexi/blood-src on first use.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here" && git rev-parse --show-toplevel)"
manifest="$root/internal/terminal/mygo-plugin.json"

read -r sha name < <(python3 - "$manifest" <<'PY'
import json, sys
m = json.load(open(sys.argv[1]))
f = m["libraries"][0]["files"]["darwin-arm64"]
print(f["sha256"], f["name"])
PY
)

blood="${BLOOD:-blood}"
src="${BLOOD_SRC:-}"
if [[ -z "$src" ]]; then
  src="${XDG_CACHE_HOME:-$HOME/.cache}/gexi/blood-src"
  if [[ ! -d "$src/.git" ]]; then
    mkdir -p "$(dirname "$src")"
    git clone https://github.com/anomalyco/blood "$src"
    git -C "$src" checkout 37e4954
  fi
fi

if git -C "$src" apply --reverse --check "$here/blood.patch" >/dev/null 2>&1; then
  :
else
  git -C "$src" apply "$here/blood.patch"
fi

rm -rf "$src/bench/vtshim"
mkdir -p "$src/bench"
cp -R "$here/vtshim" "$src/bench/vtshim"

db="${BLOOD_DB:-${XDG_CACHE_HOME:-$HOME/.cache}/gexi/blood-db}"
mkdir -p "$db"
out="$(mktemp -t libvtshim.XXXXXX.dylib)"
trap 'rm -f "$out"' EXIT
( cd "$src" && "$blood" --db "$db" build --cdylib --release vtshim -o "$out" )

case "$(uname -s)" in
  Darwin) cbase="$HOME/Library/Caches" ;;
  *) cbase="${XDG_CACHE_HOME:-$HOME/.cache}" ;;
esac
dest="$cbase/mygo/natives/$sha/$name"
mkdir -p "$(dirname "$dest")"
cp -f "$out" "$dest"
echo "installed $dest"
