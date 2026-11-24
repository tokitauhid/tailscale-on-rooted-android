#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MOD_DIR="$SCRIPT_DIR/magisk-module"
BIN_PATH="$MOD_DIR/bin/tailscale-dash"
TARGET="${ADB_TARGET:-100.122.96.24:5555}"
STAGE="/data/local/tmp/tailscale-dash-stage"

if [ ! -f "$BIN_PATH" ]; then
  echo "Binary missing at $BIN_PATH; run ./dashboard/build.sh first." >&2
  exit 1
fi

if [ -f "$SCRIPT_DIR/config.local.json" ]; then
  CFG_SRC="$SCRIPT_DIR/config.local.json"
else
  CFG_SRC="$SCRIPT_DIR/config.example.json"
fi

echo "Connecting to ADB target $TARGET..."
adb connect "$TARGET" >/dev/null || true
adb -s "$TARGET" wait-for-device

echo "Staging Magisk module and config ($CFG_SRC)..."
adb -s "$TARGET" shell "rm -rf $STAGE && mkdir -p $STAGE/bin"
adb -s "$TARGET" push "$MOD_DIR/module.prop" "$STAGE/module.prop" >/dev/null
adb -s "$TARGET" push "$MOD_DIR/service.sh" "$STAGE/service.sh" >/dev/null
adb -s "$TARGET" push "$BIN_PATH" "$STAGE/bin/tailscale-dash" >/dev/null
adb -s "$TARGET" push "$CFG_SRC" "$STAGE/config.json" >/dev/null

echo "Installing to /data/adb/modules/tailscale-dash and starting live daemon (no reboot)..."
adb -s "$TARGET" shell su << 'EOF'
set -eu
STAGE="/data/local/tmp/tailscale-dash-stage"
MOD="/data/adb/modules/tailscale-dash"
DATA="/data/adb/tailscale-dash"

mkdir -p "$MOD/bin" "$DATA"

# Stop existing daemon cleanly if running
if [ -f "$DATA/dash.pid" ]; then
  OLD_PID=$(cat "$DATA/dash.pid" 2>/dev/null || true)
  if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
    kill "$OLD_PID" 2>/dev/null || true
    sleep 1
  fi
fi
for P in $(pidof tailscale-dash 2>/dev/null || true); do
  kill "$P" 2>/dev/null || true
  sleep 1
done

cp "$STAGE/module.prop" "$MOD/module.prop"
cp "$STAGE/service.sh" "$MOD/service.sh"
cp "$STAGE/bin/tailscale-dash" "$MOD/bin/tailscale-dash"
cp "$STAGE/config.json" "$DATA/config.json"

chmod 0644 "$MOD/module.prop"
chmod 0755 "$MOD/service.sh" "$MOD/bin/tailscale-dash"
chmod 0600 "$DATA/config.json"
rm -rf "$STAGE"

: > "$DATA/dash.log"
sh "$MOD/service.sh" </dev/null >/dev/null 2>&1 &
sleep 3

NEW_PID=$(cat "$DATA/dash.pid" 2>/dev/null || true)
if [ -n "$NEW_PID" ] && kill -0 "$NEW_PID" 2>/dev/null; then
  echo "tailscale-dash running as PID $NEW_PID"
  cat "$DATA/dash.log"
else
  echo "ERROR: tailscale-dash failed to stay running" >&2
  cat "$DATA/dash.log" >&2 || true
  exit 1
fi
EOF
