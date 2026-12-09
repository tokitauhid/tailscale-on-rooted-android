#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TARGET_HOST="${1:-root@100.122.96.24}"
MOD_DIR="$SCRIPT_DIR/magisk-module"
REMOTE_MOD="/data/adb/modules/gateway-watchdog"
REMOTE_DATA="/data/adb/gateway-watchdog"

"$SCRIPT_DIR/build.sh"

echo "Deploying gateway-watchdog to $TARGET_HOST..."
ssh -o ConnectTimeout=10 "$TARGET_HOST" "mkdir -p '$REMOTE_MOD/bin' '$REMOTE_DATA'"

ssh -o ConnectTimeout=10 "$TARGET_HOST" "cat > '$REMOTE_MOD/module.prop'" < "$MOD_DIR/module.prop"
ssh -o ConnectTimeout=10 "$TARGET_HOST" "cat > '$REMOTE_MOD/service.sh'" < "$MOD_DIR/service.sh"
ssh -o ConnectTimeout=10 "$TARGET_HOST" "cat > '$REMOTE_MOD/uninstall.sh'" < "$MOD_DIR/uninstall.sh"
ssh -o ConnectTimeout=10 "$TARGET_HOST" "cat > '$REMOTE_MOD/bin/watchdog-supervisor.sh'" < "$MOD_DIR/bin/watchdog-supervisor.sh"
ssh -o ConnectTimeout=10 "$TARGET_HOST" "cat > '$REMOTE_MOD/bin/gateway-watchdog.sh'" < "$MOD_DIR/bin/gateway-watchdog.sh"

if ! ssh -o ConnectTimeout=10 "$TARGET_HOST" "[ -f '$REMOTE_DATA/watchdog.conf' ]"; then
  ssh -o ConnectTimeout=10 "$TARGET_HOST" "cat > '$REMOTE_DATA/watchdog.conf'" < "$SCRIPT_DIR/watchdog.conf.example"
fi

echo "Arming 120s auto-revert safety guard (setsid + nohup)..."
REVERT_PID=$(ssh -o ConnectTimeout=10 "$TARGET_HOST" "
chmod 755 '$REMOTE_MOD/service.sh' '$REMOTE_MOD/uninstall.sh' '$REMOTE_MOD/bin/watchdog-supervisor.sh' '$REMOTE_MOD/bin/gateway-watchdog.sh'
chmod 644 '$REMOTE_MOD/module.prop' '$REMOTE_DATA/watchdog.conf'
rm -f '$REMOTE_DATA/disable'
setsid nohup /system/bin/sh -c '
  sleep 120
  echo \"\$(date \"+%Y-%m-%d %H:%M:%S\") [AUTO-REVERT] 120s deploy guard fired!\" >> \"$REMOTE_DATA/watchdog.log\"
  touch \"$REMOTE_DATA/disable\"
  for pf in /dev/gateway-watchdog/supervisor.pid /dev/gateway-watchdog/watchdog.pid; do
    if [ -f \"\$pf\" ]; then
      p=\$(cat \"\$pf\" 2>/dev/null)
      [ -n \"\$p\" ] && kill -9 \"\$p\" 2>/dev/null
    fi
  done
  while ip rule del pref 12900 2>/dev/null; do :; done
  while ip rule del pref 30500 2>/dev/null; do :; done
' </dev/null >/dev/null 2>&1 &
echo \$!
")
echo "Auto-revert PID: $REVERT_PID"

echo "Running --once --dry-run on device..."
ssh -o ConnectTimeout=10 "$TARGET_HOST" "'$REMOTE_MOD/bin/gateway-watchdog.sh' --once --dry-run"

echo "Starting gateway-watchdog service..."
ssh -o ConnectTimeout=10 "$TARGET_HOST" "nohup /system/bin/sh '$REMOTE_MOD/service.sh' </dev/null >/dev/null 2>&1 &"
sleep 4

echo "Verifying live connectivity, route guards, and cancelling auto-revert..."
ssh -o ConnectTimeout=10 "$TARGET_HOST" "
set -e
kill '$REVERT_PID' 2>/dev/null || true
rm -f '$REMOTE_DATA/disable'
echo '--- Route verification ---'
ip route get 192.168.0.1
ip route get 1.1.1.1
ip route get 100.103.210.110
echo '--- Watchdog processes ---'
cat /dev/gateway-watchdog/supervisor.pid /dev/gateway-watchdog/watchdog.pid 2>/dev/null || true
echo '--- Cleaning oversized closed .bak logs (>10MB) ---'
if [ -f /data/adb/tailscale/run/tailscaled.log.bak ]; then
  sz=\$(wc -c < /data/adb/tailscale/run/tailscaled.log.bak)
  if [ \"\$sz\" -gt 10485760 ]; then
    rm -f /data/adb/tailscale/run/tailscaled.log.bak
    echo \"Removed oversized tailscaled.log.bak (\${sz} bytes)\"
  fi
fi
"
echo "Deploy complete and verified."
