#!/usr/bin/env bash
# Build the justgo binary that ships inside Gexi.app.
#
# justgo is the Go rewrite of pi's core with Sweet's harness built in. Its
# source lives beside this repo (or at GEXI_JUSTGO_SRC); the binary is rebuilt
# when that source changes, so a Gexi build always carries matching justgo.
set -euo pipefail
cd "$(dirname "$0")/.."
repo="$PWD"

case "$(uname -s)-$(uname -m)" in
  Darwin-arm64)  platform="darwin-arm64" ;;
  Darwin-x86_64) platform="darwin-x64" ;;
  Linux-x86_64)  platform="linux-amd64" ;;
  Linux-aarch64) platform="linux-arm64" ;;
  *) echo "fetch-justgo: unsupported platform $(uname -s)-$(uname -m)" >&2; exit 1 ;;
esac

# Where the justgo source lives: an explicit override wins, then a checkout
# beside Gexi, then the usual development location.
src=""
for candidate in \
  "${GEXI_JUSTGO_SRC:-}" \
  "$repo/../justgo" \
  "$repo/../../justgo" \
  "$HOME/Documents/coolweb/justgo"; do
  if [ -n "$candidate" ] && [ -f "$candidate/go.mod" ]; then
    src="$candidate"
    break
  fi
done
if [ -z "$src" ]; then
  echo "fetch-justgo: no justgo source found (set GEXI_JUSTGO_SRC)" >&2
  exit 1
fi

dest="$repo/resources/$platform/bin/justgo"
stamp="$repo/resources/$platform/bin/.justgo-version"

# The stamp is the source revision plus whether the tree is dirty, so an edit
# in the justgo repo rebuilds it and an unchanged tree is reused.
rev="$(git -C "$src" rev-parse --short HEAD 2>/dev/null || echo nosha)"
if ! git -C "$src" diff --quiet 2>/dev/null; then
  rev="$rev-dirty"
fi

if [ -x "$dest" ] && [ "$(cat "$stamp" 2>/dev/null || true)" = "$rev" ]; then
  exit 0
fi

echo "fetch-justgo: building justgo ($rev, $platform)"
mkdir -p "$(dirname "$dest")"
(
  cd "$src"
  GOOS="$(echo "$platform" | cut -d- -f1)" GOARCH="$("$repo/scripts/justgo-arch.sh" "$platform")" \
    go build -trimpath -ldflags="-s -w" -o "$dest.part" ./cmd/justgo
)
chmod +x "$dest.part"
mv "$dest.part" "$dest"
printf "%s\n" "$rev" > "$stamp.part"
mv "$stamp.part" "$stamp"
echo "fetch-justgo: justgo $rev ready in $dest"
