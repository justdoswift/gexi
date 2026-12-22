#!/usr/bin/env bash
# Fetch the bundled Open Artifacts runtime before building:
#   - @openartifactsai/cli@<version> from npm
#   - the self-contained Node runtime from nodejs.org, gzipped so the app
#     bundle carries a small file and unpacks the signed binary on first use
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="0.34.0"
NODE_VERSION="24.15.0"
case "$(uname -s)-$(uname -m)" in
  Darwin-arm64) node_platform="darwin-arm64" ;;
  Darwin-x86_64) node_platform="darwin-x64" ;;
  *)
    echo "fetch-open-artifacts: unsupported platform $(uname -s)-$(uname -m)" >&2
    exit 1
    ;;
esac

dest="resources/open-artifacts"
cache=".mygo/open-artifacts-cache"

if [ -f "$dest/scripts/open-artifacts.mjs" ] &&
   [ -s "$dest/node.gz" ] &&
   [ "$(cat "$dest/.node-version" 2>/dev/null || true)" = "v$NODE_VERSION" ] &&
   grep -q '"version": "'"$VERSION"'"' "$dest/package.json" 2>/dev/null; then
  exit 0
fi

mkdir -p "$cache"
cli_tgz="$cache/cli-$VERSION.tgz"
node_tgz="$cache/node-v$NODE_VERSION-$node_platform.tar.gz"

fetch_archive() {
  local url="$1" out="$2" part="$2.part"
  if [ -s "$out" ]; then
    return 0
  fi
  curl -fsSL -C - --retry 3 --retry-delay 2 -o "$part" "$url" || {
    rm -f "$part"
    curl -fsSL --retry 3 --retry-delay 2 -o "$part" "$url"
  }
  mv "$part" "$out"
}

if [ ! -s "$cli_tgz" ]; then
  echo "fetch-open-artifacts: downloading @openartifactsai/cli@$VERSION"
  fetch_archive "https://registry.npmjs.org/@openartifactsai/cli/-/cli-$VERSION.tgz" "$cli_tgz"
fi
if [ ! -s "$node_tgz" ]; then
  echo "fetch-open-artifacts: downloading node v$NODE_VERSION ($node_platform)"
  fetch_archive "https://nodejs.org/dist/v$NODE_VERSION/node-v$NODE_VERSION-$node_platform.tar.gz" "$node_tgz"
fi

tmpdir=$(mktemp -d /tmp/open-artifacts-fetch.XXXXXX)
trap 'rm -rf "$tmpdir"' EXIT
mkdir -p "$tmpdir/cli" "$tmpdir/node"
tar -xzf "$cli_tgz" -C "$tmpdir/cli" --strip-components=1
tar -xzf "$node_tgz" -C "$tmpdir/node" "node-v$NODE_VERSION-$node_platform/bin/node"

rm -rf "$dest"
mkdir -p "$dest"
cp -R "$tmpdir/cli/." "$dest/"
gzip -9 -n -c "$tmpdir/node/node-v$NODE_VERSION-$node_platform/bin/node" > "$dest/node.gz"
printf 'v%s\n' "$NODE_VERSION" > "$dest/.node-version"
chmod +x "$dest/scripts/open-artifacts.mjs"
echo "fetch-open-artifacts: open-artifacts $VERSION and node v$NODE_VERSION ready in $dest"
