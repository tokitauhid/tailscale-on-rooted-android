#!/system/bin/sh
MODDIR=${0%/*}
SUPERVISOR="$MODDIR/bin/watchdog-supervisor.sh"
DATA_DIR="/data/adb/gateway-watchdog"
TMP_DIR="/dev/gateway-watchdog"

while [ "$(getprop sys.boot_completed)" != "1" ]; do
  sleep 2
done

settings put global wifi_sleep_policy 2 >/dev/null 2>&1 || true
settings put global captive_portal_mode 0 >/dev/null 2>&1 || true

mkdir -p "$DATA_DIR" "$TMP_DIR"

for pf in "$TMP_DIR/supervisor.pid" "$TMP_DIR/watchdog.pid"; do
  if [ -f "$pf" ]; then
    OLD_PID=$(cat "$pf" 2>/dev/null || true)
    if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
      kill "$OLD_PID" 2>/dev/null || true
      sleep 1
      kill -9 "$OLD_PID" 2>/dev/null || true
    fi
    rm -f "$pf"
  fi
done

nohup /system/bin/sh "$SUPERVISOR" </dev/null >/dev/null 2>&1 &
