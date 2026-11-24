#!/system/bin/sh
MODDIR=${0%/*}
BIN="$MODDIR/bin/tailscale-dash"
DATA_DIR="/data/adb/tailscale-dash"
CFG="$DATA_DIR/config.json"
LOG="$DATA_DIR/dash.log"
PIDFILE="$DATA_DIR/dash.pid"

while [ "$(getprop sys.boot_completed)" != "1" ]; do
  sleep 2
done

# Wait until tailscale0 has an IPv4 address so the server can bind strictly to it.
while ! ip -4 addr show tailscale0 2>/dev/null | grep -q 'inet '; do
  sleep 2
done

mkdir -p "$DATA_DIR"

if [ -f "$PIDFILE" ]; then
  OLD_PID=$(cat "$PIDFILE" 2>/dev/null)
  if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
    kill "$OLD_PID" 2>/dev/null
    sleep 1
  fi
fi

"$BIN" -config "$CFG" >> "$LOG" 2>&1 &
echo $! > "$PIDFILE"
