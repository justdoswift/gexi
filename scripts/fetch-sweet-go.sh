#!/usr/bin/env bash
# Build the sweet-go binary that ships inside Gexi.app.
#
# sweet-go is the Go harness built from the sweet-go source beside this repo
# (or at GEXI_SWEET_GO_SRC); the binary is rebuilt when that source changes,
# so a Gexi build always carries a matching sweet-go.
set -euo pipefail
cd "$(dirname "$0")/.."
repo="$PWD"

case "$(uname -s)-$(uname -m)" in
  Darwin-arm64)  platform="darwin-arm64" ;;
  Darwin-x86_64) platform="darwin-x64" ;;
  Linux-x86_64)  platform="linux-amd64" ;;
  Linux-aarch64) platform="linux-arm64" ;;
  *) echo "fetch-sweet-go: unsupported platform $(uname -s)-$(uname -m)" >&2; exit 1 ;;
esac

# Where the sweet-go source lives: an explicit override wins, then a checkout
# beside Gexi, then the usual development location.
src=""
for candidate in \
  "${GEXI_SWEET_GO_SRC:-}" \
  "$repo/../sweet-go" \
  "$repo/../../sweet-go" \
  "$HOME/Documents/coolweb/sweet-go"; do
  if [ -n "$candidate" ] && [ -f "$candidate/go.mod" ]; then
    src="$candidate"
    break
  fi
done
if [ -z "$src" ]; then
  echo "fetch-sweet-go: no sweet-go source found (set GEXI_SWEET_GO_SRC)" >&2
  exit 1
fi

dest="$repo/resources/$platform/bin/sweet-go"
stamp="$repo/resources/$platform/bin/.sweet-go-version"

# The stamp is the source revision plus whether the tree is dirty, so an edit
# in the sweet-go repo rebuilds it and an unchanged tree is reused.
rev="$(git -C "$src" rev-parse --short HEAD 2>/dev/null || echo nosha)"
if ! git -C "$src" diff --quiet 2>/dev/null; then
  rev="$rev-dirty"
fi

if [ -x "$dest" ] && [ "$(cat "$stamp" 2>/dev/null || true)" = "$rev" ]; then
  exit 0
fi

echo "fetch-sweet-go: building sweet-go ($rev, $platform)"
mkdir -p "$(dirname "$dest")"
(
  cd "$src"
  GOOS="$(echo "$platform" | cut -d- -f1)" GOARCH="$("$repo/scripts/sweet-go-arch.sh" "$platform")" \
    go build -trimpath -ldflags="-s -w" -o "$dest.part" ./cmd/sweet-go
)
chmod +x "$dest.part"
mv "$dest.part" "$dest"
printf "%s\n" "$rev" > "$stamp.part"
mv "$stamp.part" "$stamp"
echo "fetch-sweet-go: sweet-go $rev ready in $dest"
