#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MOD_DIR="$SCRIPT_DIR/magisk-module"
DIST_DIR="$SCRIPT_DIR/dist"
ZIP_OUT="$DIST_DIR/gateway-watchdog-magisk.zip"

chmod +x \
  "$MOD_DIR/service.sh" \
  "$MOD_DIR/uninstall.sh" \
  "$MOD_DIR/bin/watchdog-supervisor.sh" \
  "$MOD_DIR/bin/gateway-watchdog.sh" \
  "$SCRIPT_DIR/tests/test_state_machine.sh"

echo "Checking POSIX shell syntax..."
sh -n \
  "$MOD_DIR/service.sh" \
  "$MOD_DIR/uninstall.sh" \
  "$MOD_DIR/bin/watchdog-supervisor.sh" \
  "$MOD_DIR/bin/gateway-watchdog.sh"

echo "Running off-device state machine tests..."
"$SCRIPT_DIR/tests/test_state_machine.sh"

mkdir -p "$DIST_DIR"
rm -f "$ZIP_OUT"
(
  cd "$MOD_DIR"
  zip -r "$ZIP_OUT" module.prop service.sh uninstall.sh bin/watchdog-supervisor.sh bin/gateway-watchdog.sh >/dev/null
)

ls -lh "$ZIP_OUT"
