#!/system/bin/sh
# Smart LAN, Policy-Route & Tunnel Watchdog (gateway-watchdog v2.0.0)
# Pure POSIX /system/bin/sh — zero routine flash writes, bootloop-safe.

set -u

DATA_DIR="${WATCHDOG_DATA_DIR:-/data/adb/gateway-watchdog}"
TMP_DIR="${WATCHDOG_TMP_DIR:-/dev/gateway-watchdog}"
CONF_FILE="${WATCHDOG_CONF:-$DATA_DIR/watchdog.conf}"
DISABLE_FILE="${DATA_DIR}/disable"
LOG_FILE="${DATA_DIR}/watchdog.log"
INCIDENT_LOG="${DATA_DIR}/incidents.log"
REBOOT_HISTORY="${DATA_DIR}/reboots.history"

WAKE_LOCK_FILE="${WATCHDOG_WAKE_LOCK:-/sys/power/wake_lock}"
WAKE_UNLOCK_FILE="${WATCHDOG_WAKE_UNLOCK:-/sys/power/wake_unlock}"
USB_PRESENT_FILE="${WATCHDOG_USB_PRESENT:-/sys/class/power_supply/usb/present}"
BAT_CAP_FILE="${WATCHDOG_BAT_CAP:-/sys/class/power_supply/battery/capacity}"
PROC_UPTIME_FILE="${WATCHDOG_PROC_UPTIME:-/proc/uptime}"

TS_BIN="${WATCHDOG_TS_BIN:-/data/adb/tailscale/bin/tailscale}"
JQ_BIN="${WATCHDOG_JQ_BIN:-/data/adb/tailscale/bin/jq}"
TS_SOCK="${WATCHDOG_TS_SOCK:-/data/adb/tailscale/tailscaled.sock}"
TS_SVC="${WATCHDOG_TS_SVC:-/data/adb/tailscale/scripts/tailscaled.service}"
CF_SVC="${WATCHDOG_CF_SVC:-/data/adb/modules/cloudflared/service.sh}"
DASH_SVC="${WATCHDOG_DASH_SVC:-/data/adb/modules/tailscale-dash/service.sh}"

TS_LOG="${WATCHDOG_TS_LOG:-/data/adb/tailscale/run/tailscaled.log}"
TS_LOG_BAK="${WATCHDOG_TS_LOG_BAK:-/data/adb/tailscale/run/tailscaled.log.bak}"
CF_LOG="${WATCHDOG_CF_LOG:-/data/adb/cloudflared/cloudflared.log}"
REBOOT_BIN="${WATCHDOG_REBOOT_BIN:-/system/bin/reboot}"

# Defaults (overridden by watchdog.conf)
CHECK_INTERVAL_SEC=60
BOOT_GRACE_SEC=180
ALLOWED_SSIDS="**Mim**|**Mim** 2|**Mim** 2nd (5GHz)"
EXPECTED_GW_MAC="3c:78:95:5f:53:88"
WAN_TARGETS="1.1.1.1 8.8.8.8 9.9.9.9"
WAN_HTTPS_URL="https://connectivitycheck.gstatic.com/generate_204"
CLOUDFLARED_READY_URL="http://127.0.0.1:20241/ready"
DASH_STATS_URL="http://100.122.96.24:8080/api/stats"

TIER1_SEC=180
TIER2_SEC=480
TIER3_REBOOT_SEC=1200
WRONG_NET_DEBOUNCE=3
WRONG_NET_COOLDOWN_SEC=600
DAEMON_BACKOFF_BASE_SEC=300
DAEMON_BACKOFF_MAX_SEC=1200
DAEMON_BACKOFF_RESET_SEC=1800

MIN_BATTERY_PCT=15
MAX_REBOOTS_24H=3
MIN_CLOCK_EPOCH=1704067200

ENABLE_LOCAL_LAN_RULE_GUARD=1
ENABLE_UNVALIDATED_WIFI_FALLBACK_RULE=1

MAX_WATCHDOG_LOG_BYTES=262144
MAX_INCIDENT_LOG_BYTES=262144
MAX_DAEMON_LOG_BYTES=10485760

RUN_ONCE=0
DRY_RUN=0
STATUS_ONLY=0
SKIP_BOOT_GRACE="${SKIP_BOOT_GRACE:-0}"

for arg in "$@"; do
  case "$arg" in
    --once) RUN_ONCE=1 ;;
    --dry-run) DRY_RUN=1 ;;
    --status) STATUS_ONLY=1; RUN_ONCE=1; DRY_RUN=1 ;;
    --help|-h)
      echo "Usage: $0 [--once] [--dry-run] [--status]"
      exit 0
      ;;
  esac
done

[ -f "$CONF_FILE" ] && . "$CONF_FILE"

mkdir -p "$DATA_DIR" "$TMP_DIR"

log_msg() {
  lvl="$1"
  msg="$2"
  line="$(date '+%Y-%m-%d %H:%M:%S') [$lvl] $msg"
  printf '%s\n' "$line" >> "$LOG_FILE" 2>/dev/null || true
  if [ "$RUN_ONCE" -eq 1 ] || [ -t 1 ]; then
    printf '%s\n' "$line"
  fi
}

