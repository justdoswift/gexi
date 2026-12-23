#!/usr/bin/env bash
# Build the bundled fx binary from the pinned upstream source with experimental
# hooks enabled. Upstream's stable release binaries compile hooks out
# (include_experiments is true only for -Dupdate-channel=dev); Sweet harness
# hooks need the PreToolUse/PostToolUse/Stop events.
set -euo pipefail
cd "$(dirname "$0")/.."
repo="$PWD"

FX_VERSION="0.0.21"
FX_REV="1790ba8e60805e815050114481c3110f260ab7d0"
FX_STAMP="$FX_VERSION+gexi.hooks"
ZIG_VERSION="0.17.1"

case "$(uname -s)-$(uname -m)" in
  Darwin-arm64)
    platform="darwin-arm64"
    zig_triple="aarch64-macos"
    zig_sha="75f1bc7a1e9852f17ec9a0c1895f767c4ec56d46bc8a834920eece1d0359dd8d"
    ;;
  Darwin-x86_64)
    platform="darwin-x64"
    zig_triple="x86_64-macos"
    zig_sha="9af07b20319fbd0c92ee46ad23e81d6a782b1aaea2cfb8dcbff35f1d2c7ddbb7"
    ;;
  Linux-x86_64)
    platform="linux-amd64"
    zig_triple="x86_64-linux"
    zig_sha="3581863e3cbcfd0fce0efc682ce7e9e93da96668a977791d356a26d2a7e9b17a"
    ;;
  Linux-aarch64)
    platform="linux-arm64"
    zig_triple="aarch64-linux"
    zig_sha="a1546d5646eb184437918d6635ca6b762a0e889eac09cef720ee7a1ed3fe7795"
    ;;
  *)
    echo "fetch-fx: unsupported platform $(uname -s)-$(uname -m)" >&2
    exit 1
    ;;
esac

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

dest="$repo/resources/$platform/bin/fx"
stamp="$repo/resources/$platform/bin/.fx-version"
cache="$repo/.mygo/fx-cache"

if [ -x "$dest" ] && [ "$(cat "$stamp" 2>/dev/null || true)" = "$FX_STAMP" ]; then
  exit 0
fi

mkdir -p "$cache" "$(dirname "$dest")"
tmpdir=""
cleanup() {
  if [ -n "$tmpdir" ]; then rm -rf "$tmpdir"; fi
}
trap cleanup EXIT

# Use an explicit Zig when it matches upstream's required version, then Zig
# already on PATH, otherwise bootstrap Zig into the ignored cache directory.
zig="${GEXI_ZIG:-${ZIG:-}}"
if [ -n "$zig" ]; then
  if [ ! -x "$zig" ] || [ "$("$zig" version 2>/dev/null || true)" != "$ZIG_VERSION" ]; then
    echo "fetch-fx: GEXI_ZIG/ZIG must point to Zig $ZIG_VERSION" >&2
    exit 1
  fi
elif command -v zig >/dev/null 2>&1 && [ "$(zig version 2>/dev/null || true)" = "$ZIG_VERSION" ]; then
  zig="$(command -v zig)"
else
  zig_dir="$cache/zig/$ZIG_VERSION/$zig_triple"
  zig="$zig_dir/zig"
  if [ ! -x "$zig" ]; then
    zig_archive="$cache/zig/zig-$zig_triple-$ZIG_VERSION.tar.xz"
    if [ ! -s "$zig_archive" ]; then
      echo "fetch-fx: downloading Zig $ZIG_VERSION ($zig_triple)"
      curl -fsSL --retry 3 --retry-delay 2 -o "$zig_archive.part" \
        "https://ziglang.org/download/$ZIG_VERSION/zig-$zig_triple-$ZIG_VERSION.tar.xz"
      mv "$zig_archive.part" "$zig_archive"
    fi
    got=$(sha256 "$zig_archive")
    if [ "$got" != "$zig_sha" ]; then
      echo "fetch-fx: checksum mismatch for Zig $ZIG_VERSION (want $zig_sha, got $got)" >&2
      rm -f "$zig_archive"
      exit 1
    fi
    tmpdir=$(mktemp -d /tmp/fx-zig.XXXXXX)
    tar -xf "$zig_archive" -C "$tmpdir"
    top=$(find "$tmpdir" -mindepth 1 -maxdepth 1 -type d | head -1)
    if [ -z "$top" ]; then
      echo "fetch-fx: Zig archive has no top-level directory" >&2
      exit 1
    fi
    rm -rf "$zig_dir"
    mkdir -p "$(dirname "$zig_dir")"
    mv "$top" "$zig_dir"
    rm -rf "$tmpdir"
    tmpdir=""
    if [ ! -x "$zig" ]; then
      echo "fetch-fx: Zig archive did not contain $zig" >&2
      exit 1
    fi
  fi
fi

src="$cache/fx-$FX_VERSION-$FX_REV"
if [ ! -d "$src/.git" ] || [ "$(git -C "$src" rev-parse HEAD 2>/dev/null || true)" != "$FX_REV" ]; then
  rm -rf "$src"
  echo "fetch-fx: fetching fx v$FX_VERSION ($FX_REV)"
  git clone --quiet --depth 1 --branch "v$FX_VERSION" https://github.com/vercel-labs/fx.git "$src"
  got=$(git -C "$src" rev-parse HEAD)
  if [ "$got" != "$FX_REV" ]; then
    echo "fetch-fx: fx v$FX_VERSION resolved to $got, want $FX_REV" >&2
    rm -rf "$src"
    exit 1
  fi
fi

prefix="$cache/fx-out-$FX_STAMP-$platform"
if [ ! -x "$prefix/bin/fx" ] || [ "$(cat "$prefix/.stamp" 2>/dev/null || true)" != "$FX_STAMP" ]; then
  echo "fetch-fx: building fx v$FX_VERSION experimental hooks ($platform)"
  (
    cd "$src"
    "$zig" build -Doptimize=ReleaseSafe -Dupdate-channel=dev --prefix "$prefix"
  )
  printf '%s\n' "$FX_STAMP" > "$prefix/.stamp"
fi

bin="$prefix/bin/fx"
if [ ! -x "$bin" ]; then
  echo "fetch-fx: build did not produce $bin" >&2
  exit 1
fi

mkdir -p "$(dirname "$dest")"
cp "$bin" "$dest.part"
chmod +x "$dest.part"
mv "$dest.part" "$dest"
if [ -f "$src/LICENSE" ]; then
  cp "$src/LICENSE" "$(dirname "$dest")/fx-LICENSE"
fi
printf '%s\n' "$FX_STAMP" > "$stamp.part"
mv "$stamp.part" "$stamp"

# Guard against silently falling back to a non-experimental build and prove
# the hooks engine really runs a command hook on this binary.
if ! "$repo/scripts/test-fx-hooks.sh" "$dest"; then
  echo "fetch-fx: built fx has no working experimental hooks" >&2
  rm -f "$dest" "$stamp"
  exit 1
fi

echo "fetch-fx: fx v$FX_VERSION experimental hooks ready in $dest"
