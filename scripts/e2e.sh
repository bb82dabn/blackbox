#!/usr/bin/env bash
# Reproducible end-to-end browser test run.
# 1. Builds the frontend (embedded into the Go binary).
# 2. Starts an isolated synthetic demo server (login, Time Machine, incidents,
#    storage, fleet) on a loopback port.
# 3. Starts a second fresh non-demo server for the first-run setup wizard test.
# 4. Runs Playwright (desktop + responsive tablet/mobile) and cleans everything up.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if [ -x "$ROOT/.tools/go/bin/go" ]; then
  export PATH="$ROOT/.tools/go/bin:$PATH"
  export GOPATH="${GOPATH:-$ROOT/.tools/gopath}"
  export GOCACHE="${GOCACHE:-$ROOT/.tools/gocache}"
fi

PORT="${BLACKBOX_E2E_PORT:-17072}"
SETUP_PORT="${BLACKBOX_E2E_SETUP_PORT:-17073}"
URL="http://127.0.0.1:${PORT}"
SETUP_URL="http://127.0.0.1:${SETUP_PORT}"

echo "[e2e] building frontend"
(cd frontend && npm run build >/dev/null)

echo "[e2e] embedding frontend into internal/webui/dist"
mkdir -p internal/webui/dist
cp -r frontend/dist/. internal/webui/dist/

BIN="$(mktemp "${TMPDIR:-/tmp}/blackbox-e2e-bin.XXXXXX")"
DATA_DIR="$(mktemp -d "${TMPDIR:-/tmp}/blackbox-demo-e2e.XXXXXX")"
SETUP_DATA_DIR="$(mktemp -d "${TMPDIR:-/tmp}/blackbox-setup-e2e.XXXXXX")"
DEMO_PID=""
SETUP_PID=""
cleanup() {
  for pid in "$SETUP_PID" "$DEMO_PID"; do
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
      wait "$pid" 2>/dev/null || true
    fi
  done
  rm -f "$BIN"
  rm -rf "$DATA_DIR" "$SETUP_DATA_DIR"
}
trap cleanup EXIT

echo "[e2e] building BlackBox binary"
go build -o "$BIN" ./cmd/blackbox

echo "[e2e] seeding isolated synthetic demo data in $DATA_DIR"
"$BIN" demo-seed -data-dir "$DATA_DIR" >/dev/null 2>&1

echo "[e2e] starting demo server with embedded UI on $URL"
"$BIN" serve -demo -data-dir "$DATA_DIR" -addr "127.0.0.1:${PORT}" >"$DATA_DIR/server.log" 2>&1 &
DEMO_PID=$!

echo "[e2e] starting fresh non-demo server for setup wizard on $SETUP_URL"
"$BIN" serve -data-dir "$SETUP_DATA_DIR" -addr "127.0.0.1:${SETUP_PORT}" >"$SETUP_DATA_DIR/server.log" 2>&1 &
SETUP_PID=$!

wait_ready() {
  local url="$1" name="$2" dir="$3"
  for _ in $(seq 1 80); do
    if curl -sf "$url/healthz" >/dev/null 2>&1; then return 0; fi
    sleep 0.25
  done
  echo "[e2e] $name failed to start; log:" >&2
  cat "$dir/server.log" >&2 || true
  return 1
}
wait_ready "$URL" "demo server" "$DATA_DIR"
wait_ready "$SETUP_URL" "setup server" "$SETUP_DATA_DIR"

echo "[e2e] running Playwright (desktop + setup wizard + responsive tablet/mobile)"
cd frontend
BLACKBOX_E2E_URL="$URL" \
BLACKBOX_E2E_SETUP_URL="$SETUP_URL" \
BLACKBOX_E2E_SETUP_TOKEN_FILE="$SETUP_DATA_DIR/setup.token" \
  npx playwright test