log_state_transition() {
  new_state="$1"
  detail="$2"
  prev_state="$(cat "$TMP_DIR/state" 2>/dev/null || echo "INIT")"
  if [ "$new_state" != "$prev_state" ]; then
    log_msg "STATE" "$prev_state -> $new_state ($detail)"
    printf '%s' "$new_state" > "$TMP_DIR/state"
  fi
}

acquire_wakelock() {
  if [ "$DRY_RUN" -eq 0 ] && [ -w "$WAKE_LOCK_FILE" ]; then
    echo "gateway_watchdog" > "$WAKE_LOCK_FILE" 2>/dev/null || true
  fi
}

release_wakelock() {
  if [ "$DRY_RUN" -eq 0 ] && [ -w "$WAKE_UNLOCK_FILE" ]; then
    echo "gateway_watchdog" > "$WAKE_UNLOCK_FILE" 2>/dev/null || true
  fi
}

cleanup() {
  release_wakelock
  exit 0
}
trap cleanup TERM INT

file_size_bytes() {
  f="$1"
  [ -f "$f" ] || { echo 0; return; }
  wc -c < "$f" 2>/dev/null | tr -d ' ' || echo 0
}

rotate_logs() {
  sz="$(file_size_bytes "$LOG_FILE")"
  if [ "$sz" -gt "$MAX_WATCHDOG_LOG_BYTES" ]; then
    mv -f "$LOG_FILE" "${LOG_FILE}.1" 2>/dev/null || : > "$LOG_FILE"
  fi
  isz="$(file_size_bytes "$INCIDENT_LOG")"
  if [ "$isz" -gt "$MAX_INCIDENT_LOG_BYTES" ]; then
    mv -f "$INCIDENT_LOG" "${INCIDENT_LOG}.1" 2>/dev/null || : > "$INCIDENT_LOG"
  fi
  for open_log in "$TS_LOG" "$CF_LOG"; do
    lsz="$(file_size_bytes "$open_log")"
    if [ "$lsz" -gt "$MAX_DAEMON_LOG_BYTES" ]; then
      if [ "$DRY_RUN" -eq 0 ]; then
        : > "$open_log" 2>/dev/null || true
      fi
      log_msg "MAINT" "truncated open log $open_log (was ${lsz}B)"
    fi
  done
  if [ -f "$TS_LOG_BAK" ]; then
    bsz="$(file_size_bytes "$TS_LOG_BAK")"
    if [ "$bsz" -gt "$MAX_DAEMON_LOG_BYTES" ]; then
      if [ "$DRY_RUN" -eq 0 ]; then
        rm -f "$TS_LOG_BAK" 2>/dev/null || true
      fi
      log_msg "MAINT" "removed oversized closed backup log $TS_LOG_BAK (was ${bsz}B)"
    fi
  fi
}

get_uptime_sec() {
  u="$(cut -d. -f1 "$PROC_UPTIME_FILE" 2>/dev/null || echo 0)"
  case "$u" in ''|*[!0-9]*) u=0 ;; esac
  echo "$u"
}

get_now_ts() {
  t="$(date +%s 2>/dev/null || echo 0)"
  case "$t" in ''|*[!0-9]*) t=0 ;; esac
  echo "$t"
}

is_clock_valid() {
  [ "$1" -ge "$MIN_CLOCK_EPOCH" ]
}

get_usb_present() {
  v="$(cat "$USB_PRESENT_FILE" 2>/dev/null || echo 1)"
  case "$v" in 0|1) echo "$v" ;; *) echo 1 ;; esac
}

get_battery_cap() {
  v="$(cat "$BAT_CAP_FILE" 2>/dev/null || echo 100)"
  case "$v" in ''|*[!0-9]*) v=100 ;; esac
  echo "$v"
}

strip_outer_quotes() {
  s="$1"
  s="${s#\"}"
  s="${s%\"}"
  printf '%s' "$s"
}

# Validate IPv4 CIDR: prefix >= 16 and <= 32, and must NOT overlap 100.64.0.0/10
validate_lan_cidr() {
  cidr="$1"
  ip_part="${cidr%/*}"
  pfx="${cidr#*/}"
  [ "$ip_part" != "$cidr" ] || return 1
  case "$pfx" in ''|*[!0-9]*) return 1 ;; esac
  [ "$pfx" -ge 16 ] && [ "$pfx" -le 32 ] || return 1

  old_ifs="$IFS"
  IFS='.'
  set -- $ip_part
  IFS="$old_ifs"
  [ $# -eq 4 ] || return 1
  o1="$1"; o2="$2"; o3="$3"; o4="$4"
  for o in "$o1" "$o2" "$o3" "$o4"; do
    case "$o" in ''|*[!0-9]*) return 1 ;; esac
    [ "$o" -ge 0 ] && [ "$o" -le 255 ] || return 1
  done
  # Reject 100.64.0.0/10 (100.64.x.x - 100.127.x.x)
  if [ "$o1" -eq 100 ] && [ "$o2" -ge 64 ] && [ "$o2" -le 127 ]; then
    return 1
  fi
  return 0
}

