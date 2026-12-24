#!/usr/bin/env bash
# Deploy Gexi locally, fast: bump the version, build without notarizing or a
# dmg, sign and install over /Applications/Gexi.app, and publish the update
# archive + manifest to a local feed on disk. Nothing is pushed and nothing is
# uploaded to GitHub.
#
# A running local build picks the new bundle up from that feed within half a
# minute, but never restarts itself: the new version takes effect the next
# time the app is launched, so a deploy cannot interrupt work in progress.
#
# Version: the next patch after mygo.json's, the same plain version a release
# uses (0.0.264 -> 0.0.265). The bump is committed locally as Release 0.0.265
# so the number advances naturally on every deploy and a later deploy-prod
# continues from it instead of colliding with a local build.
set -euo pipefail
cd "$(dirname "$0")/.."

feed="${GEXI_LOCAL_FEED:-$PWD/build/local-feed}"
out="${GEXI_LOCAL_OUT:-$PWD/build/local}"
app_target="${GEXI_LOCAL_APP:-/Applications/Gexi.app}"
key="$HOME/Library/Application Support/mygo/update-keys/mygo-update.key"

if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "deploy-local: working tree has uncommitted changes; commit them first:" >&2
  git status --short >&2
  exit 1
fi

base=$(awk -F'"' '/^[[:space:]]*"version"/ { print $4; exit }' mygo.json)
if [ -z "$base" ]; then
  echo "deploy-local: mygo.json has no version" >&2
  exit 1
fi
IFS=. read -r major minor patch <<< "$base"
version="$major.$minor.$((patch + 1))"

# The bump goes in before the build so the bundle, the archive name and the
# manifest all carry the same version. The commit happens after the build
# succeeds, so a failed build leaves no Release commit behind.
python3 - "$version" <<'PY'
import json, re, sys
version = sys.argv[1]
c = json.load(open("mygo.json"))
c["version"] = version
json.dump(c, open("mygo.json", "w"), ensure_ascii=False, indent=2)
src = open("main.go").read()
src = re.sub(r'var Version = "[^"]*"', 'var Version = "%s"' % version, src, count=1)
open("main.go", "w").write(src)
PY

mkdir -p "$feed" "$out"

# mygo build looks for the version's section in updates.changelog
# (RELEASE_NOTES.md); generate it for this version, cumulative like
# scripts/release-notes.sh so skipped versions still show up.
{
  printf '## %s\n\n' "$version"
  awk '/^## / { print "### " substr($0, 4); next } /^# / { next } { print }' CHANGELOG.md
} >RELEASE_NOTES.md

# No deltas for a local deploy: mygo would fetch the published releases to
# diff against them, which is slow and needs the network. Turn them off for
# this build only, restoring mygo.json (and whatever was already there) on
# exit.
mygo_backup=$(mktemp)
cp mygo.json "$mygo_backup"
trap 'cp -f "$mygo_backup" mygo.json; rm -f "$mygo_backup"' EXIT
python3 - <<'PY'
import json
c = json.load(open("mygo.json"))
c.setdefault("updates", {})["deltas"] = 0
json.dump(c, open("mygo.json", "w"), ensure_ascii=False, indent=2)
PY

scripts/fetch-sweet-go.sh
scripts/fetch-go-toolchain.sh
scripts/fetch-agent-clis.sh
export MYGO_UPDATER_PRIVATE_KEY="$(cat "$key")"
MYGO_LDFLAGS="-X main.Version=$version -X main.localUpdateFeed=$feed/update-darwin-arm64.json" \
  go tool mygo build -version "$version" -skip-notarize -skip-dmg -o "$out"

arch="$out/darwin-arm64"
archive=$(ls "$arch"/gexi-"$version"-darwin-arm64.tar.gz)
cp -f "$archive" "$feed/"

python3 - "$arch/update-darwin-arm64.json" "$feed/$(basename "$archive")" "$feed/update-darwin-arm64.json" <<'PY'
import json, sys
src, archive, dst = sys.argv[1:4]
m = json.load(open(src))
# The manifest mygo writes names GitHub release URLs. Locally the archive
# lives in the feed directory, so point url at the file; drop delta and
# previous entries, which reference versions this feed does not serve.
m["url"] = archive
m.pop("deltas", None)
m.pop("previous", None)
json.dump(m, open(dst, "w"), ensure_ascii=False, indent=2)
PY

# Keep only the newest archive in the feed.
find "$feed" -maxdepth 1 -name 'gexi-*-darwin-arm64.tar.gz' ! -name "$(basename "$archive")" -delete

# Stage next to the target and swap it in, so the bundle is never missing:
# a running Gexi keeps its old binary until it is launched again.
staged="$app_target.new"
rm -rf "$staged" "$app_target.old"
ditto "$arch/Gexi.app" "$staged"
if [ -e "$app_target" ]; then
  mv "$app_target" "$app_target.old"
fi
mv "$staged" "$app_target"
rm -rf "$app_target.old"

git add mygo.json main.go
git commit -q -m "Release $version"
echo "deploy-local: $version installed to $app_target; feed at $feed"
