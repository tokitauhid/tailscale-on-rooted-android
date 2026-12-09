#!/system/bin/sh
TMP_DIR="/dev/gateway-watchdog"

for pf in "$TMP_DIR/supervisor.pid" "$TMP_DIR/watchdog.pid"; do
  if [ -f "$pf" ]; then
    OLD_PID=$(cat "$pf" 2>/dev/null || true)
    if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
      kill "$OLD_PID" 2>/dev/null || true
      sleep 1
      kill -9 "$OLD_PID" 2>/dev/null || true
    fi
  fi
done

while ip rule del pref 12900 2>/dev/null; do :; done
while ip rule del pref 30500 2>/dev/null; do :; done

[ -w /sys/power/wake_unlock ] && echo gateway_watchdog > /sys/power/wake_unlock 2>/dev/null || true
rm -rf "$TMP_DIR"