compute_subnet_cidr() {
  ip_cidr="$1"
  ip_part="${ip_cidr%/*}"
  pfx="${ip_cidr#*/}"
  old_ifs="$IFS"
  IFS='.'
  set -- $ip_part
  IFS="$old_ifs"
  [ $# -eq 4 ] || return 1
  o1="$1"; o2="$2"; o3="$3"; o4="$4"
  if [ "$pfx" -eq 24 ]; then
    printf '%s.%s.%s.0/24' "$o1" "$o2" "$o3"
  elif [ "$pfx" -eq 16 ]; then
    printf '%s.%s.0.0/16' "$o1" "$o2"
  else
    # Bitwise mask via awk for arbitrary /16../32
    awk -v a="$o1" -v b="$o2" -v c="$o3" -v d="$o4" -v p="$pfx" 'BEGIN {
      ip = ((a*256 + b)*256 + c)*256 + d;
      step = 2^(32-p);
      net = int(ip / step) * step;
      r4 = net % 256; net = int(net / 256);
      r3 = net % 256; net = int(net / 256);
      r2 = net % 256; r1 = int(net / 256);
      printf "%d.%d.%d.%d/%d", r1, r2, r3, r4, p;
    }'
  fi
}

read_wlan_context() {
  WLAN_IP_CIDR=""
  WLAN_SUBNET=""
  WLAN_GW=""
  WLAN_SSID=""
  WLAN_GW_MAC=""

  addr_line="$(timeout 4 ip -o -4 addr show dev wlan0 2>/dev/null | head -n 1 || true)"
  if [ -n "$addr_line" ]; then
    WLAN_IP_CIDR="$(printf '%s\n' "$addr_line" | awk '{for(i=1;i<=NF;i++) if($i=="inet"){print $(i+1); exit}}')"
    if [ -n "$WLAN_IP_CIDR" ]; then
      WLAN_SUBNET="$(compute_subnet_cidr "$WLAN_IP_CIDR" 2>/dev/null || true)"
    fi
  fi

  tbl_routes="$(timeout 4 ip route show table wlan0 2>/dev/null || true)"
  WLAN_GW="$(printf '%s\n' "$tbl_routes" | awk '/^default via /{print $3; exit}')"

  if [ -n "$WLAN_GW" ]; then
    WLAN_GW_MAC="$(timeout 4 ip neigh show dev wlan0 2>/dev/null | awk -v gw="$WLAN_GW" '$1==gw && $0 ~ /lladdr/ {for(i=1;i<=NF;i++) if($i=="lladdr"){print $(i+1); exit}}' || true)"
  fi

  wifi_out="$(timeout 4 cmd wifi status 2>/dev/null || true)"
  raw_ssid="$(printf '%s\n' "$wifi_out" | sed -n 's/.*Wifi is connected to "\(.*\)".*/\1/p' | head -n 1)"
  if [ -z "$raw_ssid" ]; then
    raw_ssid="$(printf '%s\n' "$wifi_out" | sed -n 's/.*SSID: \([^,]*\),.*/\1/p' | head -n 1)"
  fi
  WLAN_SSID="$(strip_outer_quotes "$raw_ssid")"
}

validate_allowed_ssids_once() {
  [ -f "$TMP_DIR/ssids_validated" ] && return 0
  [ -z "$ALLOWED_SSIDS" ] && { touch "$TMP_DIR/ssids_validated"; return 0; }

  saved="$(timeout 4 cmd wifi list-networks 2>/dev/null || true)"
  [ -z "$saved" ] && return 0

  found_any=0
  old_ifs="$IFS"
  IFS='|'
  for s in $ALLOWED_SSIDS; do
    clean="$(strip_outer_quotes "$s")"
    [ -n "$clean" ] || continue
    if printf '%s\n' "$saved" | grep -F -q "$clean"; then
      found_any=1
      break
    fi
  done
  IFS="$old_ifs"

  if [ "$found_any" -eq 0 ]; then
    log_msg "WARN" "None of ALLOWED_SSIDS ($ALLOWED_SSIDS) found in saved Wi-Fi networks; disabling SSID mismatch enforcement"
    printf '0' > "$TMP_DIR/ssid_enforce"
  else
    printf '1' > "$TMP_DIR/ssid_enforce"
  fi
  touch "$TMP_DIR/ssids_validated"
}

is_ssid_allowed() {
  [ -z "$ALLOWED_SSIDS" ] && return 0
  enforce="$(cat "$TMP_DIR/ssid_enforce" 2>/dev/null || echo 1)"
  [ "$enforce" = "1" ] || return 0
  [ -n "$WLAN_SSID" ] || return 1

  old_ifs="$IFS"
  IFS='|'
  for s in $ALLOWED_SSIDS; do
    clean="$(strip_outer_quotes "$s")"
    if [ "$WLAN_SSID" = "$clean" ]; then
      IFS="$old_ifs"
      return 0
    fi
  done
  IFS="$old_ifs"
  return 1
}

