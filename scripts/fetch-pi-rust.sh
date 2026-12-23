#!/usr/bin/env bash
# Fetch the bundled pi-rust binary before building. Gexi ships pi-rust inside
# its app bundle so installing and updating Gexi is the only download needed.
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="0.13.6"
case "$(uname -s)-$(uname -m)" in
  Darwin-arm64)
    platform="darwin-arm64"
    asset="pi-v$VERSION-aarch64-apple-darwin.tar.gz"
    sha="a005f35daf0b0fe1de574f55baf88dc92dcc76eb403dcbf434090ca398d74778"
    ;;
  Darwin-x86_64)
    platform="darwin-x64"
    asset="pi-v$VERSION-x86_64-apple-darwin.tar.gz"
    sha="10bd244870249ddc1cb4aaa98f2f46eb236320670ae95e6b22352cc62bcdc522"
    ;;
  *)
    echo "fetch-pi-rust: unsupported platform $(uname -s)-$(uname -m)" >&2
    exit 1
    ;;
esac

dest="resources/$platform/bin/pi-rust"
stamp="resources/$platform/bin/.pi-rust-version"
cache=".mygo/pi-rust-cache"

if [ -x "$dest" ] && [ "$(cat "$stamp" 2>/dev/null || true)" = "$VERSION" ]; then
  exit 0
fi

mkdir -p "$cache"
archive="$cache/$asset"
if [ ! -s "$archive" ]; then
  echo "fetch-pi-rust: downloading pi-rust v$VERSION ($platform)"
  curl -fsSL --retry 3 --retry-delay 2 -o "$archive.part" "https://github.com/yannelli/pi-rust/releases/download/v$VERSION/$asset"
  mv "$archive.part" "$archive"
fi
got=$(shasum -a 256 "$archive" | cut -d" " -f1)
if [ "$got" != "$sha" ]; then
  echo "fetch-pi-rust: checksum mismatch for $asset (want $sha, got $got)" >&2
  rm -f "$archive"
  exit 1
fi

tmpdir=$(mktemp -d /tmp/pi-rust-fetch.XXXXXX)
trap "rm -rf $tmpdir" EXIT
tar -xzf "$archive" -C "$tmpdir"
bin=$(find "$tmpdir" -maxdepth 3 -type f -name pi | head -1)
if [ -z "$bin" ]; then
  echo "fetch-pi-rust: archive has no pi binary" >&2
  exit 1
fi
mkdir -p "$(dirname "$dest")"
cp "$bin" "$dest"
chmod +x "$dest"
printf "%s\n" "$VERSION" > "$stamp"
echo "fetch-pi-rust: pi-rust v$VERSION ready in $dest"
