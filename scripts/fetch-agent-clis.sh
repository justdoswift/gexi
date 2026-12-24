#!/usr/bin/env bash
# Fetch the two Rust CLIs sweet-go drives: agent-browser and agent-desktop.
#
# Both are self-contained native binaries that need no Node at runtime, so they
# ship inside Gexi.app like sweet-go does. Versions are pinned and both the
# npm tarball and the extracted binary are checked against a sha256, so a build
# is reproducible.
#
# agent-desktop 1.4.x requires its macOS clipboard helper beside the binary,
# with that exact name and strict permissions; both are installed together.
set -euo pipefail
cd "$(dirname "$0")/.."
repo="$PWD"

AGENT_BROWSER_VERSION="0.45.1"
AGENT_DESKTOP_VERSION="1.4.1"
# The launcher package carries the skill guides (328K of Markdown) the CLI reads
# when a model asks for one; without them it has no documentation to show.
AGENT_BROWSER_LAUNCHER_SHA="a53242fcac9709ea795726da14d622a2dcdd11a7aa7c82749ce16511ce430526"

case "$(uname -s)-$(uname -m)" in
  Darwin-arm64)
    platform="darwin-arm64"
    ab_pkg="@agent-browser/cli-darwin-arm64"
    ab_tgz_sha="3b7c1c18aaef89fb0f4c0753a175357e7eec76a0b825db81ba573392095a931d"
    ab_bin_sha="2d066f18d715ef7e89eb5bd4026cd2a266e9532c9e1dcd07fe018bdf87183fc7"
    ad_suffix="darwin-arm64"
    ad_tgz_sha="27ea031124b5f7eacb687644f122ffc1545dd967837e783085539f37465449c9"
    ad_bin_sha="be27bc095b059e6214b17eb81f0caac1547ff6a523a805dd6c98117b273696ca"
    ad_helper_sha="e140f59473406a56dda02a81921171df4b8b7cd49bb1b983f38e95eeae32d30d"
    ;;
  Darwin-x86_64)
    platform="darwin-x64"
    ab_pkg="@agent-browser/cli-darwin-x64"
    ab_tgz_sha="31d7a4e26ff66ca5a88ae8ae524cc96d707f32cfc9cbf8a990523f5666cb2cae"
    ab_bin_sha=""
    ad_suffix="darwin-x64"
    ad_tgz_sha="27ea031124b5f7eacb687644f122ffc1545dd967837e783085539f37465449c9"
    ad_bin_sha=""
    ad_helper_sha=""
    ;;
  *) echo "fetch-agent-clis: unsupported platform $(uname -s)-$(uname -m)" >&2; exit 1 ;;
esac

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

bin="$repo/resources/$platform/bin"
stamp="$bin/.agent-clis-version"
want="browser-$AGENT_BROWSER_VERSION desktop-$AGENT_DESKTOP_VERSION"
if [ -x "$bin/agent-browser" ] && [ -x "$bin/agent-desktop" ] && \
   [ "$(cat "$stamp" 2>/dev/null || true)" = "$want" ]; then
  exit 0
fi

cache="$repo/.mygo/agent-clis-cache"
mkdir -p "$cache" "$bin"
work="$cache/work-$platform"
rm -rf "$work"
mkdir -p "$work"

fetch_tgz() {
  url="$1"; file="$2"; expect="$3"
  if [ ! -s "$file" ] || [ "$(sha256 "$file")" != "$expect" ]; then
    echo "fetch-agent-clis: downloading $(basename "$file")"
    curl -fsSL --retry 3 --retry-delay 2 -o "$file.part" "$url"
    got=$(sha256 "$file.part")
    if [ "$got" != "$expect" ]; then
      echo "fetch-agent-clis: checksum mismatch for $url" >&2
      echo "  want $expect" >&2
      echo "  got  $got" >&2
      rm -f "$file.part"
      exit 1
    fi
    mv "$file.part" "$file"
  fi
}

ab_tgz="$cache/agent-browser-$AGENT_BROWSER_VERSION-$platform.tgz"
fetch_tgz "https://registry.npmjs.org/$ab_pkg/-/cli-${platform}-$AGENT_BROWSER_VERSION.tgz" \
  "$ab_tgz" "$ab_tgz_sha"