ensure_route_guards() {
  [ "$DISABLE_MODE" -eq 1 ] && return 0
  rules_now="$(timeout 4 ip rule show 2>/dev/null || true)"

  if [ "$ENABLE_LOCAL_LAN_RULE_GUARD" -eq 1 ] && [ -n "$WLAN_SUBNET" ]; then
    if validate_lan_cidr "$WLAN_SUBNET"; then
      if ! printf '%s\n' "$rules_now" | grep -q "12900:.*to $WLAN_SUBNET lookup wlan0"; then
        if [ "$DRY_RUN" -eq 1 ]; then
          log_msg "DRYRUN" "would set ip rule pref 12900 from all to $WLAN_SUBNET lookup wlan0"
        else
          while timeout 3 ip rule del pref 12900 2>/dev/null; do :; done
          timeout 3 ip rule add pref 12900 from all to "$WLAN_SUBNET" lookup wlan0 2>/dev/null || true
          log_msg "RULE" "applied pref 12900: to $WLAN_SUBNET lookup wlan0"
        fi
      fi
    else
      log_msg "WARN" "refused unsafe LAN CIDR for pref 12900: $WLAN_SUBNET"
    fi
  fi

  if [ "$ENABLE_UNVALIDATED_WIFI_FALLBACK_RULE" -eq 1 ]; then
    if [ -n "$WLAN_GW" ]; then
      if ! printf '%s\n' "$rules_now" | grep -q "30500:.*lookup wlan0"; then
        if [ "$DRY_RUN" -eq 1 ]; then
          log_msg "DRYRUN" "would set ip rule pref 30500 from all fwmark 0x0/0xffff iif lo lookup wlan0"
        else
          while timeout 3 ip rule del pref 30500 2>/dev/null; do :; done
          timeout 3 ip rule add pref 30500 from all fwmark 0x0/0xffff iif lo lookup wlan0 2>/dev/null || true
          log_msg "RULE" "applied pref 30500: iif lo unmarked fallback lookup wlan0"
        fi
      fi
    else
      if printf '%s\n' "$rules_now" | grep -q "30500:"; then
        if [ "$DRY_RUN" -eq 0 ]; then
          while timeout 3 ip rule del pref 30500 2>/dev/null; do :; done
        fi
      fi
    fi
  fi
}

probe_bound_lan() {
  [ -n "$WLAN_IP_CIDR" ] && [ -n "$WLAN_GW" ] || return 1
  if timeout 5 ping -I wlan0 -c 2 -W 2 "$WLAN_GW" >/dev/null 2>&1; then
    return 0
  fi
  if timeout 3 ip neigh show dev wlan0 2>/dev/null | grep -q "$WLAN_GW .*REACHABLE"; then
    return 0
  fi
  return 1
}

probe_bound_wan() {
  passes=0
  total=0
  for t in $WAN_TARGETS; do
    total=$((total + 1))
    if timeout 4 ping -I wlan0 -c 1 -W 2 "$t" >/dev/null 2>&1; then
      passes=$((passes + 1))
    fi
  done
  total=$((total + 1))
  if timeout 6 curl -fsSI --interface wlan0 --max-time 5 "$WAN_HTTPS_URL" >/dev/null 2>&1; then
    passes=$((passes + 1))
  fi
  needed=$(( (total + 1) / 2 ))
  [ "$passes" -ge "$needed" ]
}

probe_unbound_wan() {
  if timeout 4 ping -c 1 -W 2 1.1.1.1 >/dev/null 2>&1; then
    return 0
  fi
  if timeout 4 ping -c 1 -W 2 8.8.8.8 >/dev/null 2>&1; then
    return 0
  fi
  if timeout 6 curl -fsSI --max-time 5 "$WAN_HTTPS_URL" >/dev/null 2>&1; then
    return 0
  fi
  return 1
}

probe_tailscaled() {
  TS_OK=0
  TS_HEALTH=""
  if ! pidof tailscaled >/dev/null 2>&1; then
    return
  fi
  ts_json="$(timeout 6 "$TS_BIN" --socket="$TS_SOCK" status --json 2>/dev/null || true)"
  [ -n "$ts_json" ] || return
  backend="$(printf '%s' "$ts_json" | "$JQ_BIN" -r '.BackendState // ""' 2>/dev/null || true)"
  online="$(printf '%s' "$ts_json" | "$JQ_BIN" -r '.Self.Online // false' 2>/dev/null || true)"
  TS_HEALTH="$(printf '%s' "$ts_json" | "$JQ_BIN" -r '(.Health // []) | join("; ")' 2>/dev/null || true)"
  if [ "$backend" = "Running" ] && [ "$online" = "true" ]; then
    TS_OK=1
  fi
}

probe_cloudflared() {
  CF_OK=0
  if ! pidof cloudflared >/dev/null 2>&1; then
    return
  fi
  if timeout 4 curl -fsS --max-time 3 "$CLOUDFLARED_READY_URL" >/dev/null 2>&1; then
    CF_OK=1
  fi
}

probe_dash() {
  DASH_OK=0
  if ! pidof tailscale-dash >/dev/null 2>&1; then
    return
  fi
  if timeout 4 curl -fsS --max-time 3 "$DASH_STATS_URL" >/dev/null 2>&1; then
    DASH_OK=1
  fi
}

