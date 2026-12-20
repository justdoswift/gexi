#!/usr/bin/env bash
# Footprint regression A/B for gexi.
#
# Builds the HEAD baseline and the current working tree, then drives both
# through the same isolated scenario: one filled session, five more filled
# sessions (each pane's scrollback filled with seq), then a fresh empty
# session that hides them all. Measures macOS phys_footprint, Go heap via
# mem.stats, and whether the hidden history comes back when reselected.
#
# Everything lives under mktemp: temp HOME, temp GEXI_HOME, temp cwd. It
# never opens the real user support dirs. Usage: scripts/footprint-regression.sh [base-ref]
set -euo pipefail
cd "$(dirname "$0")/.."
BASE=${1:-HEAD}
ROOT=$(mktemp -d "${TMPDIR:-/tmp}/gexi-footprint-XXXXXX")
PID=""
cleanup() {
  if [ -n "$PID" ] && kill -0 "$PID" 2>/dev/null; then kill "$PID" 2>/dev/null || true; fi
  git worktree remove --force "$ROOT/src-before" >/dev/null 2>&1 || true
  rm -rf "$ROOT"
}
trap cleanup EXIT
echo "== building baseline $BASE and working tree =="
git worktree add --detach "$ROOT/src-before" "$BASE" >/dev/null 2>&1
( cd "$ROOT/src-before" && go build -o "$ROOT/gexi-before" . )
go build -o "$ROOT/gexi-after" .
go build -o "$ROOT/gexi-cli" ./cmd/gexi

measure() {
  local label=$1 pid=$2 sock=$3 out=$4
  footprint "$pid" > "$out/fp-$label.txt" 2>&1 || true
  python3 - "$sock" "$out/mem-$label.json" <<'PY'
import json, socket, sys
s = socket.socket(socket.AF_UNIX); s.connect(sys.argv[1])
s.sendall(b'{"id":"m","method":"mem.stats"}\n')
buf = b""
while not buf.endswith(b"\n"): buf += s.recv(65536)
data = buf.decode().strip(); open(sys.argv[2], "w").write(data)
PY
}

run_one() {
  local label=$1 bin=$2 cache=$3
  local R="$ROOT/run-$label"
  mkdir -p "$R/home/Library/Caches" "$R/data" "$R/cwd"
  if [ -n "$cache" ] && [ -d "$cache" ]; then cp -R "$cache" "$R/home/Library/Caches/"; fi
  printf '%s\n' '{"terminalScrollback":4,"remoteEnabled":false,"island":false}' > "$R/data/settings.json"
  local S="$R/data/control.sock"
  ( cd "$R/cwd" && exec env -i HOME="$R/home" GEXI_HOME="$R/data" PATH=/usr/bin:/bin:/usr/sbin:/sbin USER="${USER:-gexi}" LOGNAME="${LOGNAME:-gexi}" TMPDIR="${TMPDIR:-/tmp}" "$bin" > "$R/app.log" 2>&1 ) &
  PID=$!
  local i
  for i in $(seq 1 120); do GEXI_HOME="$R/data" "$ROOT/gexi-cli" --socket "$S" ping >/dev/null 2>&1 && break; sleep 0.25; done
  local cli=(env GEXI_HOME="$R/data" "$ROOT/gexi-cli" --socket "$S")
  "${cli[@]}" ping >/dev/null
  sleep 4
  fill_pane() {
    local j
    "${cli[@]}" send -e 'seq 1 800000; echo GEXI_DONE' >/dev/null
    for j in $(seq 1 80); do
      "${cli[@]}" capture 2>/dev/null | grep -q GEXI_DONE && break
      sleep 0.25
    done
    sleep 0.3
  }
  "${cli[@]}" --json new-session > "$R/first.json"
  FIRST=$(sed -n 's/.*"session": "\([^"]*\)".*/\1/p' "$R/first.json")
  fill_pane
  measure A "$PID" "$S" "$R"
  for i in 2 3 4 5 6; do "${cli[@]}" --json new-session >/dev/null; fill_pane; done
  measure B "$PID" "$S" "$R"
  "${cli[@]}" --json new-session >/dev/null; sleep 3
  measure C "$PID" "$S" "$R"
  "${cli[@]}" session-select "$FIRST" >/dev/null; sleep 0.8
  "${cli[@]}" capture --scrollback > "$R/restored.txt" 2>/dev/null || true
  RESTORED_BYTES=$(wc -c < "$R/restored.txt" | tr -d ' ')
  RESTORED_LINES=$(wc -l < "$R/restored.txt" | tr -d ' ')
  measure D "$PID" "$S" "$R"
  echo "[$label] footprint/peak MB:"
  for st in A B C D; do
    local fp peak
    fp=$(grep -m1 'phys_footprint:' "$R/fp-$st.txt" | awk '{print $2}' || true)
    peak=$(grep -m1 'phys_footprint_peak:' "$R/fp-$st.txt" | awk '{print $2}' || true)
    printf "  %s footprint=%s MB peak=%s MB" "$st" "${fp:-?}" "${peak:-?}"
    python3 - "$R/mem-$st.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))["result"]
c = d.get("caches", {})
print(" heapAlloc=%.1f heapSys=%.1f goroutines=%d caches=%s" % (d["heapAllocMB"], d["heapSysMB"], d["numGoroutine"], json.dumps(c, sort_keys=True)))
PY
  done
  echo "[$label] reselected first hidden session: restored bytes=$RESTORED_BYTES lines=$RESTORED_LINES"
  "${cli[@]}" quit >/dev/null 2>&1 || true
  for i in $(seq 1 25); do kill -0 "$PID" 2>/dev/null || break; sleep 0.2; done
  kill -0 "$PID" 2>/dev/null && kill "$PID" 2>/dev/null || true
  PID=""
}

echo "== before =="; run_one before "$ROOT/gexi-before" ""
echo "== after =="; run_one after "$ROOT/gexi-after" "$ROOT/run-before/home/Library/Caches/mygo"
echo "== done =="
