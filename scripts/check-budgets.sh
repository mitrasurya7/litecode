#!/usr/bin/env bash
set -euo pipefail

MAX_BINARY_BYTES=${MAX_BINARY_BYTES:-26214400} # 25 MB
MAX_STARTUP_MS=${MAX_STARTUP_MS:-200}
MAX_IDLE_RSS_KB=${MAX_IDLE_RSS_KB:-40960}    # 40 MB

TMP_DIR=$(mktemp -d)
SERVER_PID=""

cleanup() {
  if [ -z "$SERVER_PID" ] && [ -r "$TMP_DIR/server.pid" ]; then
    SERVER_PID=$(cat "$TMP_DIR/server.pid" 2>/dev/null || true)
  fi
  if [ -n "$SERVER_PID" ]; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

if [ -n "${LITECODE_BIN:-}" ]; then
  BIN_PATH="$LITECODE_BIN"
  if [ ! -x "$BIN_PATH" ]; then
    echo "ERROR: LITECODE_BIN=$BIN_PATH is not executable or does not exist" >&2
    exit 1
  fi
else
  BIN_PATH="$TMP_DIR/litecode"
  CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$BIN_PATH" ./cmd/server
fi

BINARY_BYTES=$(wc -c < "$BIN_PATH" | tr -d ' ')

if command -v python3 >/dev/null 2>&1; then
  STARTUP_MS=$(python3 - "$BIN_PATH" "$TMP_DIR" <<'PY'
import os, socket, subprocess, sys, time, urllib.request

bin_path = sys.argv[1]
tmp_dir = sys.argv[2]

with socket.socket() as s:
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]

db_path = os.path.join(tmp_dir, "litecode.db")
pid_path = os.path.join(tmp_dir, "server.pid")
url = f"http://127.0.0.1:{port}/api/health"

start_ns = time.monotonic_ns()
proc = subprocess.Popen(
    [bin_path, "-addr", f"127.0.0.1:{port}", "-db", db_path],
    stdout=subprocess.DEVNULL,
    stderr=subprocess.DEVNULL,
    start_new_session=False,
)
with open(pid_path, "w") as f:
    f.write(str(proc.pid))

deadline = time.monotonic() + 10.0
while time.monotonic() < deadline:
    if proc.poll() is not None:
        sys.exit(1)
    try:
        with urllib.request.urlopen(url, timeout=0.5) as resp:
            if resp.status == 200:
                print((time.monotonic_ns() - start_ns) // 1_000_000)
                sys.exit(0)
    except Exception:
        time.sleep(0.005)

sys.exit(1)
PY
)
  SERVER_PID=$(cat "$TMP_DIR/server.pid")
else
  PORT=${LITECODE_TEST_PORT:-27489}
  START_MS=$(date +%s%3N)
  "$BIN_PATH" -addr "127.0.0.1:$PORT" -db "$TMP_DIR/litecode.db" >/dev/null 2>&1 &
  SERVER_PID=$!

  STARTUP_MS=""
  for _ in $(seq 1 500); do
    if curl -fsS -o /dev/null "http://127.0.0.1:$PORT/api/health" 2>/dev/null; then
      END_MS=$(date +%s%3N)
      STARTUP_MS=$((END_MS - START_MS))
      break
    fi
    sleep 0.01
  done
  if [ -z "$STARTUP_MS" ]; then
    echo "ERROR: Server failed to respond with HTTP 200 on /api/health" >&2
    exit 1
  fi
fi

sleep 0.5
if ! kill -0 "$SERVER_PID" 2>/dev/null; then
  echo "ERROR: Server process exited unexpectedly" >&2
  exit 1
fi

if [ -r "/proc/$SERVER_PID/status" ]; then
  IDLE_RSS_KB=$(awk '/^VmRSS:/ {print $2}' "/proc/$SERVER_PID/status")
else
  IDLE_RSS_KB=$(ps -o rss= -p "$SERVER_PID" | tr -d ' ')
fi

FAIL=0
BIN_STATUS="PASS"
START_STATUS="PASS"
RSS_STATUS="PASS"

if [ "$BINARY_BYTES" -ge "$MAX_BINARY_BYTES" ]; then
  BIN_STATUS="FAIL"
  FAIL=1
fi
if [ "$STARTUP_MS" -ge "$MAX_STARTUP_MS" ]; then
  START_STATUS="FAIL"
  FAIL=1
fi
if [ "$IDLE_RSS_KB" -ge "$MAX_IDLE_RSS_KB" ]; then
  RSS_STATUS="FAIL"
  FAIL=1
fi

printf "\n%-18s %-14s %-14s %-6s\n" "Metric" "Actual" "Budget" "Status"
printf "%-18s %-14s %-14s %-6s\n" "------------------" "--------------" "--------------" "------"
printf "%-18s %-14s %-14s %-6s\n" "Binary Size" "${BINARY_BYTES} B" "< ${MAX_BINARY_BYTES} B" "$BIN_STATUS"
printf "%-18s %-14s %-14s %-6s\n" "Cold Startup" "${STARTUP_MS} ms" "< ${MAX_STARTUP_MS} ms" "$START_STATUS"
printf "%-18s %-14s %-14s %-6s\n" "Idle RSS" "${IDLE_RSS_KB} KB" "< ${MAX_IDLE_RSS_KB} KB" "$RSS_STATUS"

exit "$FAIL"