capture_incident() {
  reason="$1"
  now_ts="$2"
  last_inc="$(cat "$TMP_DIR/last_incident_ts" 2>/dev/null || echo 0)"
  if [ "$now_ts" -gt 0 ] && [ "$last_inc" -gt 0 ] && [ $((now_ts - last_inc)) -lt 300 ]; then
    return 0
  fi
  printf '%s' "$now_ts" > "$TMP_DIR/last_incident_ts"
  [ "$DRY_RUN" -eq 1 ] && return 0
  {
    printf '=== INCIDENT %s (%s) ===\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$reason"
    printf 'SSID=%s IP=%s GW=%s GW_MAC=%s\n' "$WLAN_SSID" "$WLAN_IP_CIDR" "$WLAN_GW" "$WLAN_GW_MAC"
    timeout 3 ip rule show 2>/dev/null || true
    printf 'route_get_gw: '
    timeout 3 ip route get "${WLAN_GW:-192.168.0.1}" 2>/dev/null || true
    printf 'route_get_1111: '
    timeout 3 ip route get 1.1.1.1 2>/dev/null || true
    timeout 4 cmd wifi status 2>/dev/null | head -n 10 || true
  } >> "$INCIDENT_LOG" 2>/dev/null || true
}

do_wifi_soft_recover() {
  [ "$DISABLE_MODE" -eq 1 ] && { log_msg "DISABLED" "skipping soft Wi-Fi recover"; return; }
  [ "$DRY_RUN" -eq 1 ] && { log_msg "DRYRUN" "would run svc wifi enable"; return; }
  log_msg "RECOVER" "Tier 1: svc wifi enable"
  timeout 5 svc wifi enable >/dev/null 2>&1 || true
}

do_wifi_hard_toggle() {
  [ "$DISABLE_MODE" -eq 1 ] && { log_msg "DISABLED" "skipping hard Wi-Fi toggle"; return; }
  [ "$DRY_RUN" -eq 1 ] && { log_msg "DRYRUN" "would run wlan0 down/up + svc wifi toggle"; return; }
  log_msg "RECOVER" "Tier 2: cycling wlan0 + svc wifi disable/enable"
  timeout 4 ip link set wlan0 down >/dev/null 2>&1 || true
  sleep 2
  timeout 4 ip link set wlan0 up >/dev/null 2>&1 || true
  timeout 5 svc wifi disable >/dev/null 2>&1 || true
  sleep 5
  timeout 5 svc wifi enable >/dev/null 2>&1 || true
}

# Cooldowns: 1h (3600s) -> 3h (10800s) -> 6h (21600s), max 3 per 24h
attempt_guarded_reboot() {
  reason="$1"
  now_ts="$2"

  if [ "$DISABLE_MODE" -eq 1 ]; then
    log_msg "DISABLED" "skipping Tier 3 reboot ($reason)"
    return 1
  fi
  if [ "$DRY_RUN" -eq 1 ]; then
    log_msg "DRYRUN" "would evaluate Tier 3 reboot ($reason)"
    return 1
  fi
  if ! is_clock_valid "$now_ts"; then
    log_msg "GUARD" "skipping reboot ($reason): clock invalid ($now_ts < $MIN_CLOCK_EPOCH)"
    return 1
  fi

  usb_p="$(get_usb_present)"
  if [ "$usb_p" -eq 0 ]; then
    log_msg "GUARD" "skipping reboot ($reason): usb/present=0 (mains power outage)"
    return 1
  fi

  bat_cap="$(get_battery_cap)"
  if [ "$bat_cap" -lt "$MIN_BATTERY_PCT" ]; then
    log_msg "GUARD" "skipping reboot ($reason): battery ${bat_cap}% < ${MIN_BATTERY_PCT}%"
    return 1
  fi

  # Prune reboot history older than 24h
  cutoff=$((now_ts - 86400))
  recent_count=0
  last_reboot=0
  tmp_hist="$TMP_DIR/reboots.tmp"
  : > "$tmp_hist"
  if [ -f "$REBOOT_HISTORY" ]; then
    while IFS= read -r ts; do
      case "$ts" in ''|*[!0-9]*) continue ;; esac
      if [ "$ts" -ge "$cutoff" ] && [ "$ts" -le "$now_ts" ]; then
        printf '%s\n' "$ts" >> "$tmp_hist"
        recent_count=$((recent_count + 1))
        [ "$ts" -gt "$last_reboot" ] && last_reboot="$ts"
      fi
    done < "$REBOOT_HISTORY"
  fi
  mv -f "$tmp_hist" "$REBOOT_HISTORY"

  if [ "$recent_count" -ge "$MAX_REBOOTS_24H" ]; then
    log_msg "GUARD" "reboot budget exhausted ($recent_count/$MAX_REBOOTS_24H in 24h); falling back to Tier 2"
    return 1
  fi

  req_cooldown=0
  if [ "$recent_count" -eq 1 ]; then
    req_cooldown=3600
  elif [ "$recent_count" -eq 2 ]; then
    req_cooldown=10800
  fi
  if [ "$last_reboot" -gt 0 ] && [ $((now_ts - last_reboot)) -lt "$req_cooldown" ]; then
    rem=$((req_cooldown - (now_ts - last_reboot)))
    log_msg "GUARD" "reboot cooldown active (${rem}s remaining); skipping reboot"
    return 1
  fi

  printf '%s\n' "$now_ts" >> "$REBOOT_HISTORY"
  log_msg "REBOOT" "Tier 3 guarded reboot triggered ($reason, recent=$recent_count, bat=${bat_cap}%)"
  sync
  "$REBOOT_BIN" >/dev/null 2>&1 || true
  return 0
}

