#!/usr/bin/env bash
# Stage the trimmed Go toolchain codemode builds scripts with.
#
# Gexi launches agents with a short PATH (/usr/bin:/bin:/usr/sbin:/sbin), so a
# Go install on the user's machine is not reachable from the app. Shipping the
# toolchain under Resources/go makes codemode work with nothing installed.
#
# A full GOROOT is 243MB. Only the compiler, linker and assembler are needed to
# build a program from the standard library, so the rest is dropped: about
# 106MB on disk.
set -euo pipefail
cd "$(dirname "$0")/.."
repo="$PWD"

case "$(uname -s)-$(uname -m)" in
  Darwin-arm64)  platform="darwin-arm64"; goos="darwin"; goarch="arm64" ;;
  Darwin-x86_64) platform="darwin-x64";   goos="darwin"; goarch="amd64" ;;
  Linux-x86_64)  platform="linux-amd64";  goos="linux";  goarch="amd64" ;;
  Linux-aarch64) platform="linux-arm64";  goos="linux";  goarch="arm64" ;;
  *) echo "fetch-go-toolchain: unsupported platform $(uname -s)-$(uname -m)" >&2; exit 1 ;;
esac

# mygo leaves every .go file out of resources (cmd/mygo/resources.go), and a Go
# toolchain is mostly .go files, so the tree ships as one archive that sweet-go
# unpacks into its cache on first use.
dest="$repo/resources/$platform/go-toolchain.tar.gz"

goroot="${GO_TOOLCHAIN_SRC:-$(go env GOROOT 2>/dev/null || true)}"
if [ -z "$goroot" ] || [ ! -x "$goroot/bin/go" ]; then
  echo "fetch-go-toolchain: no Go toolchain to copy (build needs Go installed)" >&2
  exit 1
fi
version="$("$goroot/bin/go" env GOVERSION 2>/dev/null || echo unknown)"
stamp="$dest.version"
if [ -f "$dest" ] && [ "$(cat "$stamp" 2>/dev/null || true)" = "$version" ]; then
  exit 0
fi

echo "fetch-go-toolchain: staging $version ($platform)"
cache="$repo/.mygo/go-toolchain-cache"
stage="$cache/stage-$platform"
rm -rf "$stage"
mkdir -p "$stage/pkg/tool/${goos}_${goarch}"

cp -R "$goroot/bin" "$stage/bin"
cp -R "$goroot/src" "$stage/src"
cp -R "$goroot/pkg/include" "$stage/pkg/include" 2>/dev/null || true
for tool in compile link asm; do
  cp "$goroot/pkg/tool/${goos}_${goarch}/$tool" "$stage/pkg/tool/${goos}_${goarch}/" 2>/dev/null || true
done
cp "$goroot/go.env" "$stage/go.env" 2>/dev/null || true
cp "$goroot/VERSION" "$stage/VERSION" 2>/dev/null || true

# Only the compiler pipeline is needed: no cmd sources, no tests, no testdata,
# no gofmt, and no tools beyond compile, link and asm.
chmod -R u+w "$stage"
rm -rf "$stage/src/cmd" "$stage/bin/gofmt"
find "$stage/src" -name "*_test.go" -delete 2>/dev/null || true
find "$stage/src" -type d -name testdata -prune -exec rm -rf {} + 2>/dev/null || true
for tool in "$stage/pkg/tool/${goos}_${goarch}"/*; do
  case "$(basename "$tool")" in
    compile|link|asm) ;;
    *) rm -f "$tool" ;;
  esac
done

# Prove it builds before replacing a working toolchain.
probe="$(mktemp -d)"
printf 'module probe\n\ngo 1.21\n' > "$probe/go.mod"
printf 'package main\n\nimport "fmt"\n\nfunc main() { fmt.Print(1) }\n' > "$probe/main.go"
(
  cd "$probe"
  GOROOT="$stage" GOTOOLCHAIN=local GO111MODULE=on \
    GOPATH="$probe/gopath" GOCACHE="$probe/gocache" \
    "$stage/bin/go" build -o "$probe/prog" . >/dev/null 2>&1
)
if [ ! -x "$probe/prog" ]; then
  echo "fetch-go-toolchain: trimmed toolchain cannot build a program" >&2
  rm -rf "$probe" "$stage"
  exit 1
fi
rm -rf "$probe"

mkdir -p "$(dirname "$dest")"
echo "fetch-go-toolchain: packing $version ($platform)"
tar -czf "$dest.part" -C "$stage" .
mv "$dest.part" "$dest"
printf "%s\n" "$version" > "$stamp"
rm -rf "$cache" "$stage"
echo "fetch-go-toolchain: $dest ($(du -sh "$dest" | cut -f1) packed, $version unpacked to $(du -sh "$stage" 2>/dev/null | cut -f1))"
