#!/usr/bin/env bash
# Map a Gexi platform name to the GOARCH sweet-go is built for.
set -euo pipefail
case "$1" in
  darwin-arm64|linux-arm64) echo arm64 ;;
  darwin-x64|linux-amd64)   echo amd64 ;;
  *) echo "sweet-go-arch: unknown platform $1" >&2; exit 1 ;;
esac