restart_daemon_with_backoff() {
  name="$1"
  cmd_str="$2"
  now_ts="$3"

  [ "$DISABLE_MODE" -eq 1 ] && { log_msg "DISABLED" "skipping restart of $name"; return; }
  [ "$DRY_RUN" -eq 1 ] && { log_msg "DRYRUN" "would restart $name"; return; }

  bo_file="$TMP_DIR/bo_${name}"
  last_file="$TMP_DIR/last_restart_${name}"
  bo_count="$(cat "$bo_file" 2>/dev/null || echo 0)"
  last_ts="$(cat "$last_file" 2>/dev/null || echo 0)"

  wait_sec=0
  if [ "$bo_count" -eq 1 ]; then
    wait_sec="$DAEMON_BACKOFF_BASE_SEC"
  elif [ "$bo_count" -eq 2 ]; then
    wait_sec=$((DAEMON_BACKOFF_BASE_SEC * 2))
  elif [ "$bo_count" -ge 3 ]; then
    wait_sec="$DAEMON_BACKOFF_MAX_SEC"
  fi

  if [ "$last_ts" -gt 0 ] && [ $((now_ts - last_ts)) -lt "$wait_sec" ]; then
    return 0
  fi

  log_msg "DAEMON" "restarting $name (backoff_step=$bo_count)"
  sh -c "$cmd_str" >/dev/null 2>&1 || true
  printf '%s' "$now_ts" > "$last_file"
  printf '%s' "$((bo_count + 1))" > "$bo_file"
}

clear_all_fail_timers() {
  rm -f "$TMP_DIR/lan_fail_since" "$TMP_DIR/isp_fail_since" "$TMP_DIR/route_fail_since" \
        "$TMP_DIR/both_tunnels_since" "$TMP_DIR/wrong_net_ticks" \
        "$TMP_DIR/tier1_lan_done" "$TMP_DIR/isp_toggle_done" "$TMP_DIR/usb0_toggle_done"
}

