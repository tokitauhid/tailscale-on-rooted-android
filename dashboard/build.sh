#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MOD_DIR="$SCRIPT_DIR/magisk-module"
BIN_OUT="$MOD_DIR/bin/tailscale-dash"
DIST_DIR="$SCRIPT_DIR/dist"
ZIP_OUT="$DIST_DIR/tailscale-dash-magisk.zip"

if command -v go >/dev/null 2>&1; then
  GO_CMD=(go)
elif command -v mise >/dev/null 2>&1; then
  GO_CMD=(mise exec -- go)
else
  echo "error: go not found in PATH or mise" >&2
  exit 1
fi

mkdir -p "$MOD_DIR/bin" "$DIST_DIR"

echo "Building static linux/arm64 binary..."
(
  cd "$SCRIPT_DIR"
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 "${GO_CMD[@]}" build -trimpath -ldflags="-s -w" -o "$BIN_OUT" .
)
chmod +x "$BIN_OUT" "$MOD_DIR/service.sh"

echo "Packaging Magisk module zip..."
rm -f "$ZIP_OUT"
(
  cd "$MOD_DIR"
  zip -r "$ZIP_OUT" module.prop service.sh bin/tailscale-dash >/dev/null
)

ls -lh "$BIN_OUT" "$ZIP_OUT"