mkdir -p "$work/browser"
tar -xzf "$ab_tgz" -C "$work/browser"

ad_tgz="$cache/agent-desktop-$AGENT_DESKTOP_VERSION.tgz"
fetch_tgz "https://registry.npmjs.org/agent-desktop/-/agent-desktop-$AGENT_DESKTOP_VERSION.tgz" \
  "$ad_tgz" "$ad_tgz_sha"
mkdir -p "$work/desktop"
tar -xzf "$ad_tgz" -C "$work/desktop"

ab_launcher_tgz="$cache/agent-browser-launcher-$AGENT_BROWSER_VERSION.tgz"
fetch_tgz "https://registry.npmjs.org/agent-browser/-/agent-browser-$AGENT_BROWSER_VERSION.tgz" \
  "$ab_launcher_tgz" "$AGENT_BROWSER_LAUNCHER_SHA"
mkdir -p "$work/launcher"
tar -xzf "$ab_launcher_tgz" -C "$work/launcher"

ab_src="$work/browser/package/bin/agent-browser"
ad_src="$work/desktop/package/bin/agent-desktop-$ad_suffix"
ad_helper_src="$work/desktop/package/bin/agent-desktop-macos-helper-$ad_suffix"

for f in "$ab_src" "$ad_src"; do
  if [ ! -f "$f" ]; then
    echo "fetch-agent-clis: $f missing from the package" >&2
    exit 1
  fi
done

if [ -n "$ab_bin_sha" ] && [ "$(sha256 "$ab_src")" != "$ab_bin_sha" ]; then
  echo "fetch-agent-clis: agent-browser binary does not match its pinned sha256" >&2
  exit 1
fi
if [ -n "$ad_bin_sha" ] && [ "$(sha256 "$ad_src")" != "$ad_bin_sha" ]; then
  echo "fetch-agent-clis: agent-desktop binary does not match its pinned sha256" >&2
  exit 1
fi

install -m 755 "$ab_src" "$bin/agent-browser.part"
mv "$bin/agent-browser.part" "$bin/agent-browser"
install -m 755 "$ad_src" "$bin/agent-desktop.part"
mv "$bin/agent-desktop.part" "$bin/agent-desktop"

# The clipboard helper is checked for a regular file, a single link, and no
# group or world write, so install it with those permissions.
if [ -f "$ad_helper_src" ]; then
  if [ -n "$ad_helper_sha" ] && [ "$(sha256 "$ad_helper_src")" != "$ad_helper_sha" ]; then
    echo "fetch-agent-clis: agent-desktop helper does not match its pinned sha256" >&2
    exit 1
  fi
  install -m 755 "$ad_helper_src" "$bin/agent-desktop-macos-helper.part"
  mv "$bin/agent-desktop-macos-helper.part" "$bin/agent-desktop-macos-helper"
fi

# The skill guides are plain Markdown, so mygo ships them as-is. sweet-go points
# AGENT_BROWSER_SKILLS_DIR here when it runs the CLI.
skills_src="$work/launcher/package/skill-data"
if [ ! -d "$skills_src" ]; then
  echo "fetch-agent-clis: skill-data missing from the launcher package" >&2
  exit 1
fi
skills_dest="$repo/resources/$platform/agent-browser-skills"
rm -rf "$skills_dest"
mkdir -p "$skills_dest"
cp -R "$skills_src"/. "$skills_dest"/

printf "%s\n" "$want" > "$stamp.part"
mv "$stamp.part" "$stamp"
rm -rf "$work"

# Prove both run without Node on PATH before the build picks them up.
for pair in "agent-browser:--version" "agent-desktop:--version"; do
  name="${pair%%:*}"; flag="${pair##*:}"
  if ! env -i PATH=/usr/bin:/bin HOME="$HOME" "$bin/$name" "$flag" >/dev/null 2>&1; then
    echo "fetch-agent-clis: $name does not run standalone" >&2
    rm -f "$bin/$name" "$bin/agent-desktop-macos-helper" "$stamp"
    exit 1
  fi
done

echo "fetch-agent-clis: agent-browser $AGENT_BROWSER_VERSION, agent-desktop $AGENT_DESKTOP_VERSION in $bin"
