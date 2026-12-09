#!/system/bin/sh
MODDIR=${0%/*}
WATCHDOG="${MODDIR}/gateway-watchdog.sh"
DATA_DIR="${WATCHDOG_DATA_DIR:-/data/adb/gateway-watchdog}"
TMP_DIR="${WATCHDOG_TMP_DIR:-/dev/gateway-watchdog}"
HEARTBEAT_STALE_SEC="${HEARTBEAT_STALE_SEC:-180}"
LOG_FILE="${DATA_DIR}/watchdog.log"

mkdir -p "$DATA_DIR" "$TMP_DIR"
echo $$ > "${TMP_DIR}/supervisor.pid"

log_sup() {
  printf '%s [SUPERVISOR] %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$1" >> "$LOG_FILE" 2>/dev/null || true
}

start_watchdog() {
  /system/bin/sh "$WATCHDOG" </dev/null >/dev/null 2>&1 &
  WD_PID=$!
  echo "$WD_PID" > "${TMP_DIR}/watchdog.pid"
  date +%s > "${TMP_DIR}/heartbeat"
}

cleanup() {
  if [ -n "${WD_PID:-}" ] && kill -0 "$WD_PID" 2>/dev/null; then
    kill "$WD_PID" 2>/dev/null || true
  fi
  rm -f "${TMP_DIR}/supervisor.pid"
  exit 0
}
trap cleanup TERM INT

start_watchdog

while :; do
  sleep 30
  if [ -z "${WD_PID:-}" ] || ! kill -0 "$WD_PID" 2>/dev/null; then
    log_sup "watchdog exited unexpectedly; respawning in 5s"
    sleep 5
    start_watchdog
    continue
  fi
  if [ -f "${TMP_DIR}/heartbeat" ]; then
    NOW_TS=$(date +%s)
    HB_TS=$(cat "${TMP_DIR}/heartbeat" 2>/dev/null || echo 0)
    case "$HB_TS" in
      ''|*[!0-9]*) HB_TS=0 ;;
    esac
    if [ "$HB_TS" -gt 0 ] && [ "$NOW_TS" -gt "$HB_TS" ]; then
      AGE=$((NOW_TS - HB_TS))
      if [ "$AGE" -gt "$HEARTBEAT_STALE_SEC" ]; then
        log_sup "watchdog heartbeat stale (${AGE}s > ${HEARTBEAT_STALE_SEC}s); killing PID $WD_PID and respawning"
        kill -9 "$WD_PID" 2>/dev/null || true
        sleep 5
        start_watchdog
      fi
    fi
  fi
done