run_tick() {
  now_ts="$(get_now_ts)"
  uptime_sec="$(get_uptime_sec)"
  printf '%s' "$now_ts" > "$TMP_DIR/heartbeat"

  DISABLE_MODE=0
  [ -f "$DISABLE_FILE" ] && DISABLE_MODE=1

  acquire_wakelock
  rotate_logs
  read_wlan_context
  validate_allowed_ssids_once

  if [ "$DISABLE_MODE" -eq 0 ]; then
    ensure_route_guards
  else
    log_msg "DISABLED" "disable file present; log-only mode"
  fi

  # 1. BOOT_GRACE
  if [ "$SKIP_BOOT_GRACE" -eq 0 ] && [ "$uptime_sec" -lt "$BOOT_GRACE_SEC" ]; then
    log_state_transition "BOOT_GRACE" "uptime=${uptime_sec}s < ${BOOT_GRACE_SEC}s"
    return 0
  fi

  # 2. LAN_DOWN
  if ! probe_bound_lan; then
    printf '0' > "$TMP_DIR/ok_streak"
    since="$(cat "$TMP_DIR/lan_fail_since" 2>/dev/null || echo 0)"
    if [ "$since" -eq 0 ]; then
      since="$now_ts"
      printf '%s' "$since" > "$TMP_DIR/lan_fail_since"
    fi
    elapsed=$((now_ts - since))
    log_state_transition "LAN_DOWN" "ip=$WLAN_IP_CIDR gw=$WLAN_GW elapsed=${elapsed}s"
    capture_incident "LAN_DOWN" "$now_ts"

    usb_p="$(get_usb_present)"
    if [ "$usb_p" -eq 0 ]; then
      # Mains power outage: at most 1 gentle toggle at 15m, skip repeated Tier 2 & reboot
      if [ "$elapsed" -ge 900 ] && [ ! -f "$TMP_DIR/usb0_toggle_done" ]; then
        touch "$TMP_DIR/usb0_toggle_done"
        do_wifi_hard_toggle
      fi
      return 0
    fi

    if [ "$elapsed" -ge "$TIER3_REBOOT_SEC" ]; then
      if attempt_guarded_reboot "LAN_DOWN_${elapsed}s" "$now_ts"; then
        return 0
      fi
      last_t2="$(cat "$TMP_DIR/last_t2_ts" 2>/dev/null || echo 0)"
      if [ $((now_ts - last_t2)) -ge 900 ]; then
        printf '%s' "$now_ts" > "$TMP_DIR/last_t2_ts"
        do_wifi_hard_toggle
      fi
    elif [ "$elapsed" -ge "$TIER2_SEC" ]; then
      last_t2="$(cat "$TMP_DIR/last_t2_ts" 2>/dev/null || echo 0)"
      if [ $((now_ts - last_t2)) -ge 420 ]; then
        printf '%s' "$now_ts" > "$TMP_DIR/last_t2_ts"
        do_wifi_hard_toggle
      fi
    elif [ "$elapsed" -ge "$TIER1_SEC" ] && [ ! -f "$TMP_DIR/tier1_lan_done" ]; then
      touch "$TMP_DIR/tier1_lan_done"
      do_wifi_soft_recover
    fi
    return 0
  fi

  # Bound LAN passed
  rm -f "$TMP_DIR/lan_fail_since" "$TMP_DIR/tier1_lan_done" "$TMP_DIR/usb0_toggle_done"

  bound_wan_ok=0
  unbound_wan_ok=0
  probe_bound_wan && bound_wan_ok=1
  probe_unbound_wan && unbound_wan_ok=1

  # 3. Bound WAN fail + Unbound WAN pass -> anomaly, treat WAN as OK
  if [ "$bound_wan_ok" -eq 0 ] && [ "$unbound_wan_ok" -eq 1 ]; then
    log_msg "WARN" "BOUND_PROBE_ANOMALY: bound WAN failed while unbound WAN passed"
    bound_wan_ok=1
  fi

  # 4. Both Bound + Unbound WAN fail -> WRONG_NETWORK or ISP_OUTAGE
  if [ "$bound_wan_ok" -eq 0 ] && [ "$unbound_wan_ok" -eq 0 ]; then
    printf '0' > "$TMP_DIR/ok_streak"
    # Pause daemon unhealthy timers during outage
    rm -f "$TMP_DIR/both_tunnels_since"

    if ! is_ssid_allowed; then
      wn="$(cat "$TMP_DIR/wrong_net_ticks" 2>/dev/null || echo 0)"
      wn=$((wn + 1))
      printf '%s' "$wn" > "$TMP_DIR/wrong_net_ticks"
      if [ "$wn" -ge "$WRONG_NET_DEBOUNCE" ]; then
        log_state_transition "WRONG_NETWORK" "ssid=$WLAN_SSID ticks=$wn"
        capture_incident "WRONG_NETWORK" "$now_ts"
        last_wn="$(cat "$TMP_DIR/last_wn_toggle_ts" 2>/dev/null || echo 0)"
        if [ $((now_ts - last_wn)) -ge "$WRONG_NET_COOLDOWN_SEC" ]; then
          printf '%s' "$now_ts" > "$TMP_DIR/last_wn_toggle_ts"
          do_wifi_hard_toggle
        fi
      else
        log_state_transition "WRONG_NETWORK" "debouncing ssid=$WLAN_SSID ($wn/$WRONG_NET_DEBOUNCE)"
      fi
      return 0
    fi

    printf '0' > "$TMP_DIR/wrong_net_ticks"
    since="$(cat "$TMP_DIR/isp_fail_since" 2>/dev/null || echo 0)"
    if [ "$since" -eq 0 ]; then
      since="$now_ts"
      printf '%s' "$since" > "$TMP_DIR/isp_fail_since"
    fi
    elapsed=$((now_ts - since))
    log_state_transition "ISP_OUTAGE" "ssid=$WLAN_SSID gw=$WLAN_GW elapsed=${elapsed}s"
    if [ "$elapsed" -ge 900 ] && [ ! -f "$TMP_DIR/isp_toggle_done" ]; then
      touch "$TMP_DIR/isp_toggle_done"
      do_wifi_hard_toggle
    fi
    return 0
  fi

  # 5. Bound WAN OK + Unbound WAN fail -> ROUTE_BROKEN
  if [ "$bound_wan_ok" -eq 1 ] && [ "$unbound_wan_ok" -eq 0 ]; then
    printf '0' > "$TMP_DIR/ok_streak"
    ensure_route_guards
    if probe_unbound_wan; then
      log_msg "RULE" "ROUTE_BROKEN resolved immediately after re-applying guards"
    else
      since="$(cat "$TMP_DIR/route_fail_since" 2>/dev/null || echo 0)"
      if [ "$since" -eq 0 ]; then
        since="$now_ts"
        printf '%s' "$since" > "$TMP_DIR/route_fail_since"
      fi
      elapsed=$((now_ts - since))
      log_state_transition "ROUTE_BROKEN" "bound_ok unbound_fail elapsed=${elapsed}s"
      capture_incident "ROUTE_BROKEN" "$now_ts"

      if [ "$elapsed" -ge "$TIER3_REBOOT_SEC" ]; then
        if attempt_guarded_reboot "ROUTE_BROKEN_${elapsed}s" "$now_ts"; then
          return 0
        fi
        last_t2="$(cat "$TMP_DIR/last_rt2_ts" 2>/dev/null || echo 0)"
        if [ $((now_ts - last_t2)) -ge 900 ]; then
          printf '%s' "$now_ts" > "$TMP_DIR/last_rt2_ts"
          do_wifi_hard_toggle
        fi
      elif [ "$elapsed" -ge "$TIER2_SEC" ]; then
        last_t2="$(cat "$TMP_DIR/last_rt2_ts" 2>/dev/null || echo 0)"
        if [ $((now_ts - last_t2)) -ge 420 ]; then
          printf '%s' "$now_ts" > "$TMP_DIR/last_rt2_ts"
          do_wifi_hard_toggle
        fi
      elif [ "$elapsed" -ge "$TIER1_SEC" ]; then
        restart_daemon_with_backoff "tailscaled" "$TS_SVC restart" "$now_ts"
        restart_daemon_with_backoff "cloudflared" "/system/bin/sh $CF_SVC" "$now_ts"
      fi
      return 0
    fi
  fi

  # Bound + Unbound WAN OK!
  rm -f "$TMP_DIR/route_fail_since" "$TMP_DIR/isp_fail_since" "$TMP_DIR/isp_toggle_done" "$TMP_DIR/wrong_net_ticks"

  # Log GW MAC mismatch if WAN passes, but do NOT act
  if [ -n "$EXPECTED_GW_MAC" ] && [ -n "$WLAN_GW_MAC" ] && [ "$WLAN_GW_MAC" != "$EXPECTED_GW_MAC" ]; then
    last_mac="$(cat "$TMP_DIR/last_seen_gw_mac" 2>/dev/null || echo "")"
    if [ "$WLAN_GW_MAC" != "$last_mac" ]; then
      printf '%s' "$WLAN_GW_MAC" > "$TMP_DIR/last_seen_gw_mac"
      log_msg "INFO" "gateway MAC changed ($WLAN_GW_MAC != $EXPECTED_GW_MAC) with WAN healthy; ignoring"
    fi
  fi

  # If recovering from outage/route/lan fault, reset daemon timers
  prev_st="$(cat "$TMP_DIR/state" 2>/dev/null || echo "INIT")"
  case "$prev_st" in
    ISP_OUTAGE|LAN_DOWN|WRONG_NETWORK|ROUTE_BROKEN)
      rm -f "$TMP_DIR/both_tunnels_since" "$TMP_DIR"/bo_* "$TMP_DIR"/last_restart_*
      ;;
  esac

  # 6. DAEMON_DOWN
  probe_tailscaled
  probe_cloudflared
  probe_dash

  if [ -n "$TS_HEALTH" ]; then
    prev_h="$(cat "$TMP_DIR/last_ts_health" 2>/dev/null || echo "")"
    if [ "$TS_HEALTH" != "$prev_h" ]; then
      printf '%s' "$TS_HEALTH" > "$TMP_DIR/last_ts_health"
      log_msg "INFO" "tailscaled Health: $TS_HEALTH"
    fi
  fi

  if [ "$TS_OK" -eq 0 ] || [ "$CF_OK" -eq 0 ] || { [ "$TS_OK" -eq 1 ] && [ "$DASH_OK" -eq 0 ]; }; then
    printf '0' > "$TMP_DIR/ok_streak"
    rm -f "$TMP_DIR/healthy_since"
    log_state_transition "DAEMON_DOWN" "ts=$TS_OK cf=$CF_OK dash=$DASH_OK"

    if [ "$TS_OK" -eq 0 ]; then
      restart_daemon_with_backoff "tailscaled" "$TS_SVC restart" "$now_ts"
    fi
    if [ "$CF_OK" -eq 0 ]; then
      restart_daemon_with_backoff "cloudflared" "/system/bin/sh $CF_SVC" "$now_ts"
    fi
    if [ "$TS_OK" -eq 1 ] && [ "$DASH_OK" -eq 0 ]; then
      restart_daemon_with_backoff "tailscale-dash" "/system/bin/sh $DASH_SVC" "$now_ts"
    fi

    if [ "$TS_OK" -eq 0 ] && [ "$CF_OK" -eq 0 ]; then
      bsince="$(cat "$TMP_DIR/both_tunnels_since" 2>/dev/null || echo 0)"
      if [ "$bsince" -eq 0 ]; then
        bsince="$now_ts"
        printf '%s' "$bsince" > "$TMP_DIR/both_tunnels_since"
      fi
      belapsed=$((now_ts - bsince))
      if [ "$belapsed" -ge "$TIER3_REBOOT_SEC" ]; then
        attempt_guarded_reboot "BOTH_TUNNELS_DOWN_${belapsed}s" "$now_ts" || true
      fi
    else
      rm -f "$TMP_DIR/both_tunnels_since"
    fi
    return 0
  fi

  # 7. HEALTHY (2-pass hysteresis)
  ok_s="$(cat "$TMP_DIR/ok_streak" 2>/dev/null || echo 0)"
  ok_s=$((ok_s + 1))
  printf '%s' "$ok_s" > "$TMP_DIR/ok_streak"
  if [ "$ok_s" -ge 2 ]; then
    clear_all_fail_timers
    hsince="$(cat "$TMP_DIR/healthy_since" 2>/dev/null || echo 0)"
    if [ "$hsince" -eq 0 ]; then
      hsince="$now_ts"
      printf '%s' "$hsince" > "$TMP_DIR/healthy_since"
    fi
    if [ $((now_ts - hsince)) -ge "$DAEMON_BACKOFF_RESET_SEC" ]; then
      rm -f "$TMP_DIR"/bo_* "$TMP_DIR"/last_restart_*
    fi
    log_state_transition "HEALTHY" "ssid=$WLAN_SSID ip=$WLAN_IP_CIDR ts=$TS_OK cf=$CF_OK dash=$DASH_OK"
  fi
  return 0
}

if [ "$STATUS_ONLY" -eq 1 ]; then
  run_tick
  echo "---"
  echo "STATE=$(cat "$TMP_DIR/state" 2>/dev/null || echo UNKNOWN)"
  echo "HEARTBEAT=$(cat "$TMP_DIR/heartbeat" 2>/dev/null || echo 0)"
  echo "USB_PRESENT=$(get_usb_present) BAT_CAP=$(get_battery_cap)%"
  exit 0
fi

if [ "$RUN_ONCE" -eq 1 ]; then
  run_tick
  exit $?
fi

log_msg "START" "gateway-watchdog v2.0.0 started (interval=${CHECK_INTERVAL_SEC}s, grace=${BOOT_GRACE_SEC}s)"
while :; do
  run_tick || true
  sleep "$CHECK_INTERVAL_SEC"
done
