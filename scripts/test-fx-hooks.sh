#!/usr/bin/env bash
# Smoke-test experimental hooks on an fx binary with an isolated FX_HOME.
# It proves the build includes hooks, enables them in settings, trusts a
# profile hook, runs PreToolUse, and checks the hook stdin fields.
set -euo pipefail

fx="${1:-}"
if [ -z "$fx" ]; then
  repo="$(cd "$(dirname "$0")/.." && pwd)"
  case "$(uname -s)-$(uname -m)" in
    Darwin-arm64) platform=darwin-arm64 ;;
    Darwin-x86_64) platform=darwin-x64 ;;
    Linux-x86_64) platform=linux-amd64 ;;
    Linux-aarch64) platform=linux-arm64 ;;
    *) echo "test-fx-hooks: unsupported platform" >&2; exit 1 ;;
  esac
  fx="$repo/resources/$platform/bin/fx"
fi
[ -x "$fx" ] || { echo "test-fx-hooks: fx binary not executable: $fx" >&2; exit 1; }
case "$fx" in
  /*) ;;
  *) fx="$(cd "$(dirname "$fx")" && pwd)/$(basename "$fx")" ;;
esac

tmp=$(mktemp -d /tmp/fx-hooks-test.XXXXXX)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/home" "$tmp/workspace"
fx_home="$tmp/home"
log="$tmp/hook-stdin.json"
cat > "$tmp/hook.sh" <<'HOOK'
#!/bin/sh
cat > "$LOG_PATH"
printf '%s\n' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"sweet hook smoke"}}'
HOOK
# Substitute the literal path after writing so the generated script quotes it.
python3 - "$tmp/hook.sh" "$log" <<'PY'
import sys
p, log = sys.argv[1], sys.argv[2]
src = open(p).read().replace("$LOG_PATH", log)
open(p, "w").write(src)
PY
chmod +x "$tmp/hook.sh"
printf '{"experimental":{"hooks":true}}\n' > "$fx_home/settings.json"
printf '{"hooks":{"PreToolUse":[{"matcher":"shell","hooks":[{"type":"command","command":"%s","timeout":5}]}]}}\n' "$tmp/hook.sh" > "$fx_home/hooks.json"

run_fx() {
  (cd "$tmp/workspace" && FX_HOME="$fx_home" FX_AUTO_UPGRADE=0 "$fx" "$@")
}

list_before=$(run_fx hook list --json)
case "$list_before" in
  *'"enabled":true'*'"status":"waiting"'*) ;;
  *) echo "test-fx-hooks: hooks not enabled/waiting: $list_before" >&2; exit 1 ;;
esac
run_fx hook trust >/dev/null
list_after=$(run_fx hook list --json)
case "$list_after" in
  *'"enabled":true'*'"status":"trusted"'*) ;;
  *) echo "test-fx-hooks: hook was not trusted: $list_after" >&2; exit 1 ;;
esac

out=$(run_fx hook test PreToolUse --match shell \
  --input '{"tool_name":"shell","tool_input":{"action":"run","command":"echo hi"},"tool_use_id":"sweet-hook-check"}' \
  --json)
case "$out" in
  *'"decision":"deny"'*'"reason":"sweet hook smoke"'*) ;;
  *) echo "test-fx-hooks: PreToolUse did not deny: $out" >&2; exit 1 ;;
esac
[ -s "$log" ] || { echo "test-fx-hooks: hook stdin was not captured" >&2; exit 1; }
grep -q '"hook_event_name":"PreToolUse"' "$log" || { echo "test-fx-hooks: missing hook_event_name" >&2; exit 1; }
grep -q '"tool_name":"shell"' "$log" || { echo "test-fx-hooks: missing tool_name" >&2; exit 1; }
grep -q '"tool_input":{"action":"run","command":"echo hi"}' "$log" || { echo "test-fx-hooks: missing tool_input" >&2; exit 1; }
echo "test-fx-hooks: ok ($fx)"
