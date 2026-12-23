#!/usr/bin/env bash
# Publish a release to GitHub: build, upload the draft, replace its body
# with this version's changelog section, and publish it.
#
# The version bump in mygo.json and main.go and the CHANGELOG section are
# committed and pushed first (see AGENTS.md). The update signing key is read
# from the mygo key on this Mac, so mygo.json keeps no privateKey field.
set -euo pipefail
cd "$(dirname "$0")/.."

version=$(awk -F'"' '/^[[:space:]]*"version"/ { print $4; exit }' mygo.json)
if [ -z "$version" ]; then
  echo "deploy-prod: mygo.json has no version" >&2
  exit 1
fi
if ! grep -q "^## $version\$" CHANGELOG.md; then
  echo "deploy-prod: CHANGELOG.md has no ## $version section" >&2
  exit 1
fi

key="$HOME/Library/Application Support/mygo/update-keys/mygo-update.key"
if [ ! -f "$key" ]; then
  echo "deploy-prod: update signing key missing at $key" >&2
  exit 1
fi
export MYGO_UPDATER_PRIVATE_KEY="$(cat "$key")"

scripts/build.sh -upload

notes=$(mktemp)
trap 'rm -f "$notes"' EXIT
scripts/release-notes.sh --current >"$notes"
gh release edit "v$version" --notes-file "$notes"

got=$(gh release view "v$version" --json body --jq .body)
if [ "$(printf '%s\n' "$got" | tr -d '[:space:]')" != "$(tr -d '[:space:]' <"$notes")" ]; then
  echo "deploy-prod: release body for v$version does not match CHANGELOG" >&2
  diff <(printf '%s\n' "$got") "$notes" >&2 || true
  exit 1
fi

gh release edit "v$version" --draft=false
echo "deploy-prod: v$version published"
